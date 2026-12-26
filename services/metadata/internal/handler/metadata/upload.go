package metadata

import (
	"context"
	"errors"

	"github.com/alesplll/grask/services/metadata/internal/repository"
	objectrepo "github.com/alesplll/grask/services/metadata/internal/repository/object"
	"github.com/alesplll/grask/shared/pkg/go-kit/client/db"
	"github.com/alesplll/grask/shared/pkg/go-kit/sys"
	"github.com/alesplll/grask/shared/pkg/go-kit/sys/codes"
	"github.com/alesplll/grask/shared/pkg/go-kit/sys/validate"
	pb "github.com/alesplll/grask/shared/pkg/go/metadata/v1"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v4"
	"google.golang.org/protobuf/proto"
)

var (
	errUploadConflict = sys.NewCommonError("upload operation identity conflict", codes.AlreadyExists)
	errUploadMissing  = sys.NewCommonError("upload operation not found", codes.NotFound)
)

type OwnedVersionPublisher interface {
	CreateOwnedObjectVersion(context.Context, *pb.CreateObjectVersionRequest) (*pb.CreateObjectVersionResponse, error)
}

type uploadHandler struct {
	pb.UnimplementedUploadServiceServer
	journal objectrepo.UploadJournal
	objects repository.ObjectRepository
	publish OwnedVersionPublisher
	tx      db.TxManager
}

func NewUploadHandler(database db.DB, tx db.TxManager, objects repository.ObjectRepository, publish OwnedVersionPublisher) pb.UploadServiceServer {
	return &uploadHandler{journal: objectrepo.UploadJournal{DB: database}, objects: objects, publish: publish, tx: tx}
}

func (h *uploadHandler) BeginUpload(ctx context.Context, req *pb.BeginUploadRequest) (*pb.UploadResult, error) {
	id, object := req.GetOperationId(), req.GetObject()
	if err := validateUpload(id, object); err != nil {
		return nil, err
	}
	if object.GetSizeBytes() < -1 || object.GetEtag() != "" {
		return nil, validate.NewValidationErrors("begin upload requires a valid expected size and an empty etag")
	}
	request, err := proto.Marshal(object)
	if err != nil {
		return nil, err
	}
	var result *pb.UploadResult
	err = h.tx.ReadCommitted(ctx, func(ctx context.Context) error {
		if err := h.journal.Begin(ctx, id, object.GetBlobId(), request); err != nil {
			return err
		}
		op, err := h.journal.Lock(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return errUploadConflict
		}
		if err != nil {
			return err
		}
		if err := checkUploadRequest(op.BeginRequest, object); err != nil {
			return err
		}
		result, err = uploadResult(op)
		return err
	})
	return result, err
}

func (h *uploadHandler) CommitUpload(ctx context.Context, req *pb.CommitUploadRequest) (*pb.UploadResult, error) {
	id, object := req.GetOperationId(), req.GetObject()
	if err := validateUpload(id, object); err != nil {
		return nil, err
	}
	if object.GetSizeBytes() < 0 || object.GetEtag() == "" {
		return nil, validate.NewValidationErrors("commit upload requires the actual size and etag")
	}
	var result *pb.UploadResult
	err := h.withLockedUpload(ctx, id, func(ctx context.Context, op objectrepo.UploadOperation) error {
		if op.CommitRequest != nil {
			if err := checkUploadRequest(op.CommitRequest, object); err != nil {
				return err
			}
			var err error
			result, err = uploadResult(op)
			return err
		}

		var begun pb.UploadObject
		if err := proto.Unmarshal(op.BeginRequest, &begun); err != nil {
			return err
		}
		if begun.GetSizeBytes() != -1 && begun.GetSizeBytes() != object.GetSizeBytes() {
			return errUploadConflict
		}
		begun.SizeBytes, begun.Etag = object.GetSizeBytes(), object.GetEtag()
		if !proto.Equal(&begun, object) {
			return errUploadConflict
		}
		if op.Aborted {
			result = &pb.UploadResult{Aborted: true}
			return nil
		}

		// The publisher's nested transactions join this transaction, so the version
		// and its replayable result commit together. On rejection Abort handles GC.
		published, err := h.publish.CreateOwnedObjectVersion(ctx, &pb.CreateObjectVersionRequest{
			BucketName: object.GetBucketName(), Key: object.GetKey(), BlobId: object.GetBlobId(),
			SizeBytes: object.GetSizeBytes(), Etag: object.GetEtag(), ContentType: object.GetContentType(),
			BucketId: object.GetBucketId(), OwnerId: object.GetOwnerId(), ExpectedObjectId: object.GetExpectedObjectId(),
		})
		if err != nil {
			return err
		}
		request, err := proto.Marshal(object)
		if err != nil {
			return err
		}
		version := &pb.UploadVersion{
			ObjectId: published.GetObjectId(), VersionId: published.GetVersionId(), CreatedAt: published.GetCreatedAt(),
		}
		if version.GetObjectId() == "" || version.GetVersionId() == "" {
			return errors.New("publication returned an incomplete upload result")
		}
		versionBytes, err := proto.Marshal(version)
		if err != nil {
			return err
		}
		if err := h.journal.Commit(ctx, id, request, versionBytes); err != nil {
			return err
		}
		result = &pb.UploadResult{Committed: true, Version: version}
		return nil
	})
	return result, err
}

func (h *uploadHandler) AbortUpload(ctx context.Context, req *pb.AbortUploadRequest) (*pb.UploadResult, error) {
	id := req.GetOperationId()
	if !uploadUUID(id) {
		return nil, validate.NewValidationErrors("invalid upload operation id")
	}
	var result *pb.UploadResult
	err := h.withLockedUpload(ctx, id, func(ctx context.Context, op objectrepo.UploadOperation) error {
		if op.Aborted || op.VersionResult != nil {
			var err error
			result, err = uploadResult(op)
			return err
		}
		if err := h.objects.DiscardUnpublishedBlob(ctx, op.BlobID); err != nil {
			return err
		}
		if err := h.journal.Abort(ctx, id); err != nil {
			return err
		}
		result = &pb.UploadResult{Aborted: true}
		return nil
	})
	return result, err
}

func (h *uploadHandler) withLockedUpload(ctx context.Context, id string, fn func(context.Context, objectrepo.UploadOperation) error) error {
	return h.tx.ReadCommitted(ctx, func(ctx context.Context) error {
		op, err := h.journal.Lock(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return errUploadMissing
		}
		if err != nil {
			return err
		}
		return fn(ctx, op)
	})
}

func validateUpload(id string, object *pb.UploadObject) error {
	for _, value := range []string{id, object.GetBlobId(), object.GetBucketId(), object.GetOwnerId()} {
		if !uploadUUID(value) {
			return validate.NewValidationErrors("invalid upload operation or object scope id")
		}
	}
	if object.GetBucketName() == "" || object.GetKey() == "" ||
		(object.GetExpectedObjectId() != "" && !uploadUUID(object.GetExpectedObjectId())) {
		return validate.NewValidationErrors("invalid upload object scope")
	}
	return nil
}

func uploadUUID(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && value == id.String() && id != uuid.Nil
}

func checkUploadRequest(stored []byte, request *pb.UploadObject) error {
	var expected pb.UploadObject
	if err := proto.Unmarshal(stored, &expected); err != nil {
		return err
	}
	if !proto.Equal(&expected, request) {
		return errUploadConflict
	}
	return nil
}

func uploadResult(op objectrepo.UploadOperation) (*pb.UploadResult, error) {
	if op.VersionResult == nil {
		return &pb.UploadResult{Aborted: op.Aborted}, nil
	}
	version := &pb.UploadVersion{}
	if err := proto.Unmarshal(op.VersionResult, version); err != nil {
		return nil, err
	}
	if version.GetObjectId() == "" || version.GetVersionId() == "" {
		return nil, errors.New("journal contains an incomplete upload result")
	}
	return &pb.UploadResult{Committed: true, Version: version}, nil
}
