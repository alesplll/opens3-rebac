package object

import (
	"context"

	"github.com/alesplll/grask/services/metadata/internal/model"
)

func (s *objectService) ListObjects(ctx context.Context, bucket model.ObjectListBucket, prefix, continuationToken string, maxKeys int32) ([]*model.ObjectListItem, string, bool, error) {
	return s.repo.List(ctx, bucket, prefix, continuationToken, maxKeys)
}
