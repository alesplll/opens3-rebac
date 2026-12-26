package repository

import (
	"context"
	"io"

	"github.com/alesplll/grask/services/storage/internal/model"
)

type StorageRepository interface {
	StoreBlob(ctx context.Context, blobID string, reader io.Reader) (*model.BlobMeta, error)
	StoreOwnedBlob(ctx context.Context, blobID string, reader io.Reader, size *int64) (*model.BlobMeta, error)
	RetrieveBlob(ctx context.Context, blobID string) (io.ReadCloser, int64, error)
	RetrieveBlobRange(ctx context.Context, blobID string, offset, length int64) (io.ReadCloser, int64, error)
	DeleteBlob(ctx context.Context, blobID string) error
	HealthCheck(ctx context.Context) error

	CreateMultipartSession(ctx context.Context, uploadID string, expectedParts int32, contentType string) error
	StorePart(ctx context.Context, uploadID string, partNumber int32, reader io.Reader) (checksumMD5 string, err error)
	AssembleParts(ctx context.Context, uploadID string, parts []model.PartInfo, destBlobID string) (*model.BlobMeta, error)
	CleanupMultipart(ctx context.Context, uploadID string) error
}
