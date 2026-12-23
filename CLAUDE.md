# CLAUDE.md — Grask

> Context for AI assistants. Contains only what can't be derived from reading the code.

## Что есть в текущем checkout

## What this project is

**Grask** — distributed S3-compatible object storage with **ReBAC** (Relationship-Based Access Control) authorization. Team learning project (4 people).

Repo: https://github.com/alesplll/grask

- protobuf source of truth: `shared/api/<service>/v1/*.proto`;
- generated Go: `shared/pkg/go`;
- generated Python: `shared/pkg/py`;
- общие библиотеки: `shared/pkg/go-kit`, `shared/pkg/py_kit`,
  `shared/pkg/rust-kit`;
- Go-сервисы: `services/{auth,users,metadata,storage}`;
- Python AuthZ: `services/authz`;
- Rust Quota: `services/quota`.

## Services

| Service | Lang | Port | Owner | Status |
|---|---|---|---|---|
| **Gateway** | Go | `:8080` HTTP | Max | 🟡 Local PUT/GET MVP; Auth/AuthZ/Quota pending |
| **Auth** | Go | `:50050` gRPC | — | ✅ Complete |
| **AuthZ (ReBAC)** | Python | `:50051` gRPC | Alexa | ✅ Complete |
| **Metadata** | Go | `:50052` gRPC | Anya | ✅ Complete |
| **Storage** | Go | `:50053` gRPC | Ilya | ✅ Complete |
| **Users** | Go | `:50054` gRPC | — | ✅ Complete |
| **Quota** | Rust | `:50055` gRPC | — | ✅ Complete |

Proto source: `shared/api/`. Generated stubs: `shared/pkg/go/`, `shared/pkg/py/`.

`Login` возвращает refresh token. Access token выдаёт отдельный
`GetAccessToken`. `GetRefreshToken` выпускает новый token, но пока не отзывает
старый. JWT содержит строковый UUID в claim `user_id` и `token_type`; `sub` не
является текущим источником ID. Redis используется для login-attempt counters.

## Architecture

```
Client (HTTP / S3 API)
        │
        ▼
   Gateway :8080       ← single entry point
  /   |    |    \
Auth AuthZ Meta Storage
  │    │    │      │
  │  Neo4j PostgreSQL filesystem
  │  Redis  Kafka
Users :50054 ── PostgreSQL
Quota :50055 ── Redis ── Kafka
```

Gateway → Auth and Gateway → AuthZ are not implemented yet: Gateway currently
serves local PUT/GET and calls only Metadata and Storage.

---

## Key domain concepts

### S3 → ReBAC mapping

| S3 operation | action | resource |
|---|---|---|
| `GetObject` | `read` | `object:{bucket}/{key}` |
| `PutObject` | `write` | `object:{bucket}` ← **bucket**, not object (doesn't exist yet) |
| `DeleteObject` | `delete` | `object:{bucket}/{key}` |
| `ListBucket` | `read` | `bucket:{bucket}` |
| `CreateBucket` | — | no check — any user can create |
| `DeleteBucket` | `delete` | `bucket:{bucket}` |

### Kafka topics

| Topic | Producer | Consumer |
|---|---|---|
| `object-stored` | Storage | Metadata |
| `object-deleted` | Metadata | Storage, AuthZ |
| `bucket-deleted` | Metadata | AuthZ |
| `auth-changes` | AuthZ | AuthZ cache_invalidator |
| `auth-audit` | AuthZ | — (log sink) |

Публичные relations: `MEMBER_OF`, `HAS_PERMISSION`, `PARENT_OF`. Для владельца
используйте `HAS_PERMISSION` с уровнем `ADMIN`; `OWNER_OF` — только legacy-чтение
в store и не принимается публичным enum.

## Service boundaries

| Service | Does NOT |
|---|---|
| **AuthZ** | authenticate users, store metadata, handle bytes, know about HTTP |
| **Metadata** | store bytes, check permissions, know about S3 API |
| **Storage** | check permissions, store metadata, know about object keys |
| **Quota** | enforce auth, store metadata, know about blobs |
| **Auth** | authorize (that's AuthZ), manage user profiles |
| **Users** | issue tokens, know about S3, check permissions |
| **Gateway** | store data, make authorization decisions, know about graph structure |

1. [AGENTS.md](AGENTS.md): стиль Go/Python, minimock, документация и scope изменений.
2. [Карта документации](docs/README.md): README нужного сервиса и связанные планы.
3. Wire fields в `shared/api`, затем handler/service/repository: комментарии proto
   тоже могут быть устаревшими. Наличие комментария о Kafka consumer не доказывает,
   что consumer подключён в runtime.
4. `docker-compose.yml`, сервисный `.env` и config parser: отличайте defaults кода,
   значения development и host overrides.

## Пакеты и границы API

| Phase | Status | What |
|---|---|---|
| **Phase 0** | ✅ Done | Contracts, Docker Compose, shared infrastructure |
| **Phase 1** | 🔄 In Progress | MVP: PutObject + GetObject end-to-end |
| **Phase 2** | ⏳ | CreateBucket, DeleteBucket, DeleteObject, Kafka wiring, versioning |
| **Phase 3** | ⏳ | Multipart upload, object sharing, full S3 compatibility |
| **Phase 4** | ⏳ | Audit, E2E tests |

---

## Working guidelines

### Commits
- One logical change per commit. No `Co-Authored-By` lines.
- Format: `type(scope): short description` — e.g. `feat(metadata): add ListObjects handler`.

### Tests
- Every feature or bug fix must include tests or an explicit offer to add them.
- Go: table-driven with `testify`, mocks via `minimock`.
- Python: `pytest`, fixtures in `conftest.py`.
- Rust: `#[cfg(test)]` for unit, `tests/` for integration.
- Integration tests requiring external infra (Neo4j, Redis) must be skippable without it.

### Documentation hygiene
When a gRPC contract changes or a new service is added, update:
- `shared/api/` proto file
- `README.md` (service section + architecture diagram)
- `CLAUDE.md` (services table, domain concepts if affected)
- The service's own `README.md`

### Follow existing patterns
Before implementing anything foundational (handler, service, repository, config, migrations, tests), **look at how it's done in the project first**.

The canonical reference is **`services/users/`** — it covers handler structure, service layer with interface + mock, PostgreSQL repository, domain models, env config, table-driven tests, and SQL migration layout.

### Branches
- Format: `type/scope-description` — e.g. `feat/authz-cache-invalidation`, `fix/users-uuid-parsing`.

### Issues
- Title: specific and actionable — what's broken or what needs to be done.
- Body: `## What` (2-3 sentences) + `## Acceptance criteria` (checklist).
- For bugs: include reproduction steps in the What section.

### Pull requests
- Title format matches commits: `type(scope): short description`.
- Link to issue via `closes #N` in PR body when applicable.
- Descriptions: concise, no filler.

### GitHub (gh CLI)
- Before any write action (review, comment, close, merge) — show draft and wait for confirmation.
- Before reviewing a PR — always run `gh pr diff` + `gh pr view` to understand context.
- Don't guess the intent of changes — ask if unclear.

### Code style
- No comments explaining WHAT — only WHY when non-obvious.
- No speculative abstractions. Implement only what the task requires.
- Error handling only at system boundaries (user input, external calls).
