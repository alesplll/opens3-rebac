# Gateway Service

Минимальный HTTP-вход в локальный стенд OpenS3-ReBAC. Поддерживается часть операций S3.

## Назначение и возможности

Gateway принимает PUT, GET, HEAD и DELETE объекта, передаёт байты в Storage и работает с
каталогом Metadata. HTTP-сервер также предоставляет `GET /healthz` и завершает
активные запросы при SIGINT/SIGTERM. Для локальной разработки доступны Swagger
UI, нормализованные HTTP-метрики и трассировка без bucket/key в labels.

## Архитектура и зависимости

```text
HTTP client → Gateway → Metadata gRPC (bucket и версии)
                      → Storage gRPC (байты blob)
```

Для работы с объектами нужны доступные Metadata и один Storage node. Kafka и
PostgreSQL остаются зависимостями Metadata, но Gateway к ним напрямую не
подключается. Внутренние gRPC-соединения в локальном стенде используют plaintext.

## Структура проекта

```text
cmd/server/                 запуск процесса, выбор файла настроек и обработка сигналов
cmd/smoke/                  проверка живого HTTP → Metadata/Storage контура
internal/config/env/        загрузка настроек по компонентам из окружения
internal/app/               загрузка настроек, сборка зависимостей и жизненный цикл HTTP-сервера
internal/client/            адаптеры Metadata и Storage, streaming и trace propagation
internal/model/             модели объекта и результаты PUT/GET
internal/errors/domain_errors/ ошибки сценариев и чтения тела запроса
internal/service/object/    сценарии PUT/GET/HEAD/DELETE с Metadata и Storage
internal/handler/httpapi/   HTTP-маршруты, заголовки и коды ответов
internal/observability/     HTTP spans и метрики с нормализованными route
pkg/mocks/                  сгенерированные minimock для клиентов и ObjectService
docs/                       сгенерированная Swagger/OpenAPI 2.0 схема
```

В `internal/client/storage/` загрузка и чтение разделены на `store.go` и
`retrieve.go`; управление span и передача trace context находятся в `tracing.go`.
В `internal/service/object/` сценарии вынесены в `put.go`, `get.go` и `delete.go`, а
`service.go` содержит зависимости и конструктор.
Контракты Metadata/Storage находятся в `internal/client/client.go`, отдельно
от gRPC-реализаций. Результат GET передаёт вызывающему коду `io.ReadCloser`;
получатель обязан закрыть поток, в том числе при ошибке передачи ответа.

## API

| Метод и путь | Результат |
|---|---|
| `PUT /objects/{bucket}/{key}` | сохранить тело и зарегистрировать текущую версию; `200`, `ETag`, `X-Object-Version-Id` |
| `GET /objects/{bucket}/{key}` | вернуть байты текущей или выбранной версии, `Content-Type`, `Content-Length`, `ETag` |
| `HEAD /objects/{bucket}/{key}` | заголовки без чтения blob из Storage |
| `DELETE /objects/{bucket}/{key}` | `204` после фиксации в Metadata |
| `GET /healthz` | `200 ok` при работающем HTTP-процессе |
| `GET /swagger/index.html` | Swagger UI локального development API |
| `GET /swagger/doc.json` | Swagger/OpenAPI 2.0 схема |

`key` может содержать `/`. Пустые bucket/key не принимаются. HTTP Range, multipart и S3 authentication пока отсутствуют.
Объекты доступны только под `/objects/`; прежний путь `/{bucket}/{key}` больше
не поддерживается. `/swagger/` и `/healthz` относятся к процессу Gateway.
Bucket `swagger` доступен как `/objects/swagger/{key}`. Health
проверяет сам процесс, а не готовность Metadata и Storage.

## Данные и основные сценарии

PUT проверяет существование bucket через Metadata `HeadBucket`, отправляет тело
потоком в Storage `StoreObject`, затем вызывает Metadata `CreateObjectVersion` с
полученным `blob_id`, размером и MD5. HTTP-успех возвращается после ответа
Metadata. Регистрация версии после записи blob не отменяется разрывом
HTTP-соединения; её ограничивает только `METADATA_RPC_TIMEOUT`. GET получает
текущий `blob_id` через `GetObjectMeta` и передаёт ответ Storage
`RetrieveObject` клиенту потоком. Последний байт удерживается до
успешного завершения потока Storage; при ошибке или неверном размере HTTP-ответ
обрывается до передачи полного Content-Length. Для пустого объекта EOF
проверяется до отправки успешного ответа.

Этот путь использует существующий `CreateObjectVersion`, который сразу создаёт
committed-версию. `pending/committed/aborted` orchestration, operation ID и
восстановление после разрыва между записью blob и Metadata ещё не реализованы.
При ошибке Metadata после успешной записи в Storage может остаться blob без
ссылки в каталоге.

Если Metadata успела зарегистрировать версию, но её ответ потерян, PUT тоже
завершится ошибкой, хотя новая версия уже доступна. Поэтому ошибка PUT после
записи blob не определяет итог операции. Автоматический повтор может создать
ещё одну версию: идемпотентность и проверка результата по operation ID пока
отсутствуют.

GET, HEAD и DELETE принимают `?versionId=<UUID>`. DELETE с этим параметром
окончательно удаляет выбранную версию. Без параметра DELETE очищает ключ либо
создаёт маркер в бакете с `versioning_enabled=true`. В ответе на создание или
удаление маркера есть `X-Amz-Delete-Marker: true` и `X-Object-Version-Id`.
После обычного DELETE текущие GET и HEAD возвращают 404 с `X-Error-Code: NoSuchKey`,
пока не появится новая версия или не будет снят маркер. Очистка данных идёт
асинхронно. Перед запуском нового Gateway обязательно обновите Metadata и
примените миграции. Старая версия Metadata игнорирует поле `version_id` в DELETE.

## Конфигурация

| Переменная | Локальное значение по умолчанию | Compose |
|---|---|---|
| `GATEWAY_HTTP_ADDR` | `127.0.0.1:8080` | `:8080` |
| `METADATA_GRPC_ADDR` | `localhost:50052` | `metadata:50052` |
| `METADATA_RPC_TIMEOUT` | `5s` | `${METADATA_RPC_TIMEOUT:-5s}` |
| `STORAGE_GRPC_ADDR` | `localhost:50053` | `storage:50053` |
| `STORAGE_RETRIEVE_CHUNK_SIZE_BYTES` | `1048576` (1 MiB) | `${STORAGE_RETRIEVE_CHUNK_SIZE_BYTES:-1048576}` |
| `LOGGER_LEVEL` | `info` | `info` |
| `LOGGER_AS_JSON` | `false` | `false` |
| `LOGGER_ENABLE_OLTP` | `false` | `false` |
| `OTEL_ENABLED` | `false` | `${GATEWAY_OTEL_ENABLED:-false}` |
| `OTEL_SERVICE_NAME` | `gateway` | `gateway` |
| `OTEL_SERVICE_VERSION` | `dev` | `${GATEWAY_SERVICE_VERSION:-dev}` |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | `localhost:4317` | `${GATEWAY_OTLP_ENDPOINT:-otel-collector:4317}` |
| `OTEL_ENVIRONMENT` | `local` | `${GATEWAY_ENVIRONMENT:-local}` |
| `OTEL_METRICS_PUSH_TIMEOUT` | `30s` | `${GATEWAY_METRICS_PUSH_TIMEOUT:-30s}` |

Каждый Metadata RPC ограничен `METADATA_RPC_TIMEOUT` (положительная duration).
Более короткий deadline исходного контекста сохраняется. Таймаут действует
отдельно на HeadBucket, CreateObjectVersion и GetObjectMeta, не на передачу
байтов Storage; зависший Metadata возвращает HTTP 504. Таймаут регистрации
после записи blob по-прежнему может означать неизвестный итог PUT.

Gateway читает переменные окружения и при наличии файл `.env` из текущего
каталога. Другой файл можно указать через `-config-path`. Как и в Users,
логирование настроено через общий модуль платформы. `LOGGER_ENABLE_OLTP`
управляет экспортом логов, а `OTEL_ENABLED` — экспортом метрик и трейсов; оба по
умолчанию выключены.

Logger, tracing и metrics загружаются отдельными конфигурациями. Они используют
те же общие `OTEL_*` значения для имени сервиса и адреса коллектора;
`OTEL_ENABLED` по-прежнему одновременно включает tracing и metrics.

Compose публикует HTTP-порт только на `127.0.0.1:8080`, поскольку в этом срезе
пока нет клиентской аутентификации и авторизации.

Размер чанка чтения настраивает Storage, а Gateway использует то же значение для
своего gRPC receive limit с небольшим запасом под protobuf envelope. В Compose
это один общий параметр окружения; при отдельном запуске процессов одинаковое
значение нужно передать обоим сервисам.

## Запуск

Из корня репозитория:

```bash
make up-gateway
docker compose --profile services ps gateway metadata storage
```

Команда поднимает Gateway, Metadata, Storage, оба обработчика удаления,
`authz-invalidator` и их зависимости. Kafka запускается после проверки готовности ZooKeeper. Bucket должен быть создан заранее через Metadata. Для запуска вне
Docker поднимите Metadata и Storage, затем:

```bash
cd services/gateway
go run ./cmd/server
```

## Примеры использования

Создайте тестовый bucket через существующий Metadata RPC (нужен `grpcurl`):

```bash
grpcurl -plaintext -d '{"name":"gateway-demo","owner_id":"11111111-1111-4111-8111-111111111111"}' \
  localhost:50052 opens3.metadata.v1.MetadataService/CreateBucket
```

После этого:

```bash
printf 'hello' | curl -i -X PUT -H 'Content-Type: text/plain' --data-binary @- \
  http://127.0.0.1:8080/objects/gateway-demo/example.txt
curl -i http://127.0.0.1:8080/objects/gateway-demo/example.txt
curl -i http://127.0.0.1:8080/healthz
# Swagger UI: http://127.0.0.1:8080/swagger/index.html
```

## Наблюдаемость и диагностика

Ошибки downstream gRPC отображаются в HTTP 400/404/503/504/507 или 502:
нехватка места в Storage при записи — 507, перегрузка Metadata — 503,
отсутствие blob в Storage при существующей версии в Metadata — 502. При
ошибке регистрации уже записанного blob Gateway пишет `blob_id` в лог для
ручной диагностики. Метрики `http_server_requests_total` и
`http_server_request_duration_seconds` содержат HTTP method, нормализованный
route и status. HTTP trace context передаётся в Metadata и streaming-вызовы
Storage. Для логов контейнера: `docker compose logs -f gateway`.

## Разработка и тесты

```bash
make test-gateway
(cd services/gateway && go generate ./pkg/mocks)  # после изменения интерфейсов
make -C services/gateway swagger  # после изменения HTTP-аннотаций
make smoke-gateway-local  # собрать/поднять стенд и проверить PUT/GET/HEAD/DELETE
# Для уже запущенного стенда: make smoke-gateway
docker compose --profile services config --quiet
```

Smoke сам создаёт уникальный bucket `gateway-smoke-<UUID>` и проверяет пустой
объект, бинарные данные больше 20 MiB, chunked PUT без Content-Length и перезапись
ключа. Каждый GET выполняется сразу после PUT, без повторов; проверяются SHA-256,
MD5/ETag, размер, Content-Type и версия. После DELETE проверяются немедленные
404 для GET и HEAD. Во втором бакете с версионированием smoke читает историю,
снимает маркер и окончательно удаляет версию. Тестовые бакеты остаются для диагностики. Нужны Go 1.24.1 и Docker Compose; grpcurl
для smoke не нужен. Общий таймаут smoke — 2 минуты, включая ожидание готовности.
Адреса и таймаут можно задать флагами:

```bash
go run ./services/gateway/cmd/smoke -gateway http://127.0.0.1:8080 -metadata 127.0.0.1:50052 -timeout 3m
```

Тесты разложены по слоям, и каждый факт проверяется в одном месте:

- `internal/client/{metadata,storage}`: gRPC-код → доменная ошибка (`ErrMetadataOverloaded`,
  `ErrInsufficientStorage`, `ErrBlobMissing`), ошибка чтения тела, пустой поток;
  `internal/client/propagation_test.go`: deadline вызывающего доходит до Metadata и Storage.
- `internal/handler/httpapi/errors_test.go`: единственная таблица «ошибка → HTTP-статус».
  Unit-тесты handler (`*_unit_test.go`, minimock) проверяют разбор пути, аргументы вызова
  сервиса, заголовки и закрытие тела (включая обрыв GET), а не повторяют таблицу статусов.
  Каждый case создаёт свой minimock controller; версия генератора minimock закреплена в
  `pkg/mocks/generate.go`.
- `internal/service/object/tests/`: порядок вызовов Metadata и Storage, `WithoutCancel`
  при регистрации версии, отсутствие downstream-вызовов при раннем отказе.
- `internal/handler/httpapi/*_test.go` (component): настоящий HTTP и настоящие gRPC-клиенты
  поверх фейков Metadata/Storage. Проверяют потоковую передачу PUT до EOF, публикацию версии
  только после commit Storage, обрыв GET, отмену клиента и то, что неудачный PUT ничего не
  оставляет (`TestUpstreamFailures`).
- `internal/app`: сборка приложения (`newTestApp`), 503 при недоступном Metadata,
  `METADATA_RPC_TIMEOUT` → 504, graceful shutdown.
- `internal/config/env/config_test.go`: имена переменных и валидация.

Фейки Metadata и Storage общие и лежат в `internal/testkit` (`testkit.New()`, затем
`Dial` для bufconn или `ListenTCP` для настоящего порта). Поведение настраивается полями и
хуками: `FailStore`, `FailRetrieve`, `FailMetadata(err, ops...)`, `OnMetadata`,
`BeforeCommit`, `BeforeNextChunk`. Новый сценарий добавляйте строкой в существующую
таблицу, а не новым фейком. Всё это дополняет smoke с настоящими сервисами.
Изменение protobuf для этого первого среза не требуется.

## Ограничения и дальнейшие работы

Этот локальный HTTP endpoint пока не проверяет пользователя и права, не
резервирует Quota, не поддерживает S3 SigV4 и не обещает атомарность Storage с
Metadata. Следующий шаг для жизненного цикла версии: `operation_id`, создание
pending-версии и отдельная фиксация в Metadata. После этого можно добавить
восстановление зависших операций.

## Связанные документы

- [Metadata](../metadata/README.md) и [Storage](../storage/README.md).
- [Проект политики Gateway](../../docs/gateway-contract-plan.md).
- [Первый запуск](../../GETTING_STARTED.md).
