package storage

import (
	"context"
	"io"

	domainerrors "github.com/alesplll/grask/services/storage/internal/errors/domain_errors"
	"github.com/alesplll/grask/services/storage/internal/model"
	"github.com/alesplll/grask/services/storage/internal/observability"
	"github.com/alesplll/grask/shared/pkg/go-kit/logger"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

const defaultContentType = "application/octet-stream"

func (s *storageService) StoreObject(ctx context.Context, reader io.Reader, size *int64, contentType string) (*model.BlobMeta, error) {
	if size != nil && *size < 0 {
		return nil, domainerrors.ErrInvalidBlobSize
	}

	if contentType == "" {
		contentType = defaultContentType
	}

	blobID := uuid.New().String()
	meta, err := s.repo.StoreBlob(ctx, blobID, reader)
	if err != nil {
		logger.Error(
			ctx,
			"failed to store blob",
			zap.Error(err),
			zap.String("blob_id", blobID),
			zap.String("content_type", contentType),
		)
		return nil, err
	}

	if size != nil && meta.SizeBytes != *size {
		if deleteErr := s.repo.DeleteBlob(ctx, meta.BlobID); deleteErr != nil {
			logger.Error(ctx, "failed to cleanup blob after size mismatch", zap.Error(deleteErr), zap.String("blob_id", meta.BlobID))
		}

		logger.Error(
			ctx,
			"stored blob size mismatch",
			zap.String("blob_id", meta.BlobID),
			zap.Int64("expected_size", *size),
			zap.Int64("actual_size", meta.SizeBytes),
		)
		return nil, domainerrors.ErrInvalidBlobSize
	}

	return recordStoredBlob(ctx, meta, contentType), nil
}

func (s *storageService) StoreOwnedObject(ctx context.Context, blobID string, reader io.Reader, size *int64, contentType string) (*model.BlobMeta, error) {
	meta, err := s.repo.StoreOwnedBlob(ctx, blobID, reader, size)
	if err != nil {
		return nil, err
	}
	if contentType == "" {
		contentType = defaultContentType
	}
	return recordStoredBlob(ctx, meta, contentType), nil
}

func recordStoredBlob(ctx context.Context, meta *model.BlobMeta, contentType string) *model.BlobMeta {
	meta.ContentType = contentType
	observability.AddWriteBytes(ctx, meta.SizeBytes)
	logger.Info(
		ctx,
		"stored blob",
		zap.String("blob_id", meta.BlobID),
		zap.Int64("size_bytes", meta.SizeBytes),
		zap.String("content_type", meta.ContentType),
	)
	return meta
}
