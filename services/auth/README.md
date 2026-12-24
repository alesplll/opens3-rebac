# Auth Service

Внутренний gRPC-сервис аутентификации. Проверяет email/password через Users,
выпускает JWT и валидирует токены.

## Назначение и возможности

- вход по email/password через Users Service;
- выпуск access и refresh JWT;
- проверка типа, срока и подписи токена;
- защита Login счётчиком неуспешных попыток в Redis;
- локальный rate limiter, gRPC health и OpenTelemetry instrumentation.

## Архитектура и зависимости

### Архитектура

```text
gRPC handler
    ↓
Auth service ──gRPC──> Users.ValidateCredentials / Get
    ├── JWT service
    ├── Redis login attempts + refresh sessions
    └── metrics/tracing/logger
```

Handler отвечает за transport mapping. Service ведёт login/token flow. Проверка
пароля остаётся в Users, а Auth не читает users database напрямую.

### Взаимодействие

Auth обращается к Users по gRPC `ValidateCredentials` при входе и `Get` при обмене JWT. В Compose используется
`users:50054`.

```text
client → Auth.Login → Users.ValidateCredentials → PostgreSQL
                       ↓ success
                    refresh JWT
client → Auth.GetAccessToken(refresh JWT) → access JWT
```

В текущем Compose нет Envoy и HTTP/JSON transcoding. Примеры вызовов должны
использовать gRPC-клиент либо будущий Gateway; `curl localhost:8080/api/...` после
обычного запуска работать не будет.

## Структура проекта

```text
cmd/server/                  entrypoint
internal/app/                wiring и lifecycle
internal/handler/auth/       gRPC transport
internal/service/auth/       login и token flow
internal/repository/         Redis-backed login attempts and refresh sessions
internal/config/             env configuration
pkg/mocks/                   generated mocks для тестов
```

## API

[Контракт AuthV1](../../shared/api/auth/v1/auth.proto) определяет семь RPC.

| RPC | Результат |
|---|---|
| `Login` | refresh token после успешной проверки credentials |
| `GetRefreshToken` | атомарная замена текущего refresh token |
| `GetAccessToken` | access token из валидного refresh token |
| `ValidateToken` | проверка access JWT из gRPC metadata |
| `GetIdentity` | идентификатор пользователя и срок действия проверенного access JWT |
| `Logout` | отзывает семью предъявленного активного refresh JWT |
| `RevokeAll` | отзывает все текущие входы владельца предъявленного активного refresh JWT |

`Login` не возвращает access token. Клиент получает его отдельным
`GetAccessToken`.

Типичный сценарий:

```text
Login(email, password) → refresh token
GetAccessToken(refresh token) → access token
GetIdentity(access token in metadata) → user_id, expires_at
```

`GetRefreshToken` принимает refresh token. `GetIdentity` принимает пустой запрос
и читает access token из одного значения gRPC metadata
`authorization: Bearer <access_token>`. В ответе `user_id` содержит идентификатор
пользователя из проверенного токена, а `expires_at` — время его истечения в
секундах Unix. Отсутствующий, недействительный или просроченный токен,
а также refresh token дают статус `Unauthenticated`. Успешный `ValidateToken`
по-прежнему возвращает `google.protobuf.Empty`.

## Данные и основные сценарии

### JWT

Токены подписываются HS256. Claims текущей реализации (timestamps ниже иллюстративные, это не действующий токен):

```json
{
  "user_id": "550e8400-e29b-41d4-a716-446655440000",
  "token_type": "access",
  "exp": 1699999999,
  "iat": 1699999000,
  "nbf": 1699999000
}
```

UUID находится в `user_id`, а не в `sub`. Refresh и access token хранятся у
клиента. Каждый вход создаёт семью refresh-токенов с общим идентификатором
`sid`. Каждый refresh JWT имеет собственный `jti`. При ротации клиент получает
новый срок действия и новый `jti`. Access JWT проверяется независимо до `exp`
(по умолчанию 15 минут), даже если сессия уже отозвана.

### Redis и rate limiting

Для каждого пользователя Redis 7.4+ хранит hash `auth:refresh:v1:<user_id>`.
Поле `sid` содержит SHA-256 от текущего `jti`. Команда `HEXPIREAT` задаёт срок
жизни поля по `exp` токена (по умолчанию один час). JWT в Redis не записывается.

[Lua-скрипт](https://github.com/alesplll/grask/blob/9735e09ba83946387b40749c40f8ea10232df516/services/auth/internal/repository/auth/session.lua) атомарно сверяет и заменяет идентификатор. Повторное предъявление
старого подписанного и ещё не истёкшего JWT в любом обмене отзывает всю семью.
При двух одновременных ротациях успешна максимум одна, а повтор аннулирует
и выданного преемника. Сериализуйте обновление на клиенте. После потери ответа
на ротацию безопаснее выполнить вход заново. Другие входы сохраняются.

[Оба обмена](https://github.com/alesplll/grask/blob/9735e09ba83946387b40749c40f8ea10232df516/services/auth/internal/service/auth/session.go) проверяют наличие пользователя через `Users.Get`. При `NotFound`
Auth удаляет все его сессии. Отдельного признака блокировки в Users пока нет.
Если такой статус появится, он должен приводить к тому же отзыву и запрещать
новый вход. Ошибка связи с Users не удаляет сессии. При недоступности Users
или хранилища сессий обмен завершается с `UNAVAILABLE` без выдачи JWT.
При потере данных Redis требуется повторный вход. При обновлении остановите
старые реплики Auth. Старые refresh JWT без `sid` и `jti` больше не принимаются.
Не восстанавливайте сессии из устаревшего снимка Redis. Это может вернуть
уже отозванные токены. При восстановлении исключите ключи `auth:refresh:v1:*`.

Redis также хранит счётчик неуспешных входов. После успешного входа счётчик сбрасывается.

Rate limiter работает в памяти одного процесса. Значение 30 requests/second в development `.env` (default кода — 100 за 1s) защищает отдельную реплику от локальной перегрузки, но не задаёт единый
кластерный лимит и само по себе не заменяет edge DDoS protection.

При ошибке чтения счётчика Login возвращает ошибку до обращения к Users.
Ошибка сброса счётчика после успешного входа логируется и не блокирует выпуск JWT;
ошибка инкремента сейчас не обрабатывается вызывающим кодом. При нескольких Auth replicas счётчик попыток общий через Redis, а rate
limiter остаётся локальным каждой replica.

## Конфигурация

### Полный перечень переменных Go-конфигурации

Default ниже относится к коду, а не к development `.env`.

| Переменная | Default / требование | Раздел конфигурации |
|---|---|---|
| `GRPC_HOST` | задать явно | [grpc.go](https://github.com/alesplll/grask/blob/9735e09ba83946387b40749c40f8ea10232df516/services/auth/internal/config/env/grpc.go) |
| `GRPC_PORT` | задать явно | [grpc.go](https://github.com/alesplll/grask/blob/9735e09ba83946387b40749c40f8ea10232df516/services/auth/internal/config/env/grpc.go) |
| `REFRESH_TOKEN_SECRET` | задать явно | [jwt.go](https://github.com/alesplll/grask/blob/9735e09ba83946387b40749c40f8ea10232df516/services/auth/internal/config/env/jwt.go) |
| `ACCESS_TOKEN_SECRET` | задать явно | [jwt.go](https://github.com/alesplll/grask/blob/9735e09ba83946387b40749c40f8ea10232df516/services/auth/internal/config/env/jwt.go) |
| `REFRESH_TOKEN_TTL` | `1h` | [jwt.go](https://github.com/alesplll/grask/blob/9735e09ba83946387b40749c40f8ea10232df516/services/auth/internal/config/env/jwt.go) |
| `ACCESS_TOKEN_TTL` | `15m` | [jwt.go](https://github.com/alesplll/grask/blob/9735e09ba83946387b40749c40f8ea10232df516/services/auth/internal/config/env/jwt.go) |
| `LOGGER_LEVEL` | задать явно | [logger.go](https://github.com/alesplll/grask/blob/9735e09ba83946387b40749c40f8ea10232df516/services/auth/internal/config/env/logger.go) |
| `LOGGER_AS_JSON` | задать явно | [logger.go](https://github.com/alesplll/grask/blob/9735e09ba83946387b40749c40f8ea10232df516/services/auth/internal/config/env/logger.go) |
| `LOGGER_ENABLE_OLTP` | задать явно | [logger.go](https://github.com/alesplll/grask/blob/9735e09ba83946387b40749c40f8ea10232df516/services/auth/internal/config/env/logger.go) |
| `OTEL_SERVICE_NAME` | задать явно | [logger.go](https://github.com/alesplll/grask/blob/9735e09ba83946387b40749c40f8ea10232df516/services/auth/internal/config/env/logger.go) |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | задать явно | [logger.go](https://github.com/alesplll/grask/blob/9735e09ba83946387b40749c40f8ea10232df516/services/auth/internal/config/env/logger.go) |
| `OTEL_ENVIRONMENT` | задать явно | [logger.go](https://github.com/alesplll/grask/blob/9735e09ba83946387b40749c40f8ea10232df516/services/auth/internal/config/env/logger.go) |
| `OTEL_SERVICE_VERSION` | задать явно | [metrics.go](https://github.com/alesplll/grask/blob/9735e09ba83946387b40749c40f8ea10232df516/services/auth/internal/config/env/metrics.go) |
| `OTEL_METRICS_PUSH_TIMEOUT` | задать явно | [metrics.go](https://github.com/alesplll/grask/blob/9735e09ba83946387b40749c40f8ea10232df516/services/auth/internal/config/env/metrics.go) |
| `RATE_LIMITER_LIMIT` | `100` | [rate_limiter.go](https://github.com/alesplll/grask/blob/9735e09ba83946387b40749c40f8ea10232df516/services/auth/internal/config/env/rate_limiter.go) |
| `RATE_LIMITER_PERIOD` | `1s` | [rate_limiter.go](https://github.com/alesplll/grask/blob/9735e09ba83946387b40749c40f8ea10232df516/services/auth/internal/config/env/rate_limiter.go) |
| `CACHE_HOST` | задать явно | [redis.go](https://github.com/alesplll/grask/blob/9735e09ba83946387b40749c40f8ea10232df516/services/auth/internal/config/env/redis.go) |
| `INTERNAL_CACHE_PORT` | задать явно | [redis.go](https://github.com/alesplll/grask/blob/9735e09ba83946387b40749c40f8ea10232df516/services/auth/internal/config/env/redis.go) |
| `EXTERNAL_CACHE_PORT` | задать явно | [redis.go](https://github.com/alesplll/grask/blob/9735e09ba83946387b40749c40f8ea10232df516/services/auth/internal/config/env/redis.go) |
| `CACHE_MAX_IDLE` | `10` | [redis.go](https://github.com/alesplll/grask/blob/9735e09ba83946387b40749c40f8ea10232df516/services/auth/internal/config/env/redis.go) |
| `CACHE_CONNECTION_TIMEOUT` | `5s` | [redis.go](https://github.com/alesplll/grask/blob/9735e09ba83946387b40749c40f8ea10232df516/services/auth/internal/config/env/redis.go) |
| `CACHE_IDLE_TIMEOUT` | `240s` | [redis.go](https://github.com/alesplll/grask/blob/9735e09ba83946387b40749c40f8ea10232df516/services/auth/internal/config/env/redis.go) |
| `SECURITY_MAX_LOGIN_ATTEMPTS` | `5` | [security.go](https://github.com/alesplll/grask/blob/9735e09ba83946387b40749c40f8ea10232df516/services/auth/internal/config/env/security.go) |
| `SECURITY_LOGIN_ATTEMPTS_WINDOW` | `15m` | [security.go](https://github.com/alesplll/grask/blob/9735e09ba83946387b40749c40f8ea10232df516/services/auth/internal/config/env/security.go) |
| `USER_SERVER_GRPC_HOST` | задать явно | [user_grpc.go](https://github.com/alesplll/grask/blob/9735e09ba83946387b40749c40f8ea10232df516/services/auth/internal/config/env/user_grpc.go) |
| `USER_SERVER_GRPC_PORT` | задать явно | [user_grpc.go](https://github.com/alesplll/grask/blob/9735e09ba83946387b40749c40f8ea10232df516/services/auth/internal/config/env/user_grpc.go) |

Основные значения находятся в `services/auth/.env`:

```dotenv
GRPC_HOST=0.0.0.0
GRPC_PORT=50050
USER_SERVER_GRPC_HOST=users
USER_SERVER_GRPC_PORT=50054
REFRESH_TOKEN_TTL=1h
ACCESS_TOKEN_TTL=15m
CACHE_HOST=redis
INTERNAL_CACHE_PORT=6379
SECURITY_MAX_LOGIN_ATTEMPTS=6
SECURITY_LOGIN_ATTEMPTS_WINDOW=30s
```

Для локального запуска Gateway команды `make gateway-keys` и `make up-gateway`
генерируют секреты JWT в корневом файле `.auth.local.env`. Compose использует
их для подстановки `ACCESS_TOKEN_SECRET` и `REFRESH_TOKEN_SECRET` в контейнер
Auth. Без секретов сервис не запустится. Удаление файла и повторная генерация изменят ключи подписи и сделают старые JWT недействительными.

Полный набор и значения по умолчанию смотрите в `internal/config` и
`services/auth/.env`; README перечисляет только параметры основного flow.

## Запуск

### Локальный Go и зависимости в Docker

Из корня репозитория:

```bash
make gateway-keys
docker compose --profile services up --build -d redis users
docker compose --profile services stop auth
set -a
. ./.auth.local.env
set +a
cd services/auth
CACHE_HOST=localhost USER_SERVER_GRPC_HOST=localhost OTEL_EXPORTER_OTLP_ENDPOINT=localhost:4317 go run ./cmd/server
```

Go 1.26.12 читает сервисный `.env` относительно текущей папки; переменные shell
переопределяют значения файла. Для Users дождитесь завершения мигратора с кодом 0.
Экспорт телеметрии требует `make up-observability` в отдельном терминале.

### Docker

Из корня репозитория:

```bash
make gateway-keys
docker compose --profile services up --build -d users auth
docker compose logs -f auth
grpcurl -plaintext localhost:50050 grpc.health.v1.Health/Check
```

Стандартный health service сообщает состояние процесса, установленное
приложением, и не гарантирует успешный вызов Users/Redis на каждый probe.

## Примеры использования

Нужен `grpcurl`; Users должен содержать пользователя из примера [Users README](../users/README.md).

```bash
grpcurl -plaintext -d '{"email":"docs@example.com","password":"Docs-example-123!"}' \
  localhost:50050 auth_v1.AuthV1/Login
```

Скопируйте `refreshToken` из ответа:

```bash
grpcurl -plaintext -d '{"refresh_token":"<refreshToken>"}' \
  localhost:50050 auth_v1.AuthV1/GetAccessToken
grpcurl -plaintext -H 'authorization: Bearer <accessToken>' -d '{}' \
  localhost:50050 auth_v1.AuthV1/GetIdentity
```

В последней команде подставьте полученный `accessToken`. В JSON-ответе
`grpcurl` выводит поля `userId` и `expiresAt`, последнее в виде строки по
правилам преобразования `int64` в JSON.
Refresh обновляется через `auth_v1.AuthV1/GetRefreshToken` с тем же форматом request;
для последующих запросов сохраните новый JWT и удалите предыдущий.

Для выхода передайте текущий refresh JWT. Замените `Logout` на `RevokeAll`,
чтобы завершить все входы этой учётной записи. Оба RPC берут идентификатор
пользователя из подписанного JWT. Повторный вход с паролем остаётся доступен.

```bash
grpcurl -plaintext -d '{"refresh_token":"<refreshToken>"}' localhost:50050 auth_v1.AuthV1/Logout
```

## Наблюдаемость и диагностика

### Observability и lifecycle

Сервис использует общий Go kit для structured logging, OpenTelemetry metrics и
traces. Graceful shutdown останавливает gRPC server и зарегистрированные
dependencies. Наличие instrumentation означает, что telemetry создаётся, но её
доставка зависит от настроенного collector. При повторном предъявлении JWT
Auth пишет предупреждение `refresh replay detected, session revoked` без токена.
Ошибки `GetIdentity` содержат только причину отказа и не включают значение
заголовка `authorization` или claims токена.
В метрики попадают метод RPC, статус и длительность. Не записывайте тела
запросов и заголовки авторизации при настройке внешнего логирования.

В локальном Compose Auth слушает `50050`, Users — `50054`, Redis — по внутреннему
адресу `redis:6379`. Auth предоставляет только gRPC API.

### Ошибки интеграции

- неверные credentials не должны раскрывать, существует ли email;
- access token нельзя использовать вместо refresh token и наоборот;
- при потере ответа `GetRefreshToken` выполните новый вход. Повторный запрос
  со старым JWT может отозвать уже обновлённую сессию;
- сетевой доступ к внутреннему gRPC API должен ограничиваться deployment policy.

## Разработка и тесты

```bash
cd services/auth
go test ./...
```

Для [интеграционных тестов](https://github.com/alesplll/grask/blob/9735e09ba83946387b40749c40f8ea10232df516/services/auth/internal/service/auth/tests/session_integration_test.go) задайте адрес отдельного Redis 7.4+.
Без `AUTH_TEST_REDIS_ADDR` эти тесты пропускаются. В CI сценарии запускаются
с детектором гонок. Из каталога `services/auth` выполните

```bash
AUTH_TEST_REDIS_ADDR=127.0.0.1:6379 go test -race -count=1 ./... ../../shared/pkg/go-kit/tokens/...
```

## Ограничения и дальнейшие работы

- gRPC transport в текущем локальном Compose plaintext;
- rate limit локален одной реплике;
- уже выданные access JWT действуют до своего `exp`;
- общий S3/Gateway authentication flow ещё не реализован.

Эти ограничения нужно учитывать при проектировании Gateway и deployment, а не
описывать как уже обеспеченные TLS или SigV4.

## Связанные документы

- [Обзор проекта](../../README.md) и [первый запуск](../../GETTING_STARTED.md).
- [Карта документации](../../docs/README.md).
