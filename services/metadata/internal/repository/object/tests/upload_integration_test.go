//go:build integration

package tests

import (
	domainerrors "github.com/alesplll/grask/services/metadata/internal/errors/domain_errors"
	metadatahandler "github.com/alesplll/grask/services/metadata/internal/handler/metadata"
	objectrepo "github.com/alesplll/grask/services/metadata/internal/repository/object"
	objectservice "github.com/alesplll/grask/services/metadata/internal/service/object"
	"github.com/alesplll/grask/shared/pkg/go-kit/client/db/transaction"
	pb "github.com/alesplll/grask/shared/pkg/go/metadata/v1"
	"google.golang.org/protobuf/proto"
)

func (s *ObjectRepositorySuite) uploadHandler() pb.UploadServiceServer {
	tx := transaction.NewTransactionManager(s.client.DB())
	access := objectservice.AccessService{Catalog: objectrepo.AccessRepository{DB: s.client.DB()}, Tx: tx, Objects: s.repo}
	objects := objectservice.NewService(s.repo, tx, nil, nil)
	return metadatahandler.NewUploadHandler(s.client.DB(), tx, s.repo, metadatahandler.NewHandler(nil, objects, access))
}

func (s *ObjectRepositorySuite) uploadRequests(size int64) (*pb.BeginUploadRequest, *pb.CommitUploadRequest, *pb.AbortUploadRequest) {
	s.mustRecreateBucket(s.bucketID(), s.bucketName(), s.ownerID())
	operationID := s.FixtureUUID(s.T().Name(), "operation")
	begin := &pb.BeginUploadRequest{OperationId: operationID, Object: &pb.UploadObject{
		BucketName: s.bucketName(), BucketId: s.bucketID(), OwnerId: s.ownerID(), Key: "key",
		BlobId: s.blobID("upload"), SizeBytes: size, ContentType: "text/plain",
	}}
	object := proto.Clone(begin.GetObject()).(*pb.UploadObject)
	object.SizeBytes = 10
	object.Etag = "etag"
	return begin, &pb.CommitUploadRequest{OperationId: operationID, Object: object}, &pb.AbortUploadRequest{OperationId: operationID}
}

func (s *ObjectRepositorySuite) TestUploadCommitResponseCanBeRecovered() {
	ctx := s.Context()
	begin, commit, abort := s.uploadRequests(-1)
	upload := s.uploadHandler()
	pending, err := upload.BeginUpload(ctx, begin)
	s.Require().NoError(err)
	s.False(pending.GetCommitted())
	s.False(pending.GetAborted())
	s.Equal(int64(0), s.MustCount("versions"))

	first, err := upload.CommitUpload(ctx, commit)
	s.Require().NoError(err)
	s.Require().True(first.GetCommitted())
	s.Require().NotEmpty(first.GetVersion().GetVersionId())
	s.NotZero(first.GetVersion().GetCreatedAt())

	// A fresh handler recovers the original outcome from PostgreSQL.
	upload = s.uploadHandler()
	retry, err := upload.CommitUpload(ctx, commit)
	s.Require().NoError(err)
	s.True(proto.Equal(first, retry))
	retry, err = upload.BeginUpload(ctx, begin)
	s.Require().NoError(err)
	s.True(proto.Equal(first, retry))

	conflict := proto.Clone(commit).(*pb.CommitUploadRequest)
	conflict.Object.Etag = "different"
	_, err = upload.CommitUpload(ctx, conflict)
	s.Require().ErrorContains(err, "identity conflict")

	retry, err = upload.AbortUpload(ctx, abort)
	s.Require().NoError(err)
	s.True(proto.Equal(first, retry))
	s.Equal(int64(1), s.MustCountWhere("versions", "blob_id=$1", begin.Object.BlobId))
	s.Equal(int64(0), s.MustCountWhere("object_delete_outbox", "blob_id=$1", begin.Object.BlobId))
}

func (s *ObjectRepositorySuite) TestUploadAbortSchedulesOneCleanup() {
	ctx := s.Context()
	begin, commit, abort := s.uploadRequests(10)
	upload := s.uploadHandler()
	_, err := upload.BeginUpload(ctx, begin)
	s.Require().NoError(err)

	different := proto.Clone(begin).(*pb.BeginUploadRequest)
	different.Object.Key = "other"
	_, err = upload.BeginUpload(ctx, different)
	s.Require().ErrorContains(err, "identity conflict")

	different.OperationId = s.FixtureUUID(s.T().Name(), "other operation")
	_, err = upload.BeginUpload(ctx, different)
	s.Require().ErrorContains(err, "identity conflict")

	badSize := proto.Clone(commit).(*pb.CommitUploadRequest)
	badSize.Object.SizeBytes++
	_, err = upload.CommitUpload(ctx, badSize)
	s.Require().ErrorContains(err, "identity conflict")

	for i := 0; i < 2; i++ {
		result, err := upload.AbortUpload(ctx, abort)
		s.Require().NoError(err)
		s.True(result.GetAborted())
		s.False(result.GetCommitted())
	}
	result, err := upload.CommitUpload(ctx, commit)
	s.Require().NoError(err)
	s.True(result.GetAborted())
	s.Equal(int64(0), s.MustCount("versions"))
	s.Equal(int64(1), s.MustCountWhere("object_delete_outbox", "blob_id=$1 AND NOT retire_object", begin.Object.BlobId))
}

func (s *ObjectRepositorySuite) TestUploadGenerationChangeLeavesAbortableOperation() {
	ctx := s.Context()
	begin, commit, abort := s.uploadRequests(10)
	upload := s.uploadHandler()
	_, err := upload.BeginUpload(ctx, begin)
	s.Require().NoError(err)

	s.mustRecreateObject(s.objectID("replacement"), s.bucketID(), "key", nil, "active")
	_, err = upload.CommitUpload(ctx, commit)
	s.Require().ErrorIs(err, domainerrors.ErrGenerationChanged)
	s.Equal(int64(0), s.MustCount("versions"))
	s.Equal(int64(0), s.MustCountWhere("object_delete_outbox", "blob_id=$1", begin.Object.BlobId))

	result, err := upload.AbortUpload(ctx, abort)
	s.Require().NoError(err)
	s.True(result.GetAborted())
	s.Equal(int64(1), s.MustCountWhere("object_delete_outbox", "blob_id=$1 AND NOT retire_object", begin.Object.BlobId))
}

func (s *ObjectRepositorySuite) TestUploadCommitAndAbortSerialize() {
	ctx := s.Context()
	begin, commit, abort := s.uploadRequests(10)
	upload := s.uploadHandler()
	_, err := upload.BeginUpload(ctx, begin)
	s.Require().NoError(err)

	type outcome struct {
		result *pb.UploadResult
		err    error
	}
	committed, aborted := make(chan outcome, 1), make(chan outcome, 1)
	go func() {
		result, err := upload.CommitUpload(ctx, commit)
		committed <- outcome{result, err}
	}()
	go func() {
		result, err := upload.AbortUpload(ctx, abort)
		aborted <- outcome{result, err}
	}()

	publication, cleanup := <-committed, <-aborted
	s.Require().NoError(publication.err)
	s.Require().NoError(cleanup.err)
	s.True(proto.Equal(publication.result, cleanup.result))
	if publication.result.GetCommitted() {
		s.Equal(int64(1), s.MustCountWhere("versions", "blob_id=$1", begin.Object.BlobId))
		s.Equal(int64(0), s.MustCountWhere("object_delete_outbox", "blob_id=$1", begin.Object.BlobId))
	} else {
		s.True(publication.result.GetAborted())
		s.Equal(int64(0), s.MustCountWhere("versions", "blob_id=$1", begin.Object.BlobId))
		s.Equal(int64(1), s.MustCountWhere("object_delete_outbox", "blob_id=$1", begin.Object.BlobId))
	}
}

func (s *ObjectRepositorySuite) TestUploadExpirationFencesDelayedCommit() {
	ctx := s.Context()
	begin, commit, _ := s.uploadRequests(10)
	upload := s.uploadHandler()
	_, err := upload.BeginUpload(ctx, begin)
	s.Require().NoError(err)
	journal := objectrepo.UploadJournal{DB: s.client.DB()}
	s.Require().NoError(journal.ExpirePending(ctx))
	s.Zero(s.MustCount("object_delete_outbox"))
	s.MustExec("UPDATE upload_operations SET created_at=now()-interval '25 hours'")
	s.Require().NoError(journal.ExpirePending(ctx))
	s.Require().NoError(journal.ExpirePending(ctx))
	result, err := upload.CommitUpload(ctx, commit)
	s.Require().NoError(err)
	s.True(result.GetAborted())
	s.Zero(s.MustCount("versions"))
	s.Equal(int64(1), s.MustCountWhere("object_delete_outbox", "blob_id=$1 AND NOT retire_object", begin.Object.BlobId))
}
