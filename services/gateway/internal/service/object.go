package service

import (
	"context"
	"io"

	"github.com/alesplll/opens3-rebac/services/gateway/internal/model"
)

type ObjectService interface {
	Put(ctx context.Context, bucket, key string, body io.Reader, size *int64, contentType string) (model.PutResult, error)
	Head(ctx context.Context, bucket, key, version string) (model.ObjectMeta, error)
	Delete(ctx context.Context, bucket, key, version string) (model.DeleteResult, error)
	Get(ctx context.Context, bucket, key, version string) (model.GetResult, error)
}
