# Проверки CI

В pull request задание `Select checks` сравнивает результат слияния с базовым
коммитом. Оно учитывает удалённые файлы и оба пути при переименовании.
Новый push в PR отменяет незавершённый прогон этого PR.

| Изменение в PR | Что запускается |
|---|---|
| Только Markdown, `docs/` или `presentation/` | Выбор проверок и итоговый статус без сборок |
| Код одного сервиса | Проверки сервиса и сканирование его образа |
| Только тесты сервиса | Проверки сервиса без сканирования образа |
| Контракт или сгенерированный клиент | Proto CI и проверки потребителей контракта |
| Go-модули и общая Go-библиотека | Все Go-сервисы |
| Compose, Makefile, логика выбора или неизвестный путь | Полный набор |

После push в `main` с изменениями кода запускается полный набор. Для документации
действует то же исключение. Через Run workflow в Grask CI можно запросить полную
проверку вручную. Внешние приложения GitHub, включая GitGuardian, имеют собственные
правила запуска. Для локальной проверки выбора выполните
`python3 -m unittest discover -s scripts/ci` и
`BASE=origin/main GITHUB_EVENT_NAME=pull_request python3 scripts/ci/changes.py`.

| Сервис | Форматирование | Линтинг и типы | Модульные тесты | Интеграционные тесты | Покрытие | Proto | Образ |
|---|---|---|---|---|---|---|---|
| Auth | gofmt | go vet, Staticcheck | Go с race detector, включая общую библиотеку токенов | Redis 7.4, refresh sessions | Go | Общая проверка | Trivy |
| Users | gofmt | go vet, Staticcheck | Go | Ручной smoke миграций | Go | Общая проверка | Trivy |
| Metadata | gofmt | go vet, Staticcheck | Go | PostgreSQL 16 с миграциями, бакеты и объекты | Go | Общая проверка | Trivy |
| Storage | gofmt | go vet, Staticcheck | Go | В smoke Gateway | Go | Общая проверка | Trivy |
| Gateway | gofmt | go vet, Staticcheck | Go с race detector | Compose и boto3, включая S3 и ReBAC | Go | Использует общие контракты | Trivy |
| AuthZ | Ruff | Ruff, mypy | pytest | Маркер `integration`, Neo4j 5.21 и Redis 7.4 | pytest-cov | Общая проверка | Trivy |
| Quota | rustfmt | Clippy | Cargo, включая gRPC | Redis 7.4, помеченные `#[ignore]` тесты | — | Общая проверка контракта, Rust bindings при сборке | Trivy |

Go и pytest выводят покрытие в журнал заданий. Порог покрытия не задан.
Staticcheck проверяет Go-пакеты сервисов за исключением сгенерированных
`pkg/mocks`, для которых сохраняются gofmt, go vet и компиляция в тестах.

## Имена обязательных проверок

Для защиты `main` выберите одну обязательную проверку `Grask checks`
из workflow `Grask CI`. Она проверяет результат всех выбранных заданий,
включая сканирование образов. Ошибка выбора или пропуск запрошенной проверки
блокируют успешный итог. Отдельные задания ниже запускаются по необходимости,
поэтому их не следует требовать для каждого PR.

| Workflow | Имя задания |
|---|---|
| Auth CI | `Auth and Redis session tests` |
| Users CI | `Users unit tests` |
| Metadata CI | `Metadata unit tests` |
| Metadata CI | `Metadata PostgreSQL integration tests` |
| Storage CI | `Storage unit tests` |
| Gateway CI | `Gateway tests and S3 smoke` |
| AuthZ CI | `AuthZ quality and unit tests` |
| AuthZ CI | `AuthZ Neo4j and Redis integration tests` |
| Quota CI | `Quota lint` |
| Quota CI | `Quota unit and gRPC tests` |
| Quota CI | `Quota Redis integration tests` |
| Proto CI | `Proto compatibility and drift` |
| Images CI | `Image scan (auth)` |
| Images CI | `Image scan (users)` |
| Images CI | `Image scan (metadata)` |
| Images CI | `Image scan (storage)` |
| Images CI | `Image scan (gateway)` |
| Images CI | `Image scan (authz)` |
| Images CI | `Image scan (quota)` |

## Локальный запуск

### Go 1.26.12

Запускайте из корня репозитория.

```bash
for service in auth users metadata storage gateway; do
  bash scripts/ci/check-go.sh "services/$service" || break
done
# AUTH_TEST_REDIS_ADDR указывает на выделенный для тестов Redis 7.4.
AUTH_TEST_REDIS_ADDR=127.0.0.1:6379 go test -race -count=1 -cover \
  ./services/auth/... ./shared/pkg/go-kit/tokens/...
go test -count=1 -cover ./services/{users,metadata,storage}/...
go test -race -count=1 -cover ./services/gateway/...
make test-metadata-integration-local
make down-e2e
```

Две интеграционные группы Metadata используют одну выделенную БД и запускаются
последовательно. Тестовый набор сам накатывает SQL-миграции. Для существующей
выделенной БД задайте `E2E_METADATA_DB_DSN` и вызовите
`make test-metadata-integration`.

Для smoke Gateway используйте отдельный проект Compose. Команда `smoke-gateway-local`
строит стенд и печатает имя созданного бакета.

```bash
export COMPOSE_PROJECT_NAME=grask-gateway-ci
make smoke-gateway-local
python3 -m venv .venv
.venv/bin/python -m pip install boto3==1.45.7
.venv/bin/python services/gateway/tests/s3.py <имя-бакета-из-Smoke-bucket>
docker compose --profile services down -v
```

### AuthZ и Quota

Команды Ruff, mypy и pytest приведены в [README AuthZ](../services/authz/README.md#разработка-и-тесты),
команды rustfmt, Clippy и Cargo — в [README Quota](../services/quota/README.md#разработка-и-тесты).
Используйте выделенные Neo4j и Redis, поскольку интеграционные тесты меняют их данные.

Go cache учитывает `go.sum`, `go.work` и версию Go. pip cache использует
`requirements-ci.txt`, `pyproject.toml` и версию Python. Rust cache учитывает
зафиксированный toolchain, манифесты Cargo и `Cargo.lock`. Чтобы обновить
ограничения Python после изменения зависимостей, выполните из корня:

```bash
uv pip compile --python-version 3.12 --extra test --extra lint \
  services/authz/pyproject.toml -o services/authz/requirements-ci.txt
```

### Protobuf

Из корня на Linux x86_64 с Python 3.12 и Go 1.26.12 установите фиксированные
инструменты и укажите базовый commit для сравнения.

```bash
bash scripts/ci/proto-tools.sh
PATH="$PWD/bin:$PATH" scripts/ci/proto.sh origin/main
```

Buf 1.57.2 проверяет `shared/api` правилами `BASIC` с исключением
`PACKAGE_DIRECTORY_MATCH` для принятой структуры путей. Совместимость
проверяется на уровне `FILE` относительно базового commit PR. Скрипт
регенерирует Go и Python stubs в чистом снимке дерева и сверяет их с Git.
Кэш зависимостей ускоряет установку инструментов, а генерация выполняется
при каждом запуске. Изменения в stubs вносятся через генерацию.

### Образы

Установите Trivy 0.77.0 и запустите из корня репозитория, указав имя сервиса.

```bash
bash scripts/ci/scan-image.sh metadata
```

Скрипт собирает финальный образ с корневым build context и запускает Trivy
с обновляемой базой уязвимостей. Любая найденная уязвимость уровня
`CRITICAL` в пакетах образа завершает задание ошибкой. Проверка охватывает
семь образов приложений. Инфраструктурные образы Compose и промежуточные
стадии сборки находятся за пределами этой проверки.
