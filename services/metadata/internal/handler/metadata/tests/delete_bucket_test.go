package tests

import (
	"context"
	"errors"
	"testing"

	"github.com/alesplll/grask/services/metadata/pkg/mocks"
	metadatav1 "github.com/alesplll/grask/shared/pkg/go/metadata/v1"
	"github.com/gojuno/minimock/v3"
	"github.com/stretchr/testify/require"
)

func TestDeleteBucket(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		ctx := context.Background()
		mc := minimock.NewController(t)

		bucketServiceMock := mocks.NewBucketServiceMock(mc)
		bucketServiceMock.DeleteBucketMock.Expect(ctx, "photos", "", "").Return(nil)

		handler := newHandler(bucketServiceMock, nil)

		res, err := handler.DeleteBucket(ctx, &metadatav1.DeleteBucketRequest{
			BucketName: "photos",
		})

		require.NoError(t, err)
		require.Equal(t, &metadatav1.DeleteBucketResponse{Success: true}, res)
	})

	t.Run("service error", func(t *testing.T) {
		ctx := context.Background()
		serviceErr := errors.New("service error")
		mc := minimock.NewController(t)

		bucketServiceMock := mocks.NewBucketServiceMock(mc)
		bucketServiceMock.DeleteBucketMock.Expect(ctx, "photos", "", "").Return(serviceErr)

		handler := newHandler(bucketServiceMock, nil)

		res, err := handler.DeleteBucket(ctx, &metadatav1.DeleteBucketRequest{
			BucketName: "photos",
		})

		require.Nil(t, res)
		require.ErrorIs(t, err, serviceErr)
	})
}

func TestDeleteOwnedBucket(t *testing.T) {
	t.Run("requires ownership and generation", func(t *testing.T) {
		handler := newHandler(nil, nil)
		for _, req := range []*metadatav1.DeleteBucketRequest{
			{BucketName: "photos"},
			{BucketName: "photos", OwnerId: "owner-1"},
			{BucketName: "photos", BucketId: "bucket-1"},
		} {
			res, err := handler.DeleteOwnedBucket(context.Background(), req)
			require.Nil(t, res)
			require.Error(t, err)
		}
	})

	t.Run("forwards guards", func(t *testing.T) {
		ctx := context.Background()
		mock := mocks.NewBucketServiceMock(minimock.NewController(t))
		mock.DeleteBucketMock.Expect(ctx, "photos", "owner-1", "bucket-1").Return(nil)

		handler := newHandler(mock, nil)
		res, err := handler.DeleteOwnedBucket(ctx, &metadatav1.DeleteBucketRequest{
			BucketName: "photos", OwnerId: "owner-1", BucketId: "bucket-1",
		})
		require.NoError(t, err)
		require.True(t, res.GetSuccess())
	})
}
