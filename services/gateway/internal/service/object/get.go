package object

import (
	"context"

	"github.com/alesplll/grask/services/gateway/internal/model"
)

func (s *objectService) Get(ctx context.Context, bucket, key, version string) (model.GetResult, error) {
	meta, selected := model.SelectedObject(ctx, bucket, key, version)
	if !selected {
		var err error
		meta, err = s.Head(ctx, bucket, key, version)
		if err != nil {
			return model.GetResult{}, err
		}
	}
	size := meta.Size
	if _, length := model.ReadRangeFrom(ctx); length > 0 {
		size = length
	}
	body, err := s.storage.Retrieve(ctx, meta.BlobID, size)
	if err != nil {
		return model.GetResult{}, err
	}
	return model.GetResult{
		Body:         body,
		Size:         size,
		LastModified: meta.LastModified,
		ETag:         meta.ETag,
		VersionID:    meta.VersionID,
		ContentType:  meta.ContentType,
	}, nil
}

func (s *objectService) Head(ctx context.Context, bucket, key, version string) (model.ObjectMeta, error) {
	return s.metadata.GetObject(ctx, bucket, key, version)
}
