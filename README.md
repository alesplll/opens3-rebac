<p align="center">
  <img src="https://img.shields.io/badge/Go-1.24.1-00ADD8?logo=go" alt="Go 1.24.1" />
  <img src="https://img.shields.io/badge/Python-3.12-3776AB?logo=python&logoColor=white" alt="Python 3.12" />
  <img src="https://img.shields.io/badge/Rust-1.95-000000?logo=rust&logoColor=white" alt="Rust 1.95" />
  <img src="https://img.shields.io/badge/gRPC-Protobuf-00C7B7?logo=google-cloud&logoColor=white" alt="gRPC and Protobuf" />
</p>

<h1 align="center">Grask</h1>

<p align="center">
  Учебный монорепозиторий сервисов для объектного хранилища с ReBAC-авторизацией.
</p>

## Текущее состояние

В репозитории реализованы внутренние gRPC-сервисы Auth, Users, AuthZ, Metadata,
Storage и Quota, а также локальный экспериментальный HTTP Gateway для PUT/GET/HEAD/DELETE
поверх Metadata и Storage. В Gateway пока нет Auth/AuthZ, квоты и SigV4, поэтому
его нельзя открывать наружу и использовать как S3 endpoint для `aws-cli`, boto3
и других стандартных S3 клиентов. Диаграммы распределённого хранения,
репликации и части Kafka-flow в `docs/` и Wiki описывают проектируемую архитектуру.

| Сервис | Реализация | Порт на хосте | Основные зависимости |
|---|---|---:|---|
| Auth | Go | 50050 | Users, Redis |
| AuthZ | Python | 50051 | Neo4j, Redis, Kafka |
| Metadata | Go | 50052 | PostgreSQL, Kafka |
| Storage | Go | 50053 | локальная файловая система |
| Users | Go | 50054 | PostgreSQL |
| Quota | Rust | 50055 | Redis |
| [Gateway](services/gateway/README.md) | Go, локальный PUT/GET/HEAD/DELETE | 8080 (localhost) | Metadata, Storage |

Сервис Storage хранит immutable blobs и поддерживает внутренние RPC для обычной и
multipart-загрузки. Metadata хранит buckets, objects и versions. Наличие этих RPC
само по себе не означает полной S3-совместимости: Gateway пока не выполняет
аутентификацию, авторизацию, квоты и S3 SigV4.

## Быстрый старт

Нужны Docker и Docker Compose plugin. Из корня репозитория:

```bash
docker compose --profile services up --build -d
docker compose ps
```

Подробная инструкция: [GETTING_STARTED.md](GETTING_STARTED.md).

Через Makefile доступны основные команды:

```bash
make up-services
make up-gateway
make smoke-gateway  # автоматическая проверка PUT/GET/HEAD/DELETE на поднятом стенде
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
Удаление бакета по-прежнему публикует событие без outbox.

### Storage

Storage записывает blob во временный файл, синхронизирует файл и атомарно
переименовывает его на той же файловой системе. Это обеспечивает атомарную
видимость имени, но текущий код не синхронизирует каталог и не обещает полную
устойчивость к потере питания. Репликация и placement service пока не реализованы.

### Quota

`CheckQuota` одновременно проверяет и резервирует положительную дельту. После
успешной операции ту же дельту нельзя повторно передавать в `UpdateUsage`; при
неуспехе резерв надо компенсировать отрицательной дельтой. Текущая атомарность
ограничена одной записью и одним процессом Quota, поэтому сервис пока рассчитан на
одну активную реплику.

### Gateway

Gateway предоставляет локальные PUT/GET/HEAD/DELETE по `/objects/{bucket}/{key}` и `/healthz`.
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

## Статус roadmap

Phase 0 (контракты, Compose и базовые сервисы) завершена частично в текущем
checkout. Ближайшая цель — довести экспериментальный Gateway до защищённого
end-to-end flow, сохранив сильную read-after-write видимость. Управление версиями существующих бакетов, multipart orchestration,
репликация и полная S3-совместимость остаются дальнейшими этапами.

## Документация

- [Карта всей документации](docs/README.md)
- [Первый запуск](GETTING_STARTED.md)
- [Auth](services/auth/README.md)
- [Users](services/users/README.md)
- [AuthZ](services/authz/README.md)
- [Metadata](services/metadata/README.md)
- [Storage](services/storage/README.md)
- [Quota](services/quota/README.md)
- [GitHub Wiki](https://github.com/alesplll/grask/wiki)

## Разработка и вклад

[AGENTS.md](AGENTS.md) фиксирует структуру слоёв, стиль тестов и правила изменения
документации. Service README содержит полный локальный сценарий, env и gRPC examples.
Go modules запускаются отдельно; repository tests Metadata используют отдельную
PostgreSQL из `e2e/`. Для генерации нужен `protoc`, затем `make install-deps` и
`make generate`; Rust генерирует свои bindings при Cargo build.

Цель следующих этапов — связать сервисы в объектное хранилище с управляемым доступом,
версиями и восстановлением после сбоев. [Планы](docs/README.md#проектируемая-архитектура)
содержат варианты реализации и критерии готовности, а не показатели уже достигнутой
S3-совместимости, производительности или production availability.
