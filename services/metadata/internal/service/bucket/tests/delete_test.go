package tests

import (
	"context"
	"errors"
	"testing"

	domainerrors "github.com/alesplll/grask/services/metadata/internal/errors/domain_errors"
	bucketService "github.com/alesplll/grask/services/metadata/internal/service/bucket"
	"github.com/alesplll/grask/services/metadata/pkg/mocks"
	"github.com/alesplll/grask/shared/pkg/go-kit/client/db"
	"github.com/gojuno/minimock/v3"
	"github.com/stretchr/testify/require"
)

func TestDeleteBucket(t *testing.T) {
	for _, tt := range []struct {
		name     string
		ownerID  string
		bucketID string
		repoErr  error
		invalid  bool
	}{
		{name: "owned bucket", ownerID: "owner-id", bucketID: "bucket-id"},
		{name: "trusted legacy call"},
		{name: "owner only", ownerID: "owner-id", invalid: true},
		{name: "generation only", bucketID: "bucket-id", invalid: true},
		{name: "stale generation", ownerID: "owner-id", bucketID: "stale-id", repoErr: domainerrors.ErrBucketNotFound},
		{name: "wrong owner", ownerID: "other-owner", bucketID: "bucket-id", repoErr: domainerrors.ErrBucketPermissionDenied},
		{name: "nonempty bucket", ownerID: "owner-id", bucketID: "bucket-id", repoErr: domainerrors.ErrBucketNotEmpty},
		{name: "outbox insert error", ownerID: "owner-id", bucketID: "bucket-id", repoErr: errors.New("db error")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			mc := minimock.NewController(t)
			repo := mocks.NewBucketRepositoryMock(mc)
			tx := mocks.NewTxManagerMock(mc)
			svc := bucketService.NewService(repo, tx)

			if tt.invalid {
				requireValidationError(t, svc.DeleteBucket(ctx, "photos", tt.ownerID, tt.bucketID))
				return
			}

			tx.ReadCommittedMock.Set(func(ctx context.Context, f db.Handler) error {
				return f(ctx)
			})
			repo.DeleteMock.Expect(ctx, "photos", tt.ownerID, tt.bucketID).Return(tt.repoErr)

			require.ErrorIs(t, svc.DeleteBucket(ctx, "photos", tt.ownerID, tt.bucketID), tt.repoErr)
		})
	}
}
