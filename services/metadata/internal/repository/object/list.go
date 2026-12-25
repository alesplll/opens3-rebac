package object

import (
	"context"

	sq "github.com/Masterminds/squirrel"
	domainerrors "github.com/alesplll/grask/services/metadata/internal/errors/domain_errors"
	"github.com/alesplll/grask/services/metadata/internal/model"
	"github.com/alesplll/grask/services/metadata/internal/repository/object/converter"
	repoModel "github.com/alesplll/grask/services/metadata/internal/repository/object/model"
	"github.com/alesplll/grask/shared/pkg/go-kit/client/db"
	"github.com/google/uuid"
)

const defaultMaxKeys = 1000

func (r *repo) List(ctx context.Context, bucket model.ObjectListBucket, prefix, continuationToken string, maxKeys int32) ([]*model.ObjectListItem, string, bool, error) {
	if maxKeys <= 0 || maxKeys > defaultMaxKeys {
		maxKeys = defaultMaxKeys
	}

	page := sq.Select(
		"o.id AS object_id",
		"v.id AS version_id",
		"o.key",
		"v.etag",
		"v.size_bytes",
		"v.content_type",
		"v.created_at AS last_modified",
	).
		From("objects o").
		Join("versions v ON v.id = o.current_version_id").
		Where("o.bucket_id = b.id").
		Where(sq.Eq{
			"o.status": model.ObjectStatusActive,
			"v.kind":   model.VersionKindBlob,
			"v.state":  model.VersionStateCommitted,
		}).
		OrderBy("o.key ASC").
		Limit(uint64(maxKeys) + 1)

	if prefix != "" {
		page = page.Where("starts_with(o.key, ?)", prefix)
	}
	if continuationToken != "" {
		page = page.Where(sq.Gt{"o.key": continuationToken})
	}

	pageSQL, pageArgs, err := page.ToSql()
	if err != nil {
		return nil, "", false, err
	}

	// An existing bucket with an empty page still yields one row. Matching the
	// bucket and reading the page in one statement binds both to the same snapshot.
	builder := sq.Select(
		"COALESCE(p.object_id::text, '') AS object_id",
		"COALESCE(p.version_id::text, '') AS version_id",
		"COALESCE(p.key, '') AS key",
		"COALESCE(p.etag, '') AS etag",
		"COALESCE(p.size_bytes, 0) AS size_bytes",
		"COALESCE(p.content_type, '') AS content_type",
		"COALESCE(p.last_modified, 'epoch'::timestamptz) AS last_modified",
	).
		PlaceholderFormat(sq.Dollar).
		From("buckets b").
		JoinClause("LEFT JOIN LATERAL ("+pageSQL+") p ON true", pageArgs...).
		Where(sq.Eq{"b.name": bucket.Name}).
		OrderBy("p.key ASC")

	checkIdentity := bucket.OwnerID != "" || bucket.ID != ""
	if checkIdentity {
		ownerID, ownerErr := uuid.Parse(bucket.OwnerID)
		bucketID, bucketErr := uuid.Parse(bucket.ID)
		if ownerErr != nil || bucketErr != nil {
			return nil, "", false, domainerrors.ErrBucketNotFound
		}
		builder = builder.Where(sq.Eq{"b.id": bucketID.String(), "b.owner_id": ownerID.String()})
	}

	query, args, err := builder.ToSql()
	if err != nil {
		return nil, "", false, err
	}

	q := db.Query{
		Name:     "object_repository:List",
		QueryRaw: query,
	}

	var rows []repoModel.ObjectListItem
	if err := r.db.DB().ScanAllContext(ctx, &rows, q, args...); err != nil {
		return nil, "", false, err
	}
	if len(rows) == 0 && checkIdentity {
		return nil, "", false, domainerrors.ErrBucketNotFound
	}
	if len(rows) == 1 && rows[0].ObjectID == "" {
		rows = nil
	}

	var nextToken string
	isTruncated := len(rows) > int(maxKeys)
	if isTruncated {
		rows = rows[:maxKeys]
		nextToken = rows[len(rows)-1].Key
	}

	items := make([]*model.ObjectListItem, 0, len(rows))
	for i := range rows {
		items = append(items, converter.ListItemToDomain(&rows[i]))
	}
	return items, nextToken, isTruncated, nil
}
