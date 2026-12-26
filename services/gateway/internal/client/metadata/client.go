package metadata

import (
	"context"
	"errors"
	"time"

	contracts "github.com/alesplll/grask/services/gateway/internal/client"
	"github.com/alesplll/grask/services/gateway/internal/model"

	metadatav1 "github.com/alesplll/grask/shared/pkg/go/metadata/v1"
)

type client struct {
	grpc    metadatav1.MetadataServiceClient
	timeout time.Duration
}

func NewClient(grpcClient metadatav1.MetadataServiceClient, timeout time.Duration) contracts.MetadataClient {
	return &client{grpc: grpcClient, timeout: timeout}
}

func (c *client) HeadBucket(ctx context.Context, bucket string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	response, err := c.grpc.HeadBucket(ctx, &metadatav1.HeadBucketRequest{BucketName: bucket})
	if err != nil {
		return "", mapError(err)
	}
	if !response.GetExists() {
		return "", nil
	}
	if response.GetBucketId() == "" {
		return "", errors.New("metadata returned a bucket without a generation")
	}
	return response.GetBucketId(), nil
}

func (c *client) CreateVersion(ctx context.Context, bucket, bucketID, key, blobID string, size int64, etag, contentType string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	scope := model.Scope(ctx)
	response, err := c.grpc.CreateOwnedObjectVersion(ctx, &metadatav1.CreateObjectVersionRequest{
		OwnerId: scope.OwnerID, ExpectedObjectId: scope.ObjectID,
		BucketId:    bucketID,
		BucketName:  bucket,
		Key:         key,
		BlobId:      blobID,
		SizeBytes:   size,
		Etag:        etag,
		ContentType: contentType,
	})
	if err != nil {
		return "", mapError(err)
	}
	return response.GetVersionId(), nil
}

func (c *client) GetObject(ctx context.Context, bucket, key, version string) (model.ObjectMeta, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	response, err := c.grpc.GetObjectMeta(ctx, &metadatav1.GetObjectMetaRequest{BucketName: bucket, Key: key, VersionId: version})
	if err != nil {
		return model.ObjectMeta{}, mapError(err)
	}
	return model.ObjectMeta{
		ObjectID:     response.GetObjectId(),
		LastModified: time.UnixMilli(response.GetLastModified()).UTC(),
		BlobID:       response.GetBlobId(),
		VersionID:    response.GetVersionId(),
		Size:         response.GetSizeBytes(),
		ETag:         response.GetEtag(),
		ContentType:  response.GetContentType(),
	}, nil
}

func (c *client) DeleteObject(ctx context.Context, bucket, key, version string) (model.DeleteResult, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	scope := model.Scope(ctx)
	response, err := c.grpc.DeleteOwnedObject(ctx, &metadatav1.DeleteObjectMetaRequest{BucketId: scope.BucketID, OwnerId: scope.OwnerID, ExpectedObjectId: scope.ObjectID, BucketName: bucket, Key: key, VersionId: version})
	if err != nil {
		return model.DeleteResult{}, mapError(err)
	}
	if !response.GetSuccess() {
		return model.DeleteResult{}, errors.New("metadata did not confirm deletion")
	}
	return model.DeleteResult{VersionID: response.GetVersionId(), DeleteMarker: response.GetDeleteMarker()}, nil
}
