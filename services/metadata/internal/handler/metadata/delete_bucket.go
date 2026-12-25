package metadata

import (
	"context"

	"github.com/alesplll/grask/shared/pkg/go-kit/sys/validate"
	metadatav1 "github.com/alesplll/grask/shared/pkg/go/metadata/v1"
)

func (h *handler) DeleteBucket(ctx context.Context, req *metadatav1.DeleteBucketRequest) (*metadatav1.DeleteBucketResponse, error) {
	if err := h.bucketService.DeleteBucket(ctx, req.GetBucketName(), req.GetOwnerId(), req.GetBucketId()); err != nil {
		return nil, err
	}

	return &metadatav1.DeleteBucketResponse{Success: true}, nil
}

func (h *handler) DeleteOwnedBucket(ctx context.Context, req *metadatav1.DeleteBucketRequest) (*metadatav1.DeleteBucketResponse, error) {
	if req.GetOwnerId() == "" || req.GetBucketId() == "" {
		return nil, validate.NewValidationErrors("owner_id and bucket_id are required")
	}
	return h.DeleteBucket(ctx, req)
}
