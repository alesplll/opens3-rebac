package object

import (
	"context"

	"github.com/alesplll/grask/services/metadata/internal/model"
)

func (s *objectService) GetObjectMeta(ctx context.Context, bucketName, key, versionID string) (*model.ObjectMeta, error) {
	return s.repo.GetMeta(ctx, bucketName, key, versionID)
}
