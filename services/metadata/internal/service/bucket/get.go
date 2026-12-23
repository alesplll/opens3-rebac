package bucket

import (
	"context"

	"github.com/alesplll/grask/services/metadata/internal/model"
)

func (s *bucketService) GetBucket(ctx context.Context, name string) (*model.Bucket, error) {
	return s.repo.Get(ctx, name)
}
