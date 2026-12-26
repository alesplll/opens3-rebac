//go:build integration

package tests

import (
	"context"
	"testing"
	"time"

	domainerrors "github.com/alesplll/grask/services/metadata/internal/errors/domain_errors"
	objectRepo "github.com/alesplll/grask/services/metadata/internal/repository/object"
	bucketService "github.com/alesplll/grask/services/metadata/internal/service/bucket"
	objectService "github.com/alesplll/grask/services/metadata/internal/service/object"
	"github.com/alesplll/grask/shared/pkg/go-kit/client/db"
	"github.com/alesplll/grask/shared/pkg/go-kit/client/db/transaction"
	"github.com/alesplll/grask/shared/pkg/go-kit/contextx/txctx"
	"github.com/jackc/pgx/v4"
	"github.com/stretchr/testify/require"
)

func (s *BucketRepositorySuite) TestDelete_GuardsAndOutbox() {
	ctx := s.Context()
	id, name, owner := s.bucketID("active"), s.bucketName("active"), s.ownerID("active")
	s.mustRecreateBucket(id, name, owner)
	svc := bucketService.NewService(s.repo, transaction.NewTransactionManager(s.client.DB()))

	s.Require().ErrorIs(svc.DeleteBucket(ctx, name, s.ownerID("other"), id), domainerrors.ErrBucketPermissionDenied)
	s.Require().ErrorIs(svc.DeleteBucket(ctx, name, owner, s.bucketID("old")), domainerrors.ErrBucketNotFound)
	s.Require().Equal(int64(1), s.MustCount("buckets"))
	s.Require().Zero(s.MustCount("bucket_delete_outbox"))

	s.Require().NoError(svc.DeleteBucket(ctx, name, owner, id))
	s.Require().Zero(s.MustCount("buckets"))
	s.Require().Equal(int64(1), s.MustCountWhere("bucket_delete_outbox", "bucket_id = $1 AND bucket_name = $2", id, name))
	s.Require().ErrorIs(svc.DeleteBucket(ctx, name, owner, id), domainerrors.ErrBucketNotFound)
	s.Require().Equal(int64(1), s.MustCount("bucket_delete_outbox"))
}

func (s *BucketRepositorySuite) TestDelete_RollsBackIfOutboxRejectsEvent() {
	ctx := s.Context()
	id, name, owner := s.bucketID("active"), s.bucketName("active"), s.ownerID("active")
	s.mustRecreateBucket(id, name, owner)
	s.MustExec("ALTER TABLE bucket_delete_outbox ADD CONSTRAINT reject_bucket_event CHECK (false)")
	defer s.MustExec("ALTER TABLE bucket_delete_outbox DROP CONSTRAINT reject_bucket_event")

	svc := bucketService.NewService(s.repo, transaction.NewTransactionManager(s.client.DB()))
	s.Require().ErrorContains(svc.DeleteBucket(ctx, name, owner, id), "reject_bucket_event")
	s.Require().Equal(int64(1), s.MustCountWhere("buckets", "id = $1", id))
	s.Require().Zero(s.MustCount("bucket_delete_outbox"))
}

func (s *BucketRepositorySuite) TestDelete_BlocksPendingVersionsAndDeleteMarkers() {
	for _, state := range []struct {
		name       string
		versionSQL string
	}{
		{name: "pending", versionSQL: "INSERT INTO versions (object_id, version_number) VALUES ($1, 1)"},
		{name: "delete marker", versionSQL: "INSERT INTO versions (object_id, version_number, kind, state, committed_at) VALUES ($1, 1, 'delete_marker', 'committed', now())"},
	} {
		s.Run(state.name, func() {
			id, name, owner := s.bucketID(state.name), s.bucketName(state.name), s.ownerID(state.name)
			objectID := s.objectID(state.name)
			s.mustRecreateBucket(id, name, owner)
			s.mustRecreateObject(objectID, id, s.objectKey(state.name))
			s.MustExec(state.versionSQL, objectID)
			s.MustExec("UPDATE objects SET status = 'inactive' WHERE id = $1", objectID)

			svc := bucketService.NewService(s.repo, transaction.NewTransactionManager(s.client.DB()))
			s.Require().ErrorIs(svc.DeleteBucket(s.Context(), name, owner, id), domainerrors.ErrBucketNotEmpty)
			s.Require().Equal(int64(1), s.MustCountWhere("buckets", "id = $1", id))
			s.Require().Zero(s.MustCount("bucket_delete_outbox"))
		})
	}
}

func (s *BucketRepositorySuite) TestDelete_ConcurrentPutCommitsFirst() {
	ctx, cancel := context.WithTimeout(s.Context(), 15*time.Second)
	defer cancel()
	id, name, owner := s.bucketID("active"), s.bucketName("active"), s.ownerID("active")
	s.mustRecreateBucket(id, name, owner)
	blob := s.FixtureUUID(s.T().Name(), "blob", "put")
	txm := transaction.NewTransactionManager(s.client.DB())
	buckets := bucketService.NewService(s.repo, txm)
	objects := objectService.NewService(objectRepo.NewRepository(s.client), txm, nil, nil)

	putTx, err := s.Pool().BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	s.Require().NoError(err)
	defer putTx.Rollback(context.Background())
	_, _, _, err = objects.CreateObjectVersion(txctx.InjectTx(ctx, putTx), name, id, "photo", blob, 1, "", "")
	s.Require().NoError(err)

	result := startBlockedOperation(s.T(), ctx, s.client.DB(), txm, func(ctx context.Context) error {
		return buckets.DeleteBucket(ctx, name, owner, id)
	})
	s.Require().NoError(putTx.Commit(ctx))
	s.Require().ErrorIs(<-result, domainerrors.ErrBucketNotEmpty)
	s.Require().Equal(int64(1), s.MustCount("objects"))
	s.Require().Equal(int64(1), s.MustCount("versions"))
	s.Require().Zero(s.MustCount("bucket_delete_outbox"))
}

func (s *BucketRepositorySuite) TestDelete_ConcurrentPutSeesDeletedGeneration() {
	ctx, cancel := context.WithTimeout(s.Context(), 15*time.Second)
	defer cancel()
	id, name, owner := s.bucketID("active"), s.bucketName("active"), s.ownerID("active")
	s.mustRecreateBucket(id, name, owner)
	txManager := transaction.NewTransactionManager(s.client.DB())
	buckets := bucketService.NewService(s.repo, txManager)
	objects := objectRepo.NewRepository(s.client)

	deleteTx, err := s.Pool().BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	s.Require().NoError(err)
	defer deleteTx.Rollback(context.Background())
	s.Require().NoError(buckets.DeleteBucket(txctx.InjectTx(ctx, deleteTx), name, owner, id))

	result := startBlockedOperation(s.T(), ctx, s.client.DB(), txManager, func(ctx context.Context) error {
		_, err := objects.UpsertObject(ctx, name, id, "photo")
		return err
	})
	s.Require().NoError(deleteTx.Commit(ctx))
	s.Require().ErrorIs(<-result, domainerrors.ErrBucketNotFound)

	newID := s.bucketID("recreated")
	s.mustRecreateBucket(newID, name, owner)
	_, err = objects.UpsertObject(ctx, name, id, "photo")
	s.Require().ErrorIs(err, domainerrors.ErrBucketNotFound)
	s.Require().Zero(s.MustCount("objects"))
	s.Require().Equal(int64(1), s.MustCountWhere("bucket_delete_outbox", "bucket_id = $1", id))
}

func startBlockedOperation(t *testing.T, ctx context.Context, database db.DB, txm db.TxManager, op db.Handler) <-chan error {
	t.Helper()
	pidCh := make(chan int, 1)
	result := make(chan error, 1)
	go func() {
		result <- txm.ReadCommitted(ctx, func(ctx context.Context) error {
			var pid int
			if err := database.QueryRowContext(ctx, db.Query{QueryRaw: "SELECT pg_backend_pid()"}).Scan(&pid); err != nil {
				return err
			}
			pidCh <- pid
			return op(ctx)
		})
	}()

	var pid int
	select {
	case pid = <-pidCh:
	case err := <-result:
		t.Fatalf("operation exited before reporting its PostgreSQL backend: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	require.Eventually(t, func() bool {
		var blocked bool
		err := database.QueryRowContext(ctx, db.Query{
			QueryRaw: "SELECT cardinality(pg_blocking_pids($1)) > 0",
		}, pid).Scan(&blocked)
		return err == nil && blocked
	}, 5*time.Second, 10*time.Millisecond, "operation did not wait for the other transaction")
	return result
}
