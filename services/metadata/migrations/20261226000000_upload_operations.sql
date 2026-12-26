-- +goose Up
-- Journal entries survive deletion of the bucket, object and version.
CREATE TABLE upload_operations (
    operation_id uuid PRIMARY KEY,
    blob_id uuid NOT NULL UNIQUE,
    begin_request bytea NOT NULL,
    commit_request bytea,
    version_result bytea,
    aborted boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CHECK ((commit_request IS NULL) = (version_result IS NULL)),
    CHECK (NOT aborted OR version_result IS NULL)
);

CREATE INDEX upload_operations_pending ON upload_operations(created_at)
    WHERE NOT aborted AND version_result IS NULL;

-- +goose Down
DROP TABLE upload_operations;
