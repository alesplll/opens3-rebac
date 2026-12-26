# Metadata Service

Go 1.26.12 gRPC-сервис каталога объектного хранилища: buckets, object keys, versions
и ссылки на blobs в PostgreSQL. Порт gRPC в Compose — `50052`.

## Назначение и возможности

- создание, получение, перечисление и удаление buckets;
- регистрация committed blob-версии и переключение current version;
- получение текущей или конкретной committed версии;
- постраничный список объектов с фильтром prefix;
- удаление метаданных и публикация событий удаления;
- custom проверка PostgreSQL/Kafka, standard gRPC health, metrics и tracing.

Сервис не хранит байты, не проверяет JWT/ReBAC и не вызывает Storage. Переданный
`blob_id` связывается с версией без проверки наличия файла на Storage.

## Архитектура и зависимости

```text
gRPC MetadataService → handler/metadata
                         ├── service/bucket → repository/bucket → PostgreSQL
                         └── service/object → repository/object → PostgreSQL
                                  └── PostgreSQL outbox → Kafka (object-deleted)
```

Service задаёт транзакционные границы, repository выполняет SQL, handler переводит
запросы/ответы и ошибки. Общие DB client, transaction manager, Kafka producer и
observability находятся в `shared/pkg/go-kit`.

| Зависимость | В Compose | С хоста | Назначение |
|---|---|---|---|
| PostgreSQL Metadata | `postgres-metadata:5432` | `localhost:5433` | каталог |
| Kafka | `kafka:29092` | `localhost:9092` | события удаления |
| OTEL Collector | `otel-collector:4317` | `localhost:4317` | экспорт telemetry |

Users использует другую PostgreSQL. Между БД Users и Metadata нет общего FK или
транзакции: `owner_id` хранится как UUID.

## Структура проекта

```text
cmd/server/                        точка входа
internal/app/                      wiring и lifecycle
internal/config/                   env configuration
internal/handler/metadata/         transport всех RPC
internal/service/bucket/           bucket operations
internal/service/object/           version/catalog operations
internal/repository/bucket/        SQL buckets
internal/repository/object/        SQL objects/versions
internal/outbox/                   доставка команд очистки в Kafka
internal/model/                    domain model
pkg/mocks/                         minimock dependencies
migrations/                        PostgreSQL schema (goose)
```

## API

Wire-контракт: [metadata.proto](../../shared/api/metadata/v1/metadata.proto),
`opens3.metadata.v1.MetadataService`. Комментарии proto о будущем Gateway/cleanup
не подтверждают наличие этих consumers; текущее поведение описано ниже.

| RPC | Вход / результат |
|---|---|
| `CreateBucket` | name + owner_id → bucket_id + created_at |
| `GetBucket` | bucket_name → BucketInfo |
| `HeadBucket` | bucket_name → exists, bucket_id, owner_id |
| `ListBuckets` | owner_id → список принадлежащих ему buckets |
| `DeleteBucket` | внутренний вызов по имени для доверенных клиентов |
| `DeleteOwnedBucket` | Gateway передаёт bucket_name, owner_id и bucket_id. Удалить можно только своё пустое поколение бакета |
| `ResolveObjectAccess` | bucket_name + key + опциональный version_id либо object_id → bucket_id, owner_id, object_id, version_id либо delete_marker_id и marker_modified_ms для маркера |
| `CreateOwnedObjectVersion` | Параметры CreateObjectVersion, обязательные bucket_id и owner_id, expected_object_id → object_id, version_id, created_at |
| `DeleteOwnedObject` | Параметры DeleteObjectMeta, bucket_id, owner_id, expected_object_id → результат удаления |
| `CreateObjectVersion` | bucket_name, bucket_id, key, blob_id, size_bytes, etag, content_type → object_id, version_id |
| `GetObjectMeta` | bucket_name, key, необязательный version_id → blob_id и metadata |
| `ListObjects` | bucket_name, prefix, continuation_token, max_keys, необязательная пара owner_id и bucket_id → объекты и следующий token |
| `DeleteObjectMeta` | bucket_name + key + опциональный version_id → object_id, version_id, blob_id, delete_marker, success |
| `HealthCheck` | пустой запрос → SERVING / NOT_SERVING по PostgreSQL и Kafka |

`last_modified` сейчас берётся из `versions.created_at`. ListObjects выбирает
active objects с current committed blob version, сортирует по key; token — последний
key предыдущей страницы. `max_keys <= 0` или `> 1000` нормализуется к 1000.
`is_truncated=true`, когда после текущей страницы есть ещё совпадающий ключ.
Prefix сравнивается буквально, в том числе для `%`, `_` и обратной косой черты.
Если переданы `owner_id` и `bucket_id`, запрос сверяет владельца и UUID бакета
в одном снимке базы данных с выборкой объектов. При несовпадении возвращается
`NotFound`. Успешный ответ подтверждает проверенный `bucket_id`.

## Данные и основные сценарии

### Схема каталога

```text
buckets (id, name UNIQUE, owner_id, versioning_enabled)
  └── objects (id, bucket_id, key, status,
               current_version_id, pending_version_id; UNIQUE(bucket_id, key))
        └── versions (id, object_id, version_number, kind, state,
                      blob_id, size_bytes, etag, content_type,
                      created_at, committed_at, aborted_at)
```

[Миграция](migrations/20260423000000_init.sql) определяет `kind=blob/delete_marker`,
`state=pending/committed/aborted`, deferred FK указателей версий и уникальность
`(object_id, version_number)`. Журнал PUT хранится отдельно от состояния версий.

### Регистрация версии

[UploadService](../../shared/api/metadata/v1/upload.proto) использует [журнал PUT](migrations/20261226000000_upload_operations.sql).
`BeginUpload` резервирует пару UUID операции и файла. `CommitUpload` блокирует строку
операции, вызывает `CreateOwnedObjectVersion` и сохраняет исход в той же транзакции.
Повтор с теми же данными возвращает прежний результат. Изменение параметров
для того же ID вызывает конфликт. `AbortUpload` возвращает опубликованную версию
или отменяет операцию и записывает команду очистки. Раз в минуту Metadata
отменяет до 100 незавершённых операций старше 24 часов. Записи о завершении
сохраняются после удаления бакета. Для DELETE используется `DeleteOwnedObject`.

Metadata сверяет владельца и UUID бакета, затем блокирует строку ключа и сверяет
её UUID в транзакции изменения. Пустой `expected_object_id` требует отсутствия
ключа. В этом случае блокировка бакета исключает конкурентную вставку на время
проверки и изменения. При конфликте загруженный, но неопубликованный blob попадает
в очередь очистки. Прямые RPC без проверки владельца предназначены для доверенных
внутренних вызовов. Обновляйте Metadata перед Gateway.

Текущий `CreateObjectVersion` выполняет в одной READ COMMITTED транзакции:

1. Проверку поколения бакета под FOR KEY SHARE и upsert объекта по bucket/key.
2. Блокировку строки объекта и выделение `MAX(version_number)+1`.
3. Insert committed blob version с `committed_at`.
4. Обновление `current_version_id`.

Блокировка и INSERT должны оставаться в одной транзакции. Старые версии не
удаляются при overwrite. Повторный `blob_id` отклоняется. Реестр `registered_blobs` сохраняет UUID
и после удаления, чтобы запоздалая команда не затронула новый файл.
Перед миграцией проверьте дубликаты через `SELECT blob_id FROM versions WHERE
blob_id IS NOT NULL GROUP BY blob_id HAVING count(*) > 1`. При их наличии
миграция остановится до устранения неоднозначности владельца.

Будущий coordinator сначала получает успешный Storage commit, затем регистрирует
Metadata version и только после этого возвращает внешний успех. Это целевой
межсервисный flow; атомарной транзакции между файлом и PostgreSQL сейчас нет.

### Удаление и Kafka

| Topic из development config | Key | JSON payload | Текущая доставка |
|---|---|---|---|
| `object-deleted` | object_id | event_id, generation, object_id, version_id, blob_id, retire_object | transactional outbox, возможны повторы |
| `bucket-deleted` | bucket_id | `event_id`, `bucket_id`, `generation`, `bucket_name` | transactional outbox, возможны повторы |

При создании бакета задайте `versioning_enabled: true`, если требуется история
после DELETE. По умолчанию флаг выключен, включая существующие бакеты.
Без версионирования удаление ключа ставит в очередь все его blob, включая
прежние PUT. Повтор для отсутствующего ключа успешен. С версионированием каждый
DELETE без версии создаёт новый текущий маркер. GET и ListObjects скрывают ключ,
история и объём данных сохраняются. Явный `version_id` удаляет одну версию.
При удалении текущей версии становится видна предыдущая committed-версия, если
она не является маркером.

Функция [delete_object](migrations/20261223000000_delete_object.sql) блокирует
объект и меняет каталог вместе с очередью. Успех RPC следует за фиксацией
транзакции. Фоновый процесс Metadata читает `object_delete_outbox` с
`FOR UPDATE SKIP LOCKED` и удаляет запись после подтверждения Kafka.
Проверить очередь можно через `SELECT count(*), min(created_at) FROM object_delete_outbox`.
Поколение равно UUID строки объекта. Повторный PUT после окончательного удаления
получает новый UUID. Только `retire_object=true` разрешает очистку прав поколения.
В Compose переменная `KAFKA_OBJECT_DELETED_TOPIC` из окружения Compose
задаёт общий топик Metadata и двух обработчиков (по умолчанию `object-deleted`).
После подтверждения брокера контролируйте отставание обеих групп потребителей.
Срок хранения Kafka должен превышать возможный простой обработчиков. Старые
сообщения без поколения пропускаются с предупреждением.

### Удаление бакета и конкурентный PUT

Примените [миграцию очереди](migrations/20261225000000_bucket_delete_outbox.sql)
до обновления Metadata. Обновите все экземпляры Metadata перед Gateway.

DeleteOwnedBucket блокирует строку бакета через FOR UPDATE, сверяет UUID и владельца,
затем отдельным запросом проверяет все строки objects. Любая версия, маркер или
незавершённая запись сохраняет строку объекта и блокирует удаление. Внутренние
multipart-сессии Storage пока не привязаны к бакету. Публичный multipart появится в #58.

Создание версии берёт FOR KEY SHARE на бакет с UUID, который Gateway получил до
передачи файла. Если удаление выиграло гонку, запись не переходит в новый бакет.
Metadata резервирует ещё не зарегистрированный blob в registered_blobs и ставит
в object_delete_outbox команду с отдельными UUID отклонённой записи и версии,
`retire_object=false`. Повтор не удалит уже опубликованный файл. Если Metadata
вообще не получила запрос, сверка потерянных файлов остаётся задачей #81.

Удаление бакета и вставка в bucket_delete_outbox фиксируются вместе.
Отдельный обработчик отправляет событие в Kafka с ключом UUID бакета и удаляет
запись после подтверждения. Повтор сохраняет event_id и generation. Потребитель
не должен разрешать имя заново. Storage удаляет только конкретные blob по командам
object-deleted. Удалять по имени бакета в файловой системе нечего.

## Конфигурация

Go загружает `.env` из текущего каталога; можно передать `-config-path`. Уже
заданные переменные окружения имеют приоритет. Compose читает сервисный
[.env](.env); значения в нём используются при локальном запуске.

| Переменные | Значение / назначение |
|---|---|
| `GRPC_HOST`, `GRPC_PORT` | обязательные; в Compose `0.0.0.0`, `50052` |
| `PG_DSN` | необязательная готовая строка подключения, приоритет над полями PG |
| `PG_HOST`, `PG_PORT_INNER`, `PG_DATABASE_NAME`, `PG_USER`, `PG_PASSWORD` | обязательный полный набор, если PG_DSN не задан |
| `PG_SSL_MODE`, `PG_TIMEOUT`, `PG_LOGGING` | defaults кода `disable`, `5s`, `false` |
| `KAFKA_BOOTSTRAP` | обязательный, Compose `kafka:29092` |
| `KAFKA_OBJECT_DELETED_TOPIC`, `KAFKA_BUCKET_DELETED_TOPIC` | обязательные; `object-deleted`, `bucket-deleted` |
| `RATE_LIMITER_LIMIT`, `RATE_LIMITER_PERIOD` | defaults `100`, `1s`, локальный limiter |
| `LOGGER_LEVEL`, `LOGGER_AS_JSON`, `LOGGER_ENABLE_OLTP` | обязательные настройки Go logger; написание **OLTP** соответствует коду |
| `OTEL_SERVICE_NAME`, `OTEL_SERVICE_VERSION`, `OTEL_ENVIRONMENT` | обязательные атрибуты telemetry |
| `OTEL_EXPORTER_OTLP_ENDPOINT`, `OTEL_METRICS_PUSH_TIMEOUT` | обязательные endpoint и timeout |

Парсинг и полный набор: [internal/config/env](internal/config/env). Credentials
базы должны совпадать с PostgreSQL и migrator; смена env не меняет пароль уже
инициализированного volume.

## Запуск

### Docker

Из корня репозитория:

```bash
docker compose --profile services up --build -d metadata
docker compose ps -a migrator-metadata metadata
docker compose logs -f metadata
```

Compose дожидается PostgreSQL/Kafka и успешного `migrator-metadata`.
Приложение само миграции не запускает.

### Локальный Go и зависимости в Docker

Из корня:

```bash
docker compose --profile services up --build -d migrator-metadata kafka
docker compose --profile services stop metadata
cd services/metadata
PG_HOST=localhost PG_PORT_INNER=5433 KAFKA_BOOTSTRAP=localhost:9092 \
  OTEL_EXPORTER_OTLP_ENDPOINT=localhost:4317 go run ./cmd/server
```

Перед запуском дождитесь завершения мигратора с кодом 0 и готовности Kafka.
Для экспорта telemetry поднимите `make up-observability` из корня.

## Примеры использования

`grpcurl` работает с reflection. Создание демонстрационного bucket:

```bash
grpcurl -plaintext -d '{"name":"docs-demo","owner_id":"550e8400-e29b-41d4-a716-446655440000"}' \
  localhost:50052 opens3.metadata.v1.MetadataService/CreateBucket
grpcurl -plaintext -d '{"bucket_name":"docs-demo"}' \
  localhost:50052 opens3.metadata.v1.MetadataService/GetBucket
```

Сначала сохраните blob по примеру [Storage](../storage/README.md), затем подставьте
полученные blobId/checksumMd5; размер должен соответствовать файлу:

```bash
grpcurl -plaintext -d '{"bucket_name":"docs-demo","key":"example.txt","blob_id":"<blob-id>","size_bytes":"3","etag":"<checksum-md5>","content_type":"text/plain"}' \
  localhost:50052 opens3.metadata.v1.MetadataService/CreateObjectVersion
grpcurl -plaintext -d '{"bucket_name":"docs-demo","key":"example.txt"}' \
  localhost:50052 opens3.metadata.v1.MetadataService/GetObjectMeta
grpcurl -plaintext -d '{"bucket_name":"docs-demo","max_keys":10}' \
  localhost:50052 opens3.metadata.v1.MetadataService/ListObjects
```

Для удаления демообъекта вызовите `DeleteObjectMeta` с теми же bucket_name и key.
Файлы и права удаляются асинхронно при запущенных обработчиках очистки.

## Наблюдаемость и диагностика

```bash
grpcurl -plaintext localhost:50052 grpc.health.v1.Health/Check
grpcurl -plaintext -d '{}' localhost:50052 opens3.metadata.v1.MetadataService/HealthCheck
```

Первый endpoint отражает lifecycle статус процесса; второй выполняет PostgreSQL
Ping и Kafka RefreshMetadata. TCP-доступность не доказывает готовность зависимостей.

При ошибке подключения проверьте container/host адреса; при missing tables —
логи `migrator-metadata`; при ошибке delete/publish проверьте состояние каталога
перед повтором. Structured logs, metrics и spans экспортируются через Go kit.

## Разработка и тесты

Unit tests (из сервиса):

```bash
cd services/metadata
go test ./...
```

Repository integration tests (из корня; отдельная тестовая БД):

```bash
make test-metadata-integration-local
make down-e2e
```

Без автоматического запуска контейнера: `make up-e2e`, затем
`make test-metadata-integration`. Пакеты запускаются последовательно (`-p 1`),
поскольку используют одну тестовую БД. Не запускайте несколько таких команд
одновременно против этой БД. Suite пересоздаёт схему и чистит таблицы —
используйте конфигурацию [e2e](../../e2e/README.md), а не development/рабочую БД.
Тест выдачи version_number: [insert_version_integration_test.go](internal/repository/object/tests/insert_version_integration_test.go).

После изменения wire schema из корня выполните `make install-deps`, затем
`make generate-metadata-go` / `make generate-metadata-py` с установленным `protoc`.
Generated outputs вручную не редактируются.

## Ограничения и дальнейшие работы

- переключение режима существующего бакета и pending/finalize пока отсутствуют;
- реестр использованных UUID растёт вместе с числом зарегистрированных blob;
- нет межсервисной аутентификации или проверки owner_id по identity;
- prefix/pagination имеют описанные выше отличия от внешнего S3-контракта;
- проверка непустоты bucket и конкурентное создание объектов требуют согласования
  lifecycle; наличие транзакции само по себе не доказывает нужную сериализацию.

## Связанные документы

- [Обзор проекта](../../README.md) и [первый запуск](../../GETTING_STARTED.md).
- [Карта документации](../../docs/README.md).
- [Проверка исправлений C01–C03](../../docs/documentation-review-2026-09-11.md).
- [План согласования Storage и Metadata](../../docs/storage-service-implementation-plan.md).
