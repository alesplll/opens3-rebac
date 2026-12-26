<p align="center">
  <img src="https://img.shields.io/badge/Go-1.26.12-00ADD8?logo=go" alt="Go 1.26.12" />
  <img src="https://img.shields.io/badge/Python-3.12-3776AB?logo=python&logoColor=white" alt="Python 3.12" />
  <img src="https://img.shields.io/badge/Rust-1.95-000000?logo=rust&logoColor=white" alt="Rust 1.95" />
  <img src="https://img.shields.io/badge/gRPC-Protobuf-00C7B7?logo=google-cloud&logoColor=white" alt="gRPC and Protobuf" />
</p>

<h1 align="center">Grask</h1>

<p align="center">
  Grask — объектное хранилище с версионированием данных и управлением доступом на основе отношений (ReBAC).
</p>

## Возможности

GET и HEAD поддерживают [один диапазон байтов и условия по ETag и датам](services/gateway/README.md#диапазоны-и-условное-чтение).

Через HTTP API можно загрузить объект, прочитать текущую или предыдущую версию,
получить метаданные и удалить объект. Владелец бакета может просматривать список ключей по префиксу. В бакетах с версионированием обычное удаление
скрывает ключ и сохраняет историю. Владелец создаёт, проверяет и удаляет пустые бакеты через HTTP.

**Проверено с boto3 1.45.7** на локальном стеке Grask. Для бакетов доступны
`create_bucket`, `head_bucket`, `list_buckets` и `delete_bucket`. Для объектов работают
`put_object`, `head_object`, `get_object`, `list_objects_v2` и `delete_object`. Клиент использует SigV4,
регион `us-east-1`, path-style и SHA-256 тела. [Настройки и пример](services/gateway/README.md#примеры-использования)
показывают, как воспроизвести проверку. Полная совместимость с S3 не проверялась.

Пользователь входит через Auth и [получает временные ключи SigV4](services/gateway/README.md#временные-ключи-пользователя).
Владелец бакета может загружать и удалять файлы, читать историю версий и выдавать
[доступ к отдельному файлу](services/gateway/README.md#подпись-и-права).
Gateway проверяет READ в AuthZ по UUID объекта. Получателю доступны GET и HEAD текущей версии.
При PUT Gateway резервирует квоту пользователя и бакета. Автоматическая сверка расхода после сбоев и DELETE запланирована в #80.
Используйте сервисы только в доверенной сети.

| Сервис | Реализация | Порт на хосте | Основные зависимости |
|---|---|---:|---|
| Auth | Go | 50050 (localhost) | Users, Redis |
| AuthZ | Python | 50051 | Neo4j, Redis, Kafka |
| Metadata | Go | 50052 | PostgreSQL, Kafka |
| Storage | Go | 50053 | локальная файловая система |
| Users | Go | 50054 (localhost) | PostgreSQL |
| Quota | Rust | 50055 | Redis |
| [Gateway](services/gateway/README.md) | Go, HTTP API | 8080 (localhost) | Metadata, Storage, AuthZ, Auth, Quota |

Storage хранит неизменяемые файлы и поддерживает обычную и составную загрузку через
внутренний gRPC API. Metadata связывает ключи и версии объектов с файлами в Storage.

## Быстрый старт

Нужны Docker, Compose plugin 2.24+, Make и Python 3. Из корня репозитория:

```bash
make gateway-keys  # локальные ключи в .gateway.env и .auth.local.env
docker compose --profile services up --build -d
docker compose ps
```

Подробная инструкция: [GETTING_STARTED.md](GETTING_STARTED.md).

Через Makefile доступны основные команды:

```bash
make up-services
make up-gateway
make smoke-gateway  # автоматическая проверка PUT/GET/HEAD/DELETE на запущенных сервисах
make up-e2e
make test-metadata-integration
make test-metadata-integration-local
make up-observability
make down          # остановить все профили текущего Compose-проекта
make down-volumes  # также удалить его тома с локальными данными
make generate
```

## Реализованные границы сервисов

### Auth

`Login` проверяет credentials через Users и возвращает refresh token.
`GetAccessToken` выпускает access token для активной сессии. При ротации
`GetRefreshToken` заменяет текущий идентификатор в Redis 7.4+. Повторное
использование предыдущего refresh JWT отзывает всю сессию этого входа.
Redis также хранит счётчики неудачных входов. Rate limiter действует внутри
одного процесса.

### Users

Users хранит учётные записи в PostgreSQL и предоставляет Create, Get, Update,
UpdatePassword, Delete и ValidateCredentials. Сервис рассчитан на внутреннюю сеть:
текущий gRPC server не проверяет JWT и не ограничивает переданный `user_id`
идентичностью вызывающего. Kafka-события пользователей сейчас не публикуются.

### AuthZ

AuthZ проверяет прямые `HAS_PERMISSION` и разрешения групп, достижимых через
`MEMBER_OF`; более высокий permission level включает нижние. Ребро `PARENT_OF`
можно хранить, но текущая проверка не наследует по нему разрешения bucket → object.
AuthZ проверяет версии членства и прав в Neo4j до и после чтения решения.
Compose запускает `authz-invalidator` для доставки событий из outbox в Kafka
и очистки Redis. Отзыв прав действует независимо от задержки обработчика.

### Metadata

Metadata фиксирует удаление объекта и команды очистки в одной транзакции PostgreSQL.
Из outbox они попадают в Kafka. `storage-cleanup` удаляет указанный blob,
а `authz-cleanup` отзывает права по UUID окончательно удалённого объекта.
В бакете с версионированием обычный DELETE ставит маркер и сохраняет историю.
Удаление пустого бакета и запись события в `bucket_delete_outbox` выполняются в одной транзакции. Повторное создание бакета под тем же именем даёт ему новый UUID.

### Storage

Для загрузок Gateway заранее выбирает UUID файла. Storage записывает временный
файл, проверяет размер, синхронизирует данные и публикует файл без замены
существующего. После этого Metadata фиксирует версию и результат операции вместе.
Репликация и placement service пока не реализованы.

### Quota

`CheckQuota` одновременно проверяет и резервирует положительную дельту. После
успешной операции ту же дельту нельзя повторно передавать в `UpdateUsage`; при
неуспехе резерв надо компенсировать отрицательной дельтой. Текущая атомарность
ограничена одной записью и одним процессом Quota, поэтому сервис пока рассчитан на
одну активную реплику.

### Gateway

Gateway принимает PUT, GET, HEAD и DELETE по `/{bucket}/{key}`. Владелец получает список объектов через `GET /{bucket}?list-type=2`.
`GET /healthz` проверяет процесс, `GET /readyz` проверяет ключи и зависимости.
Он вызывает Storage и Metadata последовательно и возвращает успех записи только
после регистрации текущей версии. Подробнее: [Gateway README](services/gateway/README.md).

## Структура репозитория

```text
services/               # auth, users, authz, metadata, storage, quota, gateway
shared/api/              # исходные protobuf-контракты
shared/pkg/go/           # сгенерированный Go-код
shared/pkg/py/           # сгенерированный Python-код
shared/pkg/go-kit/       # общие Go-компоненты
shared/pkg/py_kit/       # общие Python-компоненты
shared/pkg/rust-kit/     # общие Rust-компоненты
infra/                   # observability и инфраструктурные настройки
e2e/                     # общая инфраструктура интеграционных тестов
docs/                    # актуальные и датированные проектные документы
```

Сгенерированные файлы в `shared/pkg/go` и `shared/pkg/py` не редактируются
вручную. После изменения `shared/api` используйте `make generate`.

## Observability

```bash
make up-observability
```

| UI | Адрес |
|---|---|
| Jaeger | <http://localhost:16686> |
| Prometheus | <http://localhost:9090> |
| Grafana | <http://localhost:3000> |
| Kibana | <http://localhost:5601> |
| Neo4j Browser | <http://localhost:7474> |

Стандартный gRPC Health сообщает состояние процесса, установленное приложением.
Он не во всех сервисах проверяет доступность базы или диска. У Storage есть
отдельный custom HealthCheck для файлового каталога.

## Планы развития

Дальше планируем добавить управление версионированием существующих бакетов,
составную загрузку через Gateway и репликацию данных.
[Планы архитектуры](docs/README.md#проектируемая-архитектура) описывают рассматриваемые решения.

## Документация

- [Карта всей документации](docs/README.md)
- [Первый запуск](GETTING_STARTED.md)
- [Gateway](services/gateway/README.md)
- [Auth](services/auth/README.md)
- [Users](services/users/README.md)
- [AuthZ](services/authz/README.md)
- [Metadata](services/metadata/README.md)
- [Storage](services/storage/README.md)
- [Quota](services/quota/README.md)
- [GitHub Wiki](https://github.com/alesplll/grask/wiki)

## Разработка и вклад

[Проверки CI](docs/ci.md) описывают команды для локального запуска и имена обязательных заданий.

В README каждого сервиса приведены команды запуска, параметры окружения и примеры
запросов. Go-модули тестируются отдельно. Интеграционные тесты Metadata используют
выделенную PostgreSQL из `e2e/`. Для генерации клиентов установите `protoc`,
затем выполните `make install-deps` и `make generate`. Rust генерирует код при сборке Cargo.
