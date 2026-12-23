package object

import (
	"context"

	"github.com/alesplll/grask/services/metadata/internal/model"
	"github.com/alesplll/grask/shared/pkg/go-kit/sys/validate"
	"github.com/google/uuid"
)

func (s *objectService) DeleteObjectMeta(ctx context.Context, bucketName, key, versionID string) (model.Deletion, error) {
	if bucketName == "" || key == "" || (versionID != "" && uuid.Validate(versionID) != nil) {
		return model.Deletion{}, validate.NewValidationErrors("bucket_name, key and a valid optional version_id are required")
	}
	return s.repo.Delete(ctx, bucketName, key, versionID)
}
