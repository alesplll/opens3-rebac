package testkit

import (
	"context"

	pb "github.com/alesplll/grask/shared/pkg/go/metadata/v1"
	quota "github.com/alesplll/grask/shared/pkg/go/quota/v1"
	storage "github.com/alesplll/grask/shared/pkg/go/storage/v1"
	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type UploadState struct {
	DenyAfter, LoseResponses          int
	FailQuota, FailPublish, FailAbort bool
	Checks, Commits, Aborts, Refunds  int
	Usage, Objects                    int64
	OperationID, Subject, Bucket      string
	published                         *pb.UploadResult
}

func (u *Upstream) registerUploads(registrar grpc.ServiceRegistrar) {
	pb.RegisterUploadServiceServer(registrar, &uploadServer{u: u})
	quota.RegisterQuotaServiceServer(registrar, &quotaServer{u: u})
}

func (s *storageServer) StoreOwnedObject(stream storage.DataStorageService_StoreOwnedObjectServer) error {
	return s.StoreObject(stream)
}

type uploadServer struct {
	pb.UnimplementedUploadServiceServer
	u *Upstream
}
type quotaServer struct {
	quota.UnimplementedQuotaServiceServer
	u *Upstream
}

func (s *uploadServer) BeginUpload(ctx context.Context, r *pb.BeginUploadRequest) (*pb.UploadResult, error) {
	if s.u.OnMetadata != nil {
		if err := s.u.OnMetadata(ctx, "BeginUpload"); err != nil {
			return nil, err
		}
	}
	s.u.Lock()
	defer s.u.Unlock()
	s.u.Upload.OperationID = r.OperationId
	return &pb.UploadResult{}, nil
}

func (s *uploadServer) CommitUpload(_ context.Context, r *pb.CommitUploadRequest) (*pb.UploadResult, error) {
	u := s.u
	u.Lock()
	defer u.Unlock()
	a := &u.Upload
	a.Commits++
	if a.OperationID != r.OperationId || u.Blobs[r.Object.BlobId] == nil {
		return nil, status.Error(codes.InvalidArgument, "unknown operation or blob")
	}
	if a.FailPublish {
		return nil, status.Error(codes.Internal, "cannot publish")
	}
	if a.published == nil {
		a.published = &pb.UploadResult{Committed: true, Version: &pb.UploadVersion{VersionId: uuid.NewString(), ObjectId: uuid.NewString()}}
	}
	if a.Commits <= a.LoseResponses {
		return nil, status.Error(codes.Unavailable, "response lost")
	}
	return a.published, nil
}
func (s *uploadServer) AbortUpload(_ context.Context, r *pb.AbortUploadRequest) (*pb.UploadResult, error) {
	s.u.Lock()
	defer s.u.Unlock()
	a := &s.u.Upload
	a.Aborts++
	if a.FailAbort || a.OperationID != r.OperationId {
		return nil, status.Error(codes.Unavailable, "offline")
	}
	if a.published != nil {
		return a.published, nil
	}
	return &pb.UploadResult{Aborted: true}, nil
}

func (s *quotaServer) CheckQuota(_ context.Context, r *quota.CheckQuotaRequest) (*quota.CheckQuotaResponse, error) {
	s.u.Lock()
	defer s.u.Unlock()
	a := &s.u.Upload
	a.Checks++
	if a.FailQuota {
		return nil, status.Error(codes.Unavailable, "offline")
	}
	if a.DenyAfter > 0 && a.Checks >= a.DenyAfter {
		return &quota.CheckQuotaResponse{}, nil
	}
	a.Subject, a.Bucket = r.SubjectId, r.BucketId
	a.Usage += r.Delta.Bytes
	a.Objects += r.Delta.Objects
	return &quota.CheckQuotaResponse{Allowed: true}, nil
}
func (s *quotaServer) UpdateUsage(_ context.Context, r *quota.UpdateUsageRequest) (*quota.UpdateUsageResponse, error) {
	s.u.Lock()
	defer s.u.Unlock()
	a := &s.u.Upload
	if r.SubjectId != a.Subject || r.BucketId != a.Bucket {
		return nil, status.Error(codes.InvalidArgument, "wrong scope")
	}
	a.Refunds++
	a.Usage += r.Delta.Bytes
	a.Objects += r.Delta.Objects
	return &quota.UpdateUsageResponse{}, nil
}
