//go:build integration

package tests

import (
	domainerrors "github.com/alesplll/grask/services/metadata/internal/errors/domain_errors"
	objectservice "github.com/alesplll/grask/services/metadata/internal/service/object"
	"github.com/alesplll/grask/shared/pkg/go-kit/client/db/transaction"
)

func (s *ObjectRepositorySuite) TestDelayedPutDiscardsOnlyUnpublishedBytes() {
	ctx := s.Context()
	s.mustRecreateBucket(s.bucketID(), s.bucketName(), s.ownerID())
	svc := objectservice.NewService(s.repo, transaction.NewTransactionManager(s.client.DB()), nil, nil)
	current, orphan := s.blobID("current"), s.blobID("discard")
	_, _, _, err := svc.CreateObjectVersion(ctx, s.bucketName(), s.bucketID(), "key", current, 1, "etag", "text/plain")
	s.Require().NoError(err)
	oldID := s.FixtureUUID(s.T().Name(), "deleted")
	for _, blob := range []string{orphan, orphan, current} {
		_, _, _, err = svc.CreateObjectVersion(ctx, s.bucketName(), oldID, "key", blob, 1, "etag", "text/plain")
		s.Require().ErrorIs(err, domainerrors.ErrBucketNotFound)
	}
	s.Equal(int64(1), s.MustCount("object_delete_outbox"))
	s.Equal(int64(1), s.MustCountWhere("object_delete_outbox", "blob_id=$1 AND NOT retire_object", orphan))
	s.Equal(int64(1), s.MustCountWhere("versions", "blob_id=$1", current))
	s.Equal(int64(2), s.MustCount("registered_blobs"))
}
