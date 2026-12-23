# AuthZ Service

Python 3.12 gRPC-сервис Relationship-Based Access Control. Хранит graph в Neo4j,
кэширует решения в Redis и публикует audit/tuple events в Kafka.

## Назначение и возможности

Проверка доступа, запись/удаление отношений, чтение прямых связей и диагностика зависимостей. Аутентификацию клиента и авторизацию инициатора изменения прав должен выполнять вызывающий компонент.

## Архитектура и зависимости

```text
gRPC PermissionService
        ↓
PermissionServiceServicer
        ├── Redis decision cache
        ├── Neo4j relationship store
        └── Kafka producer

authz-invalidator: Neo4j outbox → Kafka → UNLINK в Redis
```

Neo4j хранит отношения и версии прав. Процесс `authz-invalidator` публикует
изменения и освобождает память в Redis. Задержка Kafka не продлевает доступ.

## Структура проекта

```text
entrypoints/server/main.py                 gRPC process
entrypoints/server/servicer.py             protobuf transport
entrypoints/cache_invalidator.py           cache invalidation process
internal/permission/service.py             application logic
internal/repositories/neo4j/               graph queries
internal/repositories/cache/               Redis cache и consumer
internal/repositories/kafka/               producer
internal/config.py                          environment configuration
tests/unit/                                 isolated tests
tests/integration/                          Neo4j-backed tests
```

Generated Python protobuf находится в `shared/pkg/py`; его не редактируют вручную.

## API

Source of truth: `shared/api/authz/v1/authz.proto`, package
`opens3.authz.v1`, service `PermissionService`.

| RPC | Поведение |
|---|---|
| `Check` | проверка версий → кэш или граф → сверка версий → аудит |
| `WriteTuple` | добавить relation в Neo4j и записать событие в outbox |
| `DeleteTuple` | удалить точную relation и записать событие в outbox при успехе |
| `Read` | вернуть прямые исходящие relations subject |
| `HealthCheck` | custom проверка Neo4j/Redis |

Стандартный `grpc.health.v1.Health` также зарегистрирован, но получает SERVING при
старте процесса и не вызывает зависимости для каждого probe.

### Как выполняется Check

1. Сервис проверяет действие и читает из Neo4j версии членства субъекта и прав на ресурс.
2. По этим версиям Redis возвращает сохранённое решение. При промахе сервис проверяет граф и записывает результат в Redis под исходными версиями.
3. Сервис повторно читает обе версии. Если они изменились, проверка начинается заново. После трёх неудачных попыток RPC возвращает `UNAVAILABLE`.
4. Сервис отправляет в Kafka только итоговое решение.

Публикация audit event не входит в атомарную транзакцию graph read. Ошибка callback доставки Kafka логируется. Синхронное исключение из `produce()`
не перехватывается в Check и может прервать RPC; гарантии независимости ответа от
ошибок аудита пока нет.

## Данные и основные сценарии

### Модель отношений

Публичный protobuf принимает:

- `MEMBER_OF`: user/group → group;
- `HAS_PERMISSION`: user/group → bucket/object с permission level;
- `PARENT_OF`: resource → resource.

Уровни: `admin > delete > create > write > read`; уровень разрешает запрошенное
действие того же или более низкого уровня. Для владельца в публичном API нужно
использовать `HAS_PERMISSION` + `ADMIN`. `OWNER_OF` читается store только как
legacy relation и отсутствует в публичном enum.

Текущий `Check` следует по цепочке `MEMBER_OF` и ищет `HAS_PERMISSION` на точно
запрошенном ресурсе. Само наличие `PARENT_OF` не даёт наследование прав
bucket → object. Такое наследование требует отдельной политики и тестов.

Entity IDs используются в формате:

```text
user:<uuid>
group:<name>
bucket:<name>
object:<metadata_object_uuid>
```

Для объектов используйте `object_id` из Metadata. После окончательного удаления
и повторной записи ключа этот UUID меняется. Обработчик `authz-cleanup` читает
`object-deleted` в группе `object-cleanup-authz-v1`. При `retire_object=true`
он удаляет прямые права на указанный UUID, меняет версию прав и записывает
события в Neo4j outbox в одной транзакции. Повтор без прав ничего не меняет.
Маркер и удаление одной из нескольких версий сохраняют права. Старые ресурсы
`object:<bucket>/<key>` требуют отдельной миграции, поскольку путь не определяет
поколение. Gateway пока сам не создаёт и не проверяет права.

Servicer валидирует protobuf enums. Полная проверка всех строковых prefixes пока
не является гарантией API.

Пример цепочки:

```text
(user:alex)-[:MEMBER_OF]->(group:devops)
(group:devops)-[:HAS_PERMISSION {level: "admin"}]->(bucket:logs)
```

Она разрешает действия на `bucket:logs` согласно hierarchy уровней. Она не
разрешает автоматически действие на `object:<metadata_object_uuid>`, пока в query явно не
реализована семантика `PARENT_OF`.

### Свойства узлов и рёбер

`WriteTuple` проставляет:

| Свойство | Где | Смысл |
|---|---|---|
| `created_at` | узлы и рёбра | момент появления, миллисекунды |
| `updated_at` | рёбра | момент последней записи кортежа, миллисекунды |
| `actor` | рёбра | инициатор изменения из `WriteTupleRequest.actor`, если он передан |

Время проставляет сама база функцией `timestamp()`; сервис его не вычисляет и не
передаёт параметром. Поэтому метки не зависят от часов конкретного экземпляра
AuthZ и сравнимы между собой на всём графе. Повторная запись того же кортежа
сохраняет `created_at` и сдвигает `updated_at`.

### Кэш и отзыв доступа

**Гарантия отзыва.** После успешного `DeleteTuple` допустимо **0 устаревших ALLOW**
для проверок, начатых после ответа, если других путей доступа и повторной выдачи
нет. Параллельный `Check` повторяется, если отзыв завершился до начала финальной
сверки версий. Пересекающиеся операции могут упорядочиться в момент сверки.
Ответ, уже принятый до отзыва, может прийти клиенту позже по сети.

При изменении `HAS_PERMISSION` меняется версия ресурса для всех действий и
субъектов. Изменение `MEMBER_OF` обновляет версию исходного субъекта и всех,
кто входит в него по цепочке членства. Например, удаление связи группы A
с группой B обновит версии A и всех участников A, включая вложенные группы.
Изменения членства сериализуются на узле `AuthzLock`, чтобы параллельные правки
соседних связей не пропустили участников. Наследования bucket → object нет.

Redis хранит hash `auth_decision:v2:<версия ресурса>:<ресурс>`. Поле кодирует
JSON-массив из субъекта, действия и версии членства. Запоздалый результат
сохраняется только под прежними версиями. `HSET` и `EXPIRE 30 NX` выполняются
в одной транзакции Redis 7+. Срок жизни всего hash ограничен 30 секундами
от первой записи. Чтение и добавление полей его не продлевают.

Гарантия рассчитана на один актуальный Neo4j, как в Compose. Все изменения прав
должны проходить через обновлённый AuthZ. При переходе остановите старые экземпляры
до запуска новых. При старте нужны права на создание ограничений уникальности
для идентификаторов узлов каждого типа, блокировки и событий. Если на пустой БД
сервер и обработчики одновременно создают ограничения, драйвер ограниченно
повторяет транзакцию при `Neo.TransientError.Transaction.DeadlockDetected`.
Перед обновлением
устраните дубликаты идентификаторов внутри одной метки.

### Kafka

Текущая конфигурация использует один producer с topic `auth-changes` по умолчанию.
Туда отправляются tuple events и authorization decisions. Payload решения содержит
`event_type`, `subject`, `action`, `object` и `timestamp` (миллисекунды); он не содержит
документированные ранее `from_cache`, `level` или `timestamp_ms`; отдельного
`allowed` тоже нет — решение закодировано в `ACCESS_GRANTED` / `ACCESS_DENIED`.

Изменение графа, новые версии и запись `AuthzOutbox` фиксируются одной
транзакцией Neo4j. У события есть `event_id` и время `timestamp` из этой
транзакции. Процесс `authz-invalidator` отправляет события пачками до 100 записей
и удаляет из outbox только подтверждённые Kafka. После сбоя возможны повторы.
Для ресурса событие содержит прежнюю версию `previous`. Обработчик удаляет
только соответствующий hash через `UNLINK`, поэтому повторы и перестановка
событий безопасны. Устаревшие поля членства исчезают по TTL.

При остановке обработчика события накапливаются в Neo4j. Проверяйте размер
очереди запросом `MATCH (e:AuthzOutbox) RETURN count(e)` и состояние контейнера
через `docker compose ps authz-invalidator`. Проверка готовности отслеживает
цикл обработки, доступность Neo4j, Redis, Kafka и назначение партиций.
Аудит самих решений остаётся асинхронным и не проходит через outbox.

## Конфигурация

Поддерживаются переменные из `internal/config.py`, в частности:

```dotenv
NEO4J_URI=bolt://neo4j:7687
NEO4J_USER=neo4j
NEO4J_PASSWORD=password123
REDIS_HOST=redis
REDIS_PORT=6379
KAFKA_BOOTSTRAP=kafka:29092
GRPC_PORT=50051
```

`CACHE_TTL_SECONDS`, `KAFKA_AUDIT_TOPIC` и `CHANGES_TOPIC` сейчас не читаются
кодом. Development defaults не подходят для production secrets.

При запуске Python process с хоста container names `neo4j`, `redis` и `kafka`
нужно заменить адресами, доступными с host, либо опубликованными портами.

### Telemetry и defaults

| Переменная | Default кода |
|---|---|
| `NEO4J_URI`, `NEO4J_USER`, `NEO4J_PASSWORD` | `bolt://localhost:7687`, `neo4j`, `password123` (только dev) |
| `REDIS_HOST`, `REDIS_PORT` | `localhost`, `6379` |
| `KAFKA_BOOTSTRAP`, `GRPC_PORT` | `localhost:9092`, `50051` |
| `LOGGER_LEVEL`, `LOGGER_AS_JSON`, `LOGGER_ENABLE_OTLP` | `info`, `true`, `false` |
| `OTEL_METRICS_PUSH_INTERVAL`, `OTEL_EXPORTER_OTLP_ENDPOINT` | `60` секунд, `localhost:4317` |
| `OTEL_ENVIRONMENT`, `OTEL_SERVICE_NAME`, `OTEL_SERVICE_VERSION` | `development`, `authz`, `0.1.0` |

В Python переменная logger называется `LOGGER_ENABLE_OTLP`; в Go —
`LOGGER_ENABLE_OLTP`. Не унифицируйте написание в документации без изменения parser.
Decision cache использует Redis DB 0 и prefix `auth_decision` по constructor defaults;
TTL задан в service, отдельной env для него сейчас нет.

## Запуск

Полностью в Docker, из корня репозитория:

```bash
docker compose --profile services up --build -d authz authz-invalidator
docker compose logs -f authz authz-invalidator
```

### Локальный Python и зависимости в Docker

Из корня репозитория (Python 3.12; `pip` устанавливает зависимости из pyproject):

```bash
docker compose up -d neo4j redis kafka
docker compose --profile services stop authz authz-invalidator authz-cleanup
cd services/authz
python3 -m venv .venv
source .venv/bin/activate
python -m pip install -e '.[test]'
NEO4J_URI=bolt://localhost:7687 REDIS_HOST=localhost KAFKA_BOOTSTRAP=localhost:9092 \
  OTEL_EXPORTER_OTLP_ENDPOINT=localhost:4317 python -m entrypoints.server.main
```

Дождитесь готовности зависимостей в `docker compose ps`. Пароль Neo4j по умолчанию
`password123`; при изменении стенда задайте `NEO4J_PASSWORD` в окружении. Python
config не загружает `.env` автоматически. Entry point сам добавляет корень для
импортов `shared`; editable install обеспечивает импорты `internal`/`entrypoints`.

В другом терминале, из `services/authz`, с активированной той же `.venv`:

```bash
python -m entrypoints.cache_invalidator
```

Оба процесса читают адреса из одного `Config`. Для запуска с хоста по умолчанию используются опубликованные локальные порты.
При первом запуске обработчик создаёт `auth-changes` с настройками брокера. Если права на создание топиков ограничены, подготовьте его заранее.

Docker image нужно собирать с root context:

```bash
docker build -f services/authz/Dockerfile .
```

### Проверка gRPC

Если установлен `grpcurl`, reflection и health можно проверить так:

```bash
grpcurl -plaintext localhost:50051 list
grpcurl -plaintext localhost:50051 grpc.health.v1.Health/Check
```

Для `Check`/`WriteTuple` поля и enum values нужно брать из
`shared/api/authz/v1/authz.proto`, чтобы примеры не расходились с generated API.

## Примеры использования

Команды изменяют только демонстрационное отношение в локальном графе. В публичном
API перед изменением прав потребуется аутентификация инициатора и ADMIN-check.

```bash
grpcurl -plaintext -d '{"subject":"user:550e8400-e29b-41d4-a716-446655440000","relation":"RELATION_HAS_PERMISSION","object":"bucket:docs-demo","level":"PERMISSION_LEVEL_ADMIN"}' \
  localhost:50051 opens3.authz.v1.PermissionService/WriteTuple
grpcurl -plaintext -d '{"subject":"user:550e8400-e29b-41d4-a716-446655440000","action":"ACTION_READ","object":"bucket:docs-demo"}' \
  localhost:50051 opens3.authz.v1.PermissionService/Check
grpcurl -plaintext -d '{"subject":"user:550e8400-e29b-41d4-a716-446655440000"}' \
  localhost:50051 opens3.authz.v1.PermissionService/Read
grpcurl -plaintext -d '{"subject":"user:550e8400-e29b-41d4-a716-446655440000","relation":"RELATION_HAS_PERMISSION","object":"bucket:docs-demo"}' \
  localhost:50051 opens3.authz.v1.PermissionService/DeleteTuple
```

После удаления прежнее решение может оставаться в кэше. `allowed=false` — нормальный
ответ Check, а не gRPC `PERMISSION_DENIED`. Неизвестный/нулевой action или relation,
а также отсутствующий level для HAS_PERMISSION дают `INVALID_ARGUMENT`.
Остальные исключения не имеют общего явного mapping в servicer; не полагайтесь
на обещанный `UNAVAILABLE` для каждой ошибки инфраструктуры.

## Наблюдаемость и диагностика

Сервис создаёт traces, metrics и structured logs для transport и repository
operations. Их доставка зависит от OTEL endpoint и запущенного collector. Custom
HealthCheck проверяет Neo4j/Redis, standard health отражает lifecycle process.

## Разработка и тесты

Coverage (из каталога сервиса, после установки `.[test]`):

```bash
python -m pytest tests/unit -v --cov=internal --cov=entrypoints --cov-report=term-missing
```

Конфигурация integration fixtures находится в [tests/integration/conftest.py](tests/integration/conftest.py).
Недоступный Neo4j может приводить к skip: проверяйте summary тестов.

### Тесты

```bash
cd services/authz
python3 -m pytest tests/unit -v
python3 -m pytest tests/integration -v -m integration
```

**Запускайте только на отдельной тестовой БД.** Тесты очищают граф целиком.
Для тестов отзыва нужны Neo4j и Redis 7+, остановите обработчик outbox. Python-каталог `internal` является соглашением
структуры, а не языковым запретом импорта.

### Proto regeneration

Общие bindings генерируются из корня:

```bash
make generate
```

После изменения proto нужно обновить generated Go/Python outputs и проверить все
сервисы, которые импортируют `PermissionService`.

## Ограничения и дальнейшие работы

- текущая модель не наследует permission через `PARENT_OF`;
- даже попадание в кэш требует двух чтений версий в Neo4j;
- стоимость изменения членства растёт с числом затронутых участников;
- для доставки событий нужен отдельный процесс `authz-invalidator`;
- внешний S3 resource/action mapping должен быть согласован в Gateway.

Варианты наследования ресурсов: materialized direct tuples, traversal
`PARENT_OF` во время Check или предварительно вычисленные permissions. Выбор
зависит от глубины graph, стоимости revoke и допустимой latency.

## Связанные документы

- [Обзор проекта](../../README.md) и [первый запуск](../../GETTING_STARTED.md).
- [Карта документации](../../docs/README.md).
- [Правила разработки](../../AGENTS.md).
