-- +goose Up
ALTER TABLE buckets ADD COLUMN versioning_enabled boolean NOT NULL DEFAULT false;

-- Blob UUIDs are single-use, even after GC. Refuse ambiguous pre-existing owners.
CREATE TABLE registered_blobs (blob_id uuid PRIMARY KEY);
INSERT INTO registered_blobs SELECT blob_id FROM versions WHERE blob_id IS NOT NULL;

CREATE TABLE object_delete_outbox (
    event_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    object_id uuid NOT NULL,
    version_id uuid,
    blob_id uuid,
    retire_object boolean NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CHECK (retire_object OR (version_id IS NOT NULL AND blob_id IS NOT NULL))
);
CREATE INDEX object_delete_delivery ON object_delete_outbox(created_at, event_id);

-- +goose StatementBegin
CREATE FUNCTION delete_object(p_bucket text, p_key text, p_version uuid)
RETURNS TABLE (oid_out uuid, vid_out uuid, blob_out uuid, marker_out boolean)
LANGUAGE plpgsql AS $$
DECLARE
    bucket_uuid uuid;
    enabled boolean;
    obj objects%ROWTYPE;
    target versions%ROWTYPE;
    remaining uuid;
BEGIN
    SELECT id, versioning_enabled INTO bucket_uuid, enabled
    FROM buckets WHERE name = p_bucket FOR KEY SHARE;
    IF NOT FOUND THEN RETURN; END IF;

    -- Serialize with PUT on the same (bucket, key). A marker may be the first version.
    IF enabled AND p_version IS NULL THEN
        INSERT INTO objects(bucket_id, key) VALUES (bucket_uuid, p_key)
        ON CONFLICT (bucket_id, key) DO UPDATE SET key = EXCLUDED.key RETURNING * INTO obj;
    ELSE
        SELECT * INTO obj FROM objects WHERE bucket_id = bucket_uuid AND key = p_key FOR UPDATE;
    END IF;
    IF obj.pending_version_id IS NOT NULL OR obj.status <> 'active' THEN
        RAISE EXCEPTION 'object has a pending write' USING ERRCODE = '55000';
    END IF;

    IF enabled AND p_version IS NULL THEN
        INSERT INTO versions(object_id, version_number, kind, state, committed_at)
        SELECT obj.id, coalesce(max(version_number), 0)+1, 'delete_marker', 'committed', now()
        FROM versions WHERE object_id = obj.id RETURNING * INTO target;
        UPDATE objects SET current_version_id = target.id WHERE id = obj.id;
        RETURN QUERY SELECT obj.id, target.id, NULL::uuid, true;
        RETURN;
    END IF;

    IF p_version IS NOT NULL THEN
        SELECT * INTO target FROM versions
        WHERE id = p_version AND object_id = obj.id AND state = 'committed';
        IF NOT FOUND THEN RETURN; END IF;
        DELETE FROM versions WHERE id = target.id;
        SELECT id INTO remaining FROM versions
        WHERE object_id = obj.id AND state = 'committed' ORDER BY version_number DESC LIMIT 1;
        IF remaining IS NULL THEN
            DELETE FROM objects WHERE id = obj.id;
        ELSIF obj.current_version_id = target.id THEN
            UPDATE objects SET current_version_id = remaining WHERE id = obj.id;
        END IF;
        IF target.blob_id IS NOT NULL OR remaining IS NULL THEN
            INSERT INTO object_delete_outbox(object_id, version_id, blob_id, retire_object)
            VALUES (obj.id, target.id, target.blob_id, remaining IS NULL);
        END IF;
        RETURN QUERY SELECT obj.id, target.id, target.blob_id, target.kind = 'delete_marker';
        RETURN;
    END IF;

    -- Legacy unversioned objects may contain several committed PUTs.
    IF obj.id IS NOT NULL THEN
        SELECT * INTO target FROM versions WHERE id = obj.current_version_id;
        INSERT INTO object_delete_outbox(object_id, version_id, blob_id, retire_object)
        SELECT obj.id, v.id, v.blob_id, true FROM versions v
        WHERE v.object_id = obj.id AND v.blob_id IS NOT NULL;
        IF NOT FOUND THEN
            INSERT INTO object_delete_outbox(object_id, version_id, retire_object)
            VALUES (obj.id, obj.current_version_id, true);
        END IF;
        DELETE FROM objects WHERE id = obj.id;
    END IF;
    RETURN QUERY SELECT obj.id, target.id, target.blob_id, false;
END;
$$;
-- +goose StatementEnd

-- +goose Down
DROP FUNCTION delete_object(text,text,uuid);
DROP TABLE object_delete_outbox;
DROP TABLE registered_blobs;
ALTER TABLE buckets DROP COLUMN versioning_enabled;
