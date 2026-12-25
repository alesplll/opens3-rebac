package bucket

import (
	"context"
	"errors"

	sq "github.com/Masterminds/squirrel"
	domainerrors "github.com/alesplll/grask/services/metadata/internal/errors/domain_errors"
	"github.com/alesplll/grask/shared/pkg/go-kit/client/db"
	"github.com/jackc/pgx/v4"
)

// Delete requires a ReadCommitted transaction. The bucket lock excludes object
// creation and remains held across the separate emptiness check and deletion.
func (r *repo) Delete(ctx context.Context, name, ownerID, bucketID string) error {
	lock := db.Query{
		Name:     "bucket_repository:LockForDelete",
		QueryRaw: `SELECT id, owner_id FROM buckets WHERE name = $1 FOR UPDATE`,
	}

	var currentID, currentOwner string
	if err := r.db.DB().QueryRowContext(ctx, lock, name).Scan(&currentID, &currentOwner); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domainerrors.ErrBucketNotFound
		}
		return err
	}
	if bucketID != "" && bucketID != currentID {
		return domainerrors.ErrBucketNotFound
	}
	if ownerID != "" && ownerID != currentOwner {
		return domainerrors.ErrBucketPermissionDenied
	}

	count, err := r.CountObjects(ctx, currentID)
	if err != nil {
		return err
	}
	if count != 0 {
		return domainerrors.ErrBucketNotEmpty
	}

	q := db.Query{
		Name: "bucket_repository:DeleteAndEnqueue",
		QueryRaw: `
WITH deleted AS (
    DELETE FROM buckets WHERE id = $1 RETURNING id, name
)
INSERT INTO bucket_delete_outbox (bucket_id, bucket_name)
SELECT id, name FROM deleted`,
	}
	_, err = r.db.DB().ExecContext(ctx, q, currentID)
	return err
}

func (r *repo) CountObjects(ctx context.Context, bucketID string) (int64, error) {
	builder := sq.Select("COUNT(*)").
		PlaceholderFormat(sq.Dollar).
		From(objectsTable).
		Where(sq.Eq{bucketIDColumn: bucketID})

	query, args, err := builder.ToSql()
	if err != nil {
		return 0, err
	}

	q := db.Query{
		Name:     "bucket_repository:CountObjects",
		QueryRaw: query,
	}

	var count int64
	err = r.db.DB().QueryRowContext(ctx, q, args...).Scan(&count)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, nil
		}
		return 0, err
	}

	return count, nil
}
