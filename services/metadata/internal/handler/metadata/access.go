package metadata

import (
	"context"

	"github.com/alesplll/grask/services/metadata/internal/model"
	pb "github.com/alesplll/grask/shared/pkg/go/metadata/v1"
)

func (h *handler) ResolveObjectAccess(ctx context.Context, r *pb.ResolveObjectAccessRequest) (*pb.ResolveObjectAccessResponse, error) {
	a, err := h.access.Resolve(ctx, r.GetBucketName(), r.GetKey(), r.GetVersionId(), r.GetObjectId())
	if err != nil {
		return nil, err
	}
	return &pb.ResolveObjectAccessResponse{BucketId: a.BucketID, OwnerId: a.OwnerID, ObjectId: a.ObjectID, VersionId: a.VersionID, DeleteMarkerId: a.DeleteMarkerID, MarkerModifiedMs: a.MarkerModifiedMS}, nil
}

func (h *handler) CreateOwnedObjectVersion(ctx context.Context, r *pb.CreateObjectVersionRequest) (*pb.CreateObjectVersionResponse, error) {
	a := model.Access{BucketID: r.GetBucketId(), OwnerID: r.GetOwnerId(), ObjectID: r.GetExpectedObjectId()}
	var out *pb.CreateObjectVersionResponse
	err := h.access.Mutate(ctx, r.GetBucketName(), r.GetKey(), r.GetBlobId(), a, func(ctx context.Context) error {
		var err error
		out, err = h.CreateObjectVersion(ctx, r)
		return err
	})
	return out, err
}

func (h *handler) DeleteOwnedObject(ctx context.Context, r *pb.DeleteObjectMetaRequest) (*pb.DeleteObjectMetaResponse, error) {
	a := model.Access{BucketID: r.GetBucketId(), OwnerID: r.GetOwnerId(), ObjectID: r.GetExpectedObjectId()}
	var out *pb.DeleteObjectMetaResponse
	err := h.access.Mutate(ctx, r.GetBucketName(), r.GetKey(), "", a, func(ctx context.Context) error {
		var err error
		out, err = h.DeleteObjectMeta(ctx, r)
		return err
	})
	return out, err
}
