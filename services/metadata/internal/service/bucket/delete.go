package bucket

import (
	"context"

	"github.com/alesplll/grask/shared/pkg/go-kit/sys/validate"
)

func (s *bucketService) DeleteBucket(ctx context.Context, name, ownerID, bucketID string) error {
	if (ownerID == "") != (bucketID == "") {
		return validate.NewValidationErrors("owner_id and bucket_id must be supplied together")
	}

	return s.txManager.ReadCommitted(ctx, func(ctx context.Context) error {
		return s.repo.Delete(ctx, name, ownerID, bucketID)
	})
}
