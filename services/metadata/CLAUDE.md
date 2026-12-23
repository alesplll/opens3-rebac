# CLAUDE.md — Metadata Service

## What this is

gRPC metadata service. Stores object/bucket metadata in PostgreSQL. Publishes cleanup commands via the PostgreSQL outbox on permanent deletion.

Port: `:50052`

## Architecture

```
cmd/server/main.go → (standard app/service_provider pattern)

internal/handler/metadata/
  handler.go — implements MetadataServiceServer
internal/outbox/relay.go — retries object cleanup until Kafka acknowledges delivery
```


## Responsibilities

- CRUD for bucket metadata (name, owner, created_at)
- CRUD for object metadata (key, bucket, size, content_type, blob_id, version)
- Kafka producer: `object-deleted` (outbox), `bucket-deleted` (best effort)
- Kafka consumer: none (receives calls from Gateway)

## Service boundaries

| Does | Does NOT |
|------|----------|
| Store object/bucket metadata (PostgreSQL) | Store bytes (that's Storage) |
| Emit Kafka events on mutations | Check permissions (that's AuthZ) |
| Map object keys to blob_ids | Know about S3 API directly |

## Commands

```bash
go build ./services/metadata/...
go test ./services/metadata/...
```
