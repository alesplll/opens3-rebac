-- +goose Up
-- The entry must outlive the bucket. A reused name is not the same resource.
CREATE TABLE bucket_delete_outbox (
    event_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    bucket_id uuid NOT NULL UNIQUE,
    bucket_name text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX bucket_delete_delivery ON bucket_delete_outbox(created_at, event_id);

-- +goose Down
DROP TABLE bucket_delete_outbox;
