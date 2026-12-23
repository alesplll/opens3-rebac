package object

import (
	"context"
	"errors"

	domainerrors "github.com/alesplll/opens3-rebac/services/metadata/internal/errors/domain_errors"
	"github.com/alesplll/opens3-rebac/services/metadata/internal/model"
	"github.com/alesplll/opens3-rebac/shared/pkg/go-kit/client/db"
	"github.com/jackc/pgconn"
	"github.com/jackc/pgx/v4"
)

// One statement commits visibility and every GC command together.
func (r *repo) Delete(ctx context.Context, bucketName, key, versionID string) (model.Deletion, error) {
	q := db.Query{Name: "object_repository:Delete", QueryRaw: `
 SELECT coalesce(oid_out::text,''),coalesce(vid_out::text,''),coalesce(blob_out::text,''),marker_out
 FROM delete_object($1,$2,nullif($3,'')::uuid)`}
	var d model.Deletion
	err := r.db.DB().QueryRowContext(ctx, q, bucketName, key, versionID).Scan(&d.ObjectID, &d.VersionID, &d.BlobID, &d.DeleteMarker)
	var pgErr *pgconn.PgError
	if errors.Is(err, pgx.ErrNoRows) {
		if versionID != "" {
			return d, domainerrors.ErrObjectNotFound
		}
		return d, domainerrors.ErrBucketNotFound
	}
	if errors.As(err, &pgErr) && pgErr.Code == "55000" {
		return d, domainerrors.ErrObjectBusy
	}
	return d, err
}
