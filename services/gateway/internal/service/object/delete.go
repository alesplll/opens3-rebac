package object

import (
	"context"

	"github.com/alesplll/grask/services/gateway/internal/model"
)

func (s *objectService) Delete(ctx context.Context, bucket, key, version string) (model.DeleteResult, error) {
	return s.metadata.DeleteObject(ctx, bucket, key, version)
}
