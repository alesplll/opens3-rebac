package object

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/alesplll/grask/services/gateway/internal/client"
	domainerrors "github.com/alesplll/grask/services/gateway/internal/errors/domain_errors"
	"github.com/alesplll/grask/services/gateway/internal/model"
	"github.com/alesplll/grask/services/gateway/internal/service"
	"github.com/alesplll/grask/shared/pkg/go-kit/logger"
	pb "github.com/alesplll/grask/shared/pkg/go/metadata/v1"
	quota "github.com/alesplll/grask/shared/pkg/go/quota/v1"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Gateway publishes through the upload journal. No HTTP request may fall back
// to CreateObjectVersion if Quota or UploadService is down.
type uploader struct {
	service.ObjectService
	storage client.StorageClient
	journal pb.UploadServiceClient
	quotas  quota.QuotaServiceClient
	timeout time.Duration
}

func NewGatewayService(metadata client.MetadataClient, storage client.StorageClient, journal pb.UploadServiceClient, quotas quota.QuotaServiceClient, timeout time.Duration) service.ObjectService {
	return &uploader{NewService(metadata, storage), storage, journal, quotas, timeout}
}

func (u *uploader) Put(ctx context.Context, bucket, key string, body io.Reader, size *int64, contentType string) (model.PutResult, error) {
	s := model.Scope(ctx)
	if s.OperationID == "" || s.BlobID == "" || s.OwnerID == "" || s.BucketID == "" {
		return model.PutResult{}, errors.New("missing authorized upload scope")
	}
	declared := int64(-1)
	if size != nil {
		declared = *size
	}
	object := &pb.UploadObject{
		BucketName: bucket, Key: key, BlobId: s.BlobID, SizeBytes: declared,
		ContentType: contentType, BucketId: s.BucketID, OwnerId: s.OwnerID,
		ExpectedObjectId: s.ObjectID,
	}
	beginCtx, cancel := context.WithTimeout(ctx, u.timeout)
	started, err := u.journal.BeginUpload(beginCtx, &pb.BeginUploadRequest{OperationId: s.OperationID, Object: object})
	cancel()
	if err != nil {
		return model.PutResult{}, err
	}
	if started == nil || started.Committed || started.Aborted {
		return model.PutResult{}, status.Error(codes.FailedPrecondition, "operation already finished")
	}

	r := reservation{service: u.quotas, timeout: u.timeout, subject: "user:" + s.OwnerID, bucket: "bucket:" + s.BucketID}
	// Each retained blob version consumes one object, even on overwrite.
	err = r.reserve(ctx, max(declared, 0), 1)
	if err == nil && size == nil {
		body = &meteredReader{ctx: ctx, body: body, quota: &r}
	}
	var stored model.StoredObject
	if err == nil {
		stored, err = u.storage.Store(ctx, body, size, contentType)
	}
	if err == nil && (stored.BlobID != s.BlobID || stored.Size != r.bytes || stored.ETag == "") {
		err = errors.New("inconsistent storage acknowledgement")
	}
	// Once bytes may be durable, finish the operation despite a client disconnect.
	cleanup := context.WithoutCancel(ctx)
	commitAttempted := err == nil
	if commitAttempted {
		object.SizeBytes, object.Etag = stored.Size, stored.ETag
		result, commitErr := u.commit(cleanup, &pb.CommitUploadRequest{OperationId: s.OperationID, Object: object})
		if commitErr == nil {
			return model.PutResult{ETag: stored.ETag, VersionID: result}, nil
		}
		err = commitErr
	}

	abortCtx, stop := context.WithTimeout(cleanup, u.timeout)
	outcome, abortErr := u.journal.AbortUpload(abortCtx, &pb.AbortUploadRequest{OperationId: s.OperationID})
	stop()
	if abortErr == nil && outcome.GetCommitted() && !outcome.GetAborted() && outcome.GetVersion().GetVersionId() != "" && commitAttempted {
		// A commit won the journal lock but its response was lost.
		return model.PutResult{ETag: stored.ETag, VersionID: outcome.Version.VersionId}, nil
	}
	if abortErr != nil || !outcome.GetAborted() || outcome.GetCommitted() {
		logger.Error(cleanup, "PUT outcome needs reconciliation", zap.String("operation_id", s.OperationID), zap.Error(abortErr))
		// No commit was attempted on a failed transfer. Its known reservations
		// can be released even if the catalog is temporarily unavailable.
		if commitAttempted {
			return model.PutResult{}, status.Error(codes.Unavailable, "unknown publication outcome")
		}
	}
	if releaseErr := r.release(cleanup); releaseErr != nil {
		logger.Error(cleanup, "PUT compensation needs reconciliation", zap.String("operation_id", s.OperationID), zap.Error(releaseErr))
		return model.PutResult{}, domainerrors.ErrQuotaUnavailable
	}
	return model.PutResult{}, err
}

func (u *uploader) commit(ctx context.Context, req *pb.CommitUploadRequest) (string, error) {
	for attempt := 0; ; attempt++ {
		call, cancel := context.WithTimeout(ctx, u.timeout)
		result, err := u.journal.CommitUpload(call, req)
		cancel()
		if err == nil {
			if result.GetCommitted() && !result.GetAborted() && result.GetVersion().GetVersionId() != "" {
				return result.Version.VersionId, nil
			}
			return "", status.Error(codes.FailedPrecondition, "upload was not committed")
		}
		if attempt != 0 || (status.Code(err) != codes.Unavailable && status.Code(err) != codes.DeadlineExceeded) {
			return "", err
		}
		// Only the journaled mutation is safe to repeat. Do not retry Store or CheckQuota.
	}
}
