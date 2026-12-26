//go:build integration

package tests

import (
	"context"

	domainerrors "github.com/alesplll/grask/services/metadata/internal/errors/domain_errors"
	objectrepo "github.com/alesplll/grask/services/metadata/internal/repository/object"
	objectservice "github.com/alesplll/grask/services/metadata/internal/service/object"
	"github.com/alesplll/grask/shared/pkg/go-kit/client/db/transaction"
)

func (s *ObjectRepositorySuite) TestObjectGenerationGuard() {
	ctx, name := s.Context(), s.bucketName()
	s.mustRecreateBucket(s.bucketID(), name, s.ownerID())
	tx := transaction.NewTransactionManager(s.client.DB())
	access := objectservice.AccessService{Catalog: objectrepo.AccessRepository{DB: s.client.DB()}, Tx: tx, Objects: s.repo}
	svc := objectservice.NewService(s.repo, tx, nil, nil)
	empty, err := access.Resolve(ctx, name, "key", "", "")
	s.Require().NoError(err)
	s.Equal(s.ownerID(), empty.OwnerID)
	s.Empty(empty.ObjectID)
	create := func(ctx context.Context) error {
		_, _, _, err := svc.CreateObjectVersion(ctx, name, s.bucketID(), "key", s.blobID("first"), 1, "etag", "text/plain")
		return err
	}
	s.Require().NoError(access.Mutate(ctx, name, "key", s.blobID("first"), empty, create))
	old, err := access.Resolve(ctx, name, "key", "", "")
	s.Require().NoError(err)
	s.NotEmpty(old.VersionID)
	grant, err := access.Resolve(ctx, "", "", "", old.ObjectID)
	s.Require().NoError(err)
	s.Equal(old, grant)
	unexpected := func(context.Context) error { s.Fail("stale mutation executed"); return nil }
	s.ErrorIs(access.Mutate(ctx, name, "key", s.blobID("late"), empty, unexpected), domainerrors.ErrGenerationChanged)
	s.Equal(int64(1), s.MustCountWhere("object_delete_outbox", "blob_id=$1", s.blobID("late")))
	remove := func(ctx context.Context) error { _, err := svc.DeleteObjectMeta(ctx, name, "key", ""); return err }
	s.Require().NoError(access.Mutate(ctx, name, "key", "", old, remove))
	id, _, _, err := svc.CreateObjectVersion(ctx, name, s.bucketID(), "key", s.blobID("second"), 2, "etag", "text/plain")
	s.Require().NoError(err)
	s.Require().NotEqual(old.ObjectID, id)
	s.ErrorIs(access.Mutate(ctx, name, "key", "", old, unexpected), domainerrors.ErrGenerationChanged)
	replacement, err := access.Resolve(ctx, name, "key", old.VersionID, "")
	s.Require().NoError(err)
	s.Equal(id, replacement.ObjectID)
	s.Empty(replacement.VersionID)
	s.Require().NoError(remove(ctx))
	s.mustRecreateBucket(s.FixtureUUID(name, "replacement"), name, s.ownerID())
	s.ErrorIs(access.Mutate(ctx, name, "key", "", empty, unexpected), domainerrors.ErrBucketNotFound)
}

func (s *ObjectRepositorySuite) TestPendingVersionVisibility() {
	ctx := s.Context()
	id := s.objectID("pending")
	s.mustRecreateObjectWithoutCurrentVersion(id, "key")
	repo := objectrepo.AccessRepository{DB: s.client.DB()}
	s.mustRecreateVersion(s.versionID("pending"), id, nil, 0, "", "", 2, "blob", "pending")
	s.MustExec("UPDATE objects SET pending_version_id=$1 WHERE id=$2", s.versionID("pending"), id)
	a, err := repo.Resolve(ctx, s.bucketName(), "key", "", "")
	s.Require().NoError(err)
	s.Empty(a.VersionID)
	s.mustRecreateVersion(s.versionID("current"), id, strPtr(s.blobID("current")), 4, "etag", "text/plain", 1, "blob", "committed")
	s.mustSetCurrentVersion(id, s.versionID("current"))
	a, err = repo.Resolve(ctx, s.bucketName(), "key", "", "")
	s.Require().NoError(err)
	s.Equal(s.versionID("current"), a.VersionID)
	a, err = repo.Resolve(ctx, s.bucketName(), "key", s.versionID("pending"), "")
	s.Require().NoError(err)
	s.Empty(a.VersionID)
}
