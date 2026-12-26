package object

import (
	"context"
	"errors"

	domainerrors "github.com/alesplll/grask/services/metadata/internal/errors/domain_errors"
	"github.com/alesplll/grask/shared/pkg/go-kit/client/db"
	"github.com/jackc/pgx/v4"
)

// UpsertObject creates an object record if it does not exist yet (same bucket+key),
// or returns the existing object ID. Used inside CreateObjectVersion transaction.
func (r *repo) UpsertObject(ctx context.Context, bucketName, bucketID, key string) (string, error) {
	rawSQL := `
WITH locked_bucket AS (
    SELECT id FROM buckets
    WHERE name = $1 AND ($2 = '' OR id::text = $2)
    FOR KEY SHARE
)
INSERT INTO objects (bucket_id, key)
SELECT id, $3 FROM locked_bucket
ON CONFLICT (bucket_id, key) DO UPDATE SET bucket_id = EXCLUDED.bucket_id
RETURNING id`

	q := db.Query{
		Name:     "object_repository:UpsertObject",
		QueryRaw: rawSQL,
	}

	var objectID string
	err := r.db.DB().QueryRowContext(ctx, q, bucketName, bucketID, key).Scan(&objectID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", domainerrors.ErrBucketNotFound
		}
		return "", err
	}

	return objectID, nil
}
