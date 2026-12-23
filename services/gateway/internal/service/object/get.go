package object

import (
	"context"

	"github.com/alesplll/opens3-rebac/services/gateway/internal/model"
)

func (s *objectService) Get(ctx context.Context, bucket, key, version string) (model.GetResult, error) {
	meta, err := s.Head(ctx, bucket, key, version)
	if err != nil {
		return model.GetResult{}, err
	}
	body, err := s.storage.Retrieve(ctx, meta.BlobID, meta.Size)
	if err != nil {
		return model.GetResult{}, err
	}
	return model.GetResult{
		Body:        body,
		Size:        meta.Size,
		ETag:        meta.ETag,
		VersionID:   meta.VersionID,
		ContentType: meta.ContentType,
	}, nil
}

func (s *objectService) Head(ctx context.Context, bucket, key, version string) (model.ObjectMeta, error) {
	return s.metadata.GetObject(ctx, bucket, key, version)
}
