# Gateway Service

Gateway предоставляет HTTP API Grask для работы с объектами и их версиями.

## Назначение и возможности

Gateway принимает PUT, GET, HEAD и DELETE объекта, передаёт байты в Storage и работает с
каталогом Metadata. Через ListObjectsV2 владелец видит текущие объекты бакета. HTTP-сервер также предоставляет `GET /healthz` и завершает
активные запросы при SIGINT/SIGTERM. Для локальной разработки доступны Swagger
UI, нормализованные HTTP-метрики и трассировка без bucket/key в labels.

## Архитектура и зависимости

```text
HTTP client → Gateway → Metadata gRPC (bucket и версии)
                      → Storage gRPC (байты blob)
                      → Quota gRPC (резерв при PUT и компенсация)
                      → AuthZ gRPC (проверка чтения и управление правами)
                      → Auth.GetIdentity (выпуск и отзыв временных ключей)
```

Для работы с объектами нужны Metadata, один Storage и AuthZ. Для PUT также нужна Quota. Kafka и
PostgreSQL остаются зависимостями Metadata, но Gateway к ним напрямую не
подключается. Внутренние gRPC-соединения в Docker Compose используют plaintext.

## Структура проекта

```text
cmd/server/                 запуск процесса, выбор файла настроек и обработка сигналов
cmd/smoke/                  проверка живого HTTP → Metadata/Storage контура
internal/sigv4/             проверка подписи AWS SDK for Go v2 и SHA-256 потока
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
| `PUT /{bucket}` | CreateBucket, 200 и Location |
| `HEAD /{bucket}` | HeadBucket, 200 и регион, без тела |
| `GET /` | ListBuckets, 200 и XML со своими бакетами |
| `DELETE /{bucket}` | DeleteBucket, 204 для пустого бакета |
| `GET /{bucket}?list-type=2` | список текущих ключей в XML с размером, ETag и временем изменения |
| `PUT /{bucket}/{key}` | сохранить тело и зарегистрировать текущую версию; `200`, `ETag`, `X-Object-Version-Id` |
| `GET /{bucket}/{key}` | вернуть байты текущей или выбранной версии, `Content-Type`, `Content-Length`, `ETag` |
| `HEAD /{bucket}/{key}` | заголовки без чтения blob из Storage |
| `DELETE /{bucket}/{key}` | `204` после фиксации в Metadata |
| `GET /healthz` | `200 ok` при работающем HTTP-процессе |
| `GET /swagger/index.html` | Swagger UI для HTTP API |
| `GET /swagger/doc.json` | Swagger/OpenAPI 2.0 схема |
| `POST /_grask/credentials` | 200 и временная пара ключей по access JWT |
| `DELETE /_grask/credentials` | 204, отзыв временного ключа текущего пользователя |
| `GET /readyz` | 200 при наличии ключей и успешных HealthCheck Metadata, Storage, Quota и AuthZ, иначе 503 |
| `PUT /_grask/grants/{objectUUID}/{userUUID}` | выдать прямое право READ, 204 |
| `DELETE /_grask/grants/{objectUUID}/{userUUID}` | удалить прямую связь HAS_PERMISSION, 204 |

### Управление бакетами

Подпишите запрос ключом пользователя. Gateway берёт UUID владельца из ключа.
Создание принимает пустое тело в регионе `us-east-1`. Версионирование выключено.
Если имя занято, ответ 409 содержит `BucketAlreadyOwnedByYou` для того же владельца
или `BucketAlreadyExists` для другого. ListBuckets возвращает собственные бакеты
без фильтрации и пагинации. Общий доступ к файлу не добавляет бакет в этот список.

Имена следуют [правилам AWS для обычных бакетов](https://docs.aws.amazon.com/AmazonS3/latest/userguide/bucketnamingrules.html)
в общем пространстве имён. Используйте 3–63 символа, строчные латинские буквы,
цифры, точки и дефисы. Первый и последний символы должны быть буквами или цифрами.
Grask дополнительно резервирует пути `healthz`, `readyz`, `swagger`, `objects` и `_grask`.

Чужой бакет даёт 403 при HEAD и DELETE, отсутствующий — 404.
Непустой бакет даёт 409 `BucketNotEmpty`, даже если ListObjectsV2 скрывает все
ключи за маркерами удаления. Удалите все версии и маркеры. После успешного
DELETE имя можно использовать снова. Новому бакету назначается другой UUID.

### Список объектов

Запрос `GET /{bucket}?list-type=2` принимает `prefix`, `max-keys` (0–1000, по умолчанию 1000),
`continuation-token` и `encoding-type=url`. Префикс сравнивается буквально. Ключи
с маркером удаления скрыты. Группировка по `delimiter` и `start-after` пока недоступны.

Для следующей страницы передайте `NextContinuationToken` как `ContinuationToken`
с прежним префиксом. Gateway проверяет подпись токена, владельца и UUID бакета.
После перезапуска Gateway начните с первой страницы. Между запросами каталог может
измениться. Каждый запрос читает отдельный снимок PostgreSQL.

При обновлении сначала разверните Metadata с поддержкой проверки владельца и поколения.
Если старый сервер не подтверждает UUID бакета, Gateway вернёт 502 и не выдаст ключи.

### Подпись и права

Клиент подписывает запрос в заголовке `Authorization` по AWS SigV4, сервис `s3`,
регион `us-east-1`. Подпись включает `host`, `x-amz-date`, `x-amz-content-sha256`,
остальные передаваемые `x-amz-*` и `Content-Type` при наличии. Допуск часов ±15 минут.
Gateway сверяет SHA-256 в конце потока до завершения записи в Storage.
Пустые запросы подписываются с SHA-256 пустой строки. Swagger UI подписи не создаёт.

| Операция | Условие доступа |
|---|---|
| CreateBucket и ListBuckets | Любой действующий ключ пользователя. Владелец определяется по UUID ключа |
| HeadBucket и DeleteBucket | Только владелец, включая запросы администратора |
| ListObjectsV2 | Только владелец бакета. READ на объект и флаг администратора сами по себе не дают доступ к списку |
| GET и HEAD текущего объекта | Владелец бакета или `Check(user:<UUID>, READ, object:<UUID из Metadata>)`. Gateway читает именно проверенную версию |
| GET и HEAD с `versionId` | Только владелец бакета |
| PUT нового ключа или перезапись | Только владелец бакета |
| DELETE текущего объекта или версии | Только владелец бакета |
| Выдача и отзыв доступа | Только владелец бакета. Подписанный запрос без тела, UUID объекта из `X-Grask-Object-Id` ответа HEAD, UUID получателя из Users или конфигурации |

Владение определяется по `buckets.owner_id` в Metadata с момента создания бакета.
Gateway берёт UUID пользователя из проверенного ключа SigV4. Флаг `admin` не
даёт доступа к чужим объектам. Отдельная запись в графе для владельца не нужна.

Gateway не проверяет старые права по пути `object:<bucket>/<key>`. Владелец
выдаёт READ заново по UUID объекта. Перезапись сохраняет UUID и доступ к
текущей версии. Маркер удаления скрывает объект, но сохраняет его UUID.
Если версия снова стала текущей, READ действует и на неё. После окончательного
удаления и создания по тому же пути UUID меняется, прежнее право не действует.
Любой явный `versionId` доступен только владельцу, даже для текущей версии.

При недоступности AuthZ проверка чтения
завершается с 503. Отзыв прямого права не отменяет доступ через группу.
Путь `/{bucket}/{key}` допускает вложенные ключи до 1024 байт UTF-8. Префиксы
`/objects/`, `/swagger/` и `/_grask/` зарезервированы. Для таких имён бакетов
используйте подписанный маршрут `/objects/{bucket}/{key}`.

Ошибки возвращают XML `Error` с `Code`, `Message` и `RequestId`. HEAD возвращает
только заголовки. Идентификатор запроса доступен в `X-Amz-Request-Id` и `X-Request-Id`.
Примеры кодов — 403 `AccessDenied`, 404 `NoSuchKey` или `NoSuchVersion`,
400 `XAmzContentSHA256Mismatch`, 413 `EntityTooLarge`.

### Диапазоны и условное чтение

GET и HEAD принимают один диапазон `bytes=N-M`, `bytes=N-` или `bytes=-N`.
В ответе 206 есть `Content-Range`, размер выбранного участка и ETag полной версии.
Для недостижимого диапазона Gateway возвращает 416 с `Content-Range: bytes */размер`.
Ошибочный формат и несколько диапазонов дают 400. HEAD не обращается в Storage.

После проверки доступа Gateway сравнивает `If-Match` и `If-None-Match` с ETag
выбранной версии. Поддерживаются списки и `*`. Условия по ETag имеют приоритет
над соответствующими датами `If-Unmodified-Since` и `If-Modified-Since`.
Условия проверяются до Range. Ответы 304 и 412 не требуют чтения байтов.
Пример для существующего объекта и настроенного клиента boto3

```python
from botocore.exceptions import ClientError

etag = s3.head_object(**obj)["ETag"]
try:
    result = s3.get_object(**obj, IfNoneMatch=etag)
except ClientError as exc:
    if exc.response["ResponseMetadata"]["HTTPStatusCode"] != 304:
        raise
    print("Версия не изменилась")
else:
    result["Body"].close()
```

Для полного GET со статусом 200 подписанные параметры `response-content-type`,
`response-content-disposition`, `response-content-encoding`, `response-content-language`,
`response-cache-control` и `response-expires` меняют соответствующие заголовки.
Явный выбор маркера удаления владельцем даёт 405 с `Last-Modified` и
`X-Amz-Delete-Marker: true`. Текущий маркер без выбора версии даёт 404.

## Данные и основные сценарии

Перед операцией `ResolveObjectAccess` возвращает владельца, UUID бакета, объекта
и выбранной версии в одном снимке. GET и HEAD фиксируют версию до проверки READ.
Для выдачи и отзыва прав Gateway находит владельца по UUID объекта.

Для каждого HTTP PUT Gateway создаёт собственные UUID операции и файла.
`X-Grask-Operation-Id` связывает ответ с записью в журнале Metadata.
`BeginUpload` сохраняет идентификаторы владельца, бакета и объекта либо отсутствие ключа.
Старая версия остаётся видимой до фиксации новой.

1. `CheckQuota` резервирует одну сохраняемую версию и её размер для `user:<UUID>` и `bucket:<UUID>`. Без Content-Length байты резервируются перед отправкой каждой порции. Превышение лимита даёт 507 `QuotaExceeded`, недоступность Quota — 503.
2. Gateway проверяет SHA-256 и необязательный `Content-MD5` (Base64). Некорректный формат даёт 400 `InvalidDigest`, несовпадение — 400 `BadDigest`. Storage завершает `StoreOwnedObject` только после получения всего потока.
3. `CommitUpload` проверяет поколение и одной транзакцией публикует версию и сохраняет результат. При смене объекта возвращается 409 `OperationAborted`, при смене бакета — 404 `NoSuchBucket`. Только после подтверждения Gateway отправляет 200. Повторного списания нет.
4. После потери ответа Gateway один раз повторяет `CommitUpload` с тем же ID. `AbortUpload` возвращает уже зафиксированную версию либо запрещает позднюю фиксацию и ставит файл в очередь очистки. При подтверждённой неудаче Gateway компенсирует известный резерв через отрицательный `UpdateUsage`.

Отмена клиентского запроса не прерывает завершение записи уже принятого файла.
Если после попытки фиксации исход неизвестен, Gateway сохраняет резерв и отвечает 503.
Повтор HTTP PUT создаёт новую операцию даже при одинаковых байтах. Сначала проверьте
состояние ключа. Для DELETE действует проверка поколения в `DeleteOwnedObject`.

GET получает
текущий `blob_id` через `GetObjectMeta` и передаёт ответ Storage
`RetrieveObject` клиенту потоком. Последний байт удерживается до
успешного завершения потока Storage; при ошибке или неверном размере HTTP-ответ
обрывается до передачи полного Content-Length. Для пустого объекта EOF
проверяется до отправки успешного ответа. Gateway передаёт смещение и длину в Storage.
Принудительный Flush после каждого сообщения не используется. В тесте
`TestGetStreamsBeforeStorageEOF` клиент получает начало файла размером 9 МиБ,
пока Storage удерживает второй чанк. Отмена запроса останавливает поток.

GET, HEAD и DELETE принимают `?versionId=<UUID>`. DELETE с этим параметром
окончательно удаляет выбранную версию. Без параметра DELETE очищает ключ либо
создаёт маркер в бакете с `versioning_enabled=true`. В ответе на создание или
удаление маркера есть `X-Amz-Delete-Marker: true` и `X-Object-Version-Id`.
После обычного DELETE текущие GET и HEAD владельца возвращают 404 с `X-Error-Code: NoSuchKey`,
пока не появится новая версия или не будет снят маркер. Очистка данных идёт
асинхронно. Перед запуском нового Gateway обязательно обновите Metadata и
примените миграции. Старая версия Metadata не поддерживает новые RPC. Gateway не повторяет запрос без проверки владельца.

## Конфигурация

| Переменная | Локальное значение по умолчанию | Compose |
|---|---|---|
| `GATEWAY_KEYS` | JSON-массив ключей | из `.gateway.env` |
| `AUTH_GRPC_ADDR` | `localhost:50050` | `auth:50050` |
| `AUTHZ_GRPC_ADDR` | `localhost:50051` | `authz:50051` |
| `GATEWAY_MAX_OBJECT_BYTES` | `5368709120` (5 GiB) | 1–5368709120 байт на PUT, GET и HEAD |
| `GATEWAY_HTTP_ADDR` | `127.0.0.1:8080` | `:8080` |
| `QUOTA_GRPC_ADDR` | `localhost:50055` | `quota:50055` |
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

Каждый RPC Metadata и Quota ограничен `METADATA_RPC_TIMEOUT` (положительная duration).
Более короткий deadline исходного контекста сохраняется. Таймаут действует
отдельно на каждый вызов. Передача байтов в Storage не ограничена этим таймаутом. Таймаут регистрации
после записи blob по-прежнему может означать неизвестный итог PUT.

Gateway читает переменные окружения и при наличии файл `.env` из текущего
каталога. Другой файл можно указать через `-config-path`. Как и в Users,
логирование настроено через общий модуль платформы. `LOGGER_ENABLE_OLTP`
управляет экспортом логов, а `OTEL_ENABLED` — экспортом метрик и трейсов; оба по
умолчанию выключены.

Logger, tracing и metrics загружаются отдельными конфигурациями. Они используют
те же общие `OTEL_*` значения для имени сервиса и адреса коллектора;
`OTEL_ENABLED` по-прежнему одновременно включает tracing и metrics.

`make gateway-keys` создаёт в корне `.gateway.env` с правами 0600, ключами
администратора и читателя. Повторный запуск сохраняет файл. Каждый элемент
`GATEWAY_KEYS` содержит уникальный `id`, уникальный `secret` от 32 байт,
`user` (UUID) и `admin` (bool). Для ротации обновите файл и пересоздайте
контейнер Gateway. Храните файл и полный вывод `docker compose config` в секрете.
Без ключей объектные запросы закрыты. Порт HTTP привязан к `127.0.0.1:8080`.

Размер чанка чтения настраивает Storage, а Gateway использует то же значение для
своего gRPC receive limit с небольшим запасом под protobuf envelope. В Compose
это один общий параметр окружения; при отдельном запуске процессов одинаковое
значение нужно передать обоим сервисам.

## Запуск

Из корня репозитория:

```bash
make up-gateway
docker compose --profile services ps gateway metadata storage quota authz auth users
```

Команда поднимает Gateway, Auth, Users, AuthZ, Metadata, Storage, Quota, оба обработчика удаления,
`authz-invalidator` и их зависимости. Kafka запускается после проверки готовности ZooKeeper. Бакет можно создать через boto3. Для включения версионирования при создании нужен внутренний RPC Metadata. Для запуска вне
Docker поднимите Metadata, Storage, Quota и AuthZ. Для обмена JWT запустите также Auth с Redis и Users. Затем выполните команды из корня проекта.

```bash
make gateway-keys
go run ./services/gateway/cmd/server -config-path .gateway.env
```

## Примеры использования

### Временные ключи пользователя

Запустите `make up-gateway`. В отдельном окружении Python из корня репозитория
установите зависимости. Первую команду клиента выполняет оператор на хосте
с доступом к внутреннему порту Users. Вторую выполняет пользователь.
Клиент запрашивает пароль через getpass, обновляет сессию, получает ключ,
показывает UUID и срок действия, затем отзывает ключ и завершает сессию.

```bash
python -m pip install grpcio==1.80.0 protobuf==6.33.6 boto3==1.45.7
python -m examples.grask_session create-user reader@example.com --name Reader
python -m examples.grask_session session reader@example.com
```

Для своего приложения используйте [клиент](../../examples/grask_session.py).
После `Session.login` вызовите `credentials(session.access_token())` и передайте
поля `id` и `secret` в boto3, как в примере ниже. Права чтения выдаёт владелец бакета
на UUID пользователя. Повторный POST заменяет текущую пару для всего аккаунта.
Gateway хранит до 4096 активных пар в памяти одной реплики. При перезапуске
временные ключи исчезают. Статические ключи из `.gateway.env` действуют отдельно.

POST и DELETE принимают только `Authorization: Bearer <access JWT>` без тела
и параметров. Gateway вызывает `Auth.GetIdentity` с таймаутом 3 секунды.
Поля `user` и `expires_at` (Unix, секунды) берутся из ответа Auth. Ключ всегда
имеет `admin=false`. Неверный JWT даёт 401, недоступность Auth даёт 503.
`/readyz` проверяет зависимости объектных операций. Сбой Auth блокирует
обмен и отзыв через JWT, ранее выданные пары продолжают работать до истечения.

По умолчанию access JWT действует 15 минут, refresh JWT — час. Logout в Auth
отзывает refresh-сессию. Уже выданный access JWT действителен до своего срока
и позволяет повторно получить ключ. `Session.logout()` сначала запрашивает отзыв
ключа у Gateway и даже при ошибке вызывает Logout в Auth. Для удалённой работы
нужны защищённые каналы, пример использует loopback без TLS.

Чтобы проверить доступ через ReBAC, выполните `make smoke-gateway` и подставьте
имя из строки `Smoke bucket` в команду ниже. Тест создаёт отдельную учётную запись.

```bash
PYTHONPATH=. python services/gateway/tests/identity.py <имя-бакета>
```

### Статический ключ администратора

Проверено с **boto3 1.45.7** и локальными ключами из `make gateway-keys`.
Выполните из корня репозитория в виртуальном окружении Python.

```bash
python -m pip install boto3==1.45.7
python - <<'PYTHON'
import json
from pathlib import Path
import boto3
from botocore.config import Config

keys = json.loads(Path(".gateway.env").read_text().split("=", 1)[1].strip().strip("'"))
admin = next(k for k in keys if k["admin"])
s3 = boto3.client(
    "s3", endpoint_url="http://127.0.0.1:8080", region_name="us-east-1",
    aws_access_key_id=admin["id"], aws_secret_access_key=admin["secret"],
    config=Config(signature_version="s3v4", proxies={}, retries={"max_attempts": 0},
                  s3={"addressing_style": "path", "payload_signing_enabled": True},
                  request_checksum_calculation="when_required",
                  response_checksum_validation="when_required"),
)
from uuid import uuid4

bucket = "grask-demo-" + uuid4().hex
s3.create_bucket(Bucket=bucket)
s3.head_bucket(Bucket=bucket)
print(s3.list_buckets()["Buckets"])
obj = dict(Bucket=bucket, Key="example.txt")
s3.put_object(**obj, Body=b"hello")
for page in s3.get_paginator("list_objects_v2").paginate(Bucket=obj["Bucket"], Prefix="ex"):
    for entry in page.get("Contents", []):
        print(entry["Key"], entry["Size"], entry["ETag"], entry["LastModified"])
print(s3.head_object(**obj)["ContentLength"])
print(s3.get_object(**obj)["Body"].read())
s3.delete_object(**obj)
s3.delete_bucket(Bucket=bucket)
PYTHON
```

Для повторения проверки двух пользователей запустите `make smoke-gateway` и
передайте имя из строки `Smoke bucket` в `python services/gateway/tests/s3.py <имя-бакета>`.
Тест проверяет создание и удаление бакетов двумя владельцами, запрет удаления непустого бакета, повторное использование имени, подмену тела, выдачу и отзыв READ, страницы ListObjectsV2,
Unicode и видимость ключей сразу после PUT и DELETE. Получив READ на один файл,
пользователь по-прежнему получает 403 при запросе списка чужого бакета. Управление правами через `/_grask/` использует botocore.
При запущенных Users и Auth выполните из корня
`PYTHONPATH=. python services/gateway/tests/identity.py <имя-бакета>`.
Тест создаёт две учётные записи и проверяет обмен ключей, выдачу READ,
немедленный отказ после отзыва, повторное создание файла и смену владельца при повторном использовании имени бакета.

После запуска стека из корня выполните `PYTHONPATH=. python services/gateway/tests/upload_quota.py`.
Тест создаёт отдельный бакет, задаёт лимит 8 байт и проверяет компенсацию,
две самостоятельные загрузки, отказ при превышении лимита и сохранность данных.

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
make smoke-gateway-local  # запустить сервисы и проверить PUT/GET/HEAD/DELETE
# Для уже запущенных сервисов: make smoke-gateway
docker compose --profile services config --quiet
```

Smoke сам создаёт уникальный bucket `gateway-smoke-<UUID>` и проверяет пустой
объект, бинарные данные больше 20 MiB, chunked PUT без Content-Length и перезапись
ключа. Каждый GET выполняется сразу после PUT, без повторов; проверяются SHA-256,
MD5/ETag, размер, Content-Type и версия. После DELETE проверяются немедленные
404 для GET и HEAD. Во втором бакете с версионированием smoke читает историю,
снимает маркер и окончательно удаляет версию. Тестовые бакеты остаются для диагностики. Нужны Go 1.26.12 и Docker Compose; grpcurl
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
Для обмена JWT обновите Auth и сгенерированный клиент с RPC `GetIdentity` до запуска Gateway.

## Ограничения и дальнейшие работы

Проверены одиночные операции с объектами. Virtual-host style, presigned URL,
`UNSIGNED-PAYLOAD`, `aws-chunked`, дополнительные контрольные суммы S3, несколько диапазонов,
multipart и настройка версионирования бакета через HTTP пока не поддерживаются. Для обычного HTTP chunked
нужен заранее вычисленный SHA-256. Временные ключи рассчитаны на одну реплику Gateway.
Резервы Quota пока не защищены от потери ответа самого CheckQuota или UpdateUsage.
Сверка после аварии и освобождение квоты при DELETE относятся к #80.
Незавершённые загрузки старше 24 часов Metadata отменяет с очисткой файла.
Срок хранения окончательных результатов журнала предстоит определить в #64.

## Связанные документы

- [Metadata](../metadata/README.md) и [Storage](../storage/README.md).
- [Проект политики Gateway](../../docs/gateway-contract-plan.md).
- [Первый запуск](../../GETTING_STARTED.md).
