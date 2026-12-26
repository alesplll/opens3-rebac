package object

import (
	"context"
	"errors"

	domainerrors "github.com/alesplll/grask/services/metadata/internal/errors/domain_errors"
	"github.com/alesplll/grask/services/metadata/internal/model"
	"github.com/alesplll/grask/shared/pkg/go-kit/client/db"
	"github.com/jackc/pgx/v4"
)

type AccessRepository struct{ DB db.DB }

func (r AccessRepository) Resolve(ctx context.Context, bucket, key, version, id string) (model.Access, error) {
	const fields = `SELECT b.id::text, b.owner_id::text, coalesce(o.id::text,''), CASE WHEN v.kind='blob' THEN v.id::text ELSE '' END,
 CASE WHEN v.kind='delete_marker' THEN v.id::text ELSE '' END,
 CASE WHEN v.kind='delete_marker' THEN floor(extract(epoch from v.created_at)*1000)::bigint ELSE 0 END
 FROM buckets b `
	const visible = ` AND v.object_id=o.id AND o.status='active' AND v.state='committed' `
	q := db.Query{Name: "object_repository:ResolveAccess", QueryRaw: fields + `
 LEFT JOIN objects o ON o.bucket_id=b.id AND o.key=$2
 LEFT JOIN versions v ON v.id=coalesce(nullif($3,'')::uuid,o.current_version_id)` + visible + `WHERE b.name=$1`}
	args := []any{bucket, key, version}
	missing := domainerrors.ErrBucketNotFound
	if id != "" {
		q.QueryRaw = fields + `JOIN objects o ON o.bucket_id=b.id
 LEFT JOIN versions v ON v.id=o.current_version_id` + visible + `WHERE o.id=$1`
		args = []any{id}
		missing = domainerrors.ErrObjectNotFound
	}
	var a model.Access
	err := r.DB.QueryRowContext(ctx, q, args...).Scan(&a.BucketID, &a.OwnerID, &a.ObjectID, &a.VersionID, &a.DeleteMarkerID, &a.MarkerModifiedMS)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, missing
	}
	return a, err
}

// Lock the bucket before the key, in the same order as delete_object.
// For a missing key there is no row to lock. Block concurrent inserts via
// their bucket KEY SHARE lock, then check absence using a fresh snapshot.
func (r AccessRepository) Lock(ctx context.Context, bucket, key string, a model.Access) error {
	lock := " FOR KEY SHARE"
	if a.ObjectID == "" {
		lock = " FOR UPDATE"
	}
	q := db.Query{Name: "object_repository:LockBucket", QueryRaw: `SELECT id::text FROM buckets WHERE name=$1 AND id=$2 AND owner_id=$3` + lock}
	var id string
	err := r.DB.QueryRowContext(ctx, q, bucket, a.BucketID, a.OwnerID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return domainerrors.ErrBucketNotFound
	}
	if err != nil {
		return err
	}
	q = db.Query{Name: "object_repository:LockKey", QueryRaw: `SELECT coalesce((SELECT id::text FROM objects WHERE bucket_id=$1 AND key=$2 FOR UPDATE),'')`}
	if err = r.DB.QueryRowContext(ctx, q, id, key).Scan(&id); err != nil {
		return err
	}
	if id != a.ObjectID {
		return domainerrors.ErrGenerationChanged
	}
	return nil
}
