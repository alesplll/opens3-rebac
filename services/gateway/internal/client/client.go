package client

import (
	"context"
	"io"

	"github.com/alesplll/grask/services/gateway/internal/model"
)

type MetadataClient interface {
	HeadBucket(ctx context.Context, bucket string) (string, error)
	CreateVersion(ctx context.Context, bucket, bucketID, key, blobID string, size int64, etag, contentType string) (string, error)
	DeleteObject(ctx context.Context, bucket, key, version string) (model.DeleteResult, error)
	GetObject(ctx context.Context, bucket, key, version string) (model.ObjectMeta, error)
}

type StorageClient interface {
	Store(ctx context.Context, body io.Reader, size *int64, contentType string) (model.StoredObject, error)
	Retrieve(ctx context.Context, blobID string, expectedSize int64) (io.ReadCloser, error)
}
