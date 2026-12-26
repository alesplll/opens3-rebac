// Package testkit holds the in-process Metadata and Storage gRPC fakes shared by Gateway tests.
// It is imported by tests only.
package testkit

import (
	"bytes"
	"context"
	"crypto/md5"
	"fmt"
	"io"
	"net"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/alesplll/grask/services/gateway/internal/client"
	metadataclient "github.com/alesplll/grask/services/gateway/internal/client/metadata"
	storageclient "github.com/alesplll/grask/services/gateway/internal/client/storage"
	"github.com/alesplll/grask/services/gateway/internal/service"
	objectservice "github.com/alesplll/grask/services/gateway/internal/service/object"
	"github.com/alesplll/grask/shared/pkg/go-kit/logger"
	metadatav1 "github.com/alesplll/grask/shared/pkg/go/metadata/v1"
	storagev1 "github.com/alesplll/grask/shared/pkg/go/storage/v1"
	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

const (
	// Bucket is the pre-existing bucket used by object tests.
	Bucket = "fixture"
	// RetrieveChunkSize is the size of one RetrieveObject message and of the Gateway's receive limit.
	RetrieveChunkSize = 1 << 20
	// MetadataTimeout is the per-RPC timeout of clients built by this package.
	MetadataTimeout = 5 * time.Second

	// Metadata RPC names passed to OnMetadata.
	OpHeadBucket          = "HeadBucket"
	OpCreateBucket        = "CreateBucket"
	OpDeleteOwnedBucket   = "DeleteOwnedBucket"
	OpListBuckets         = "ListBuckets"
	OpCreateObjectVersion = "CreateObjectVersion"
	OpGetObjectMeta       = "GetObjectMeta"
)

// Upstream is one fake of both downstream services. State fields must be set before traffic starts,
// or under the embedded mutex.
type Upstream struct {
	sync.Mutex
	Upload            UploadState
	Blobs             map[string][]byte
	Meta              map[string]*metadatav1.GetObjectMetaResponse // by object key
	StoreCount        int
	BucketID, OwnerID string
	buckets           map[string]*fakeBucket
	ListPage          func(*metadatav1.ListObjectsRequest) (*metadatav1.ListObjectsResponse, error)

	FailStore    error
	FailRetrieve error // returned after the last chunk
	// OnMetadata runs at the start of every Metadata RPC; a non-nil result is returned to the caller.
	OnMetadata func(ctx context.Context, op string) error
	OnChunk    func()
	// BeforeCommit runs after the upload is received and before the blob is stored.
	BeforeCommit func(ctx context.Context) error
	// BeforeNextChunk runs before every RetrieveObject chunk except the first.
	BeforeNextChunk func(ctx context.Context) error
}

type fakeBucket struct {
	info    *metadatav1.BucketInfo
	objects map[string]*metadatav1.GetObjectMetaResponse
}

func New() *Upstream {
	return &Upstream{
		Blobs: make(map[string][]byte), Meta: make(map[string]*metadatav1.GetObjectMetaResponse),
		BucketID: uuid.NewString(), buckets: make(map[string]*fakeBucket),
	}
}

// FailMetadata makes the listed Metadata RPCs (all when none are listed) return err.
func (u *Upstream) FailMetadata(err error, ops ...string) {
	u.OnMetadata = func(_ context.Context, op string) error {
		if len(ops) == 0 || slices.Contains(ops, op) {
			return err
		}
		return nil
	}
}

// Seed registers a stored object that Metadata and Storage both know.
func (u *Upstream) Seed(key string, data []byte) {
	u.Lock()
	defer u.Unlock()
	blobID := "seed-" + key
	u.Blobs[blobID] = data
	u.Meta[key] = &metadatav1.GetObjectMetaResponse{BlobId: blobID, ObjectId: uuid.NewString(), VersionId: uuid.NewString(), SizeBytes: int64(len(data))}
}

// Stats returns the number of stored blobs and published versions.
func (u *Upstream) Stats() (blobs, versions int) {
	u.Lock()
	defer u.Unlock()
	versions = len(u.Meta)
	for _, b := range u.buckets {
		versions += len(b.objects)
	}
	return u.StoreCount, versions
}

func (u *Upstream) Register(registrar grpc.ServiceRegistrar) {
	metadatav1.RegisterMetadataServiceServer(registrar, &metadataServer{u: u})
	u.registerUploads(registrar)
	storagev1.RegisterDataStorageServiceServer(registrar, &storageServer{u: u})
}

// Dial serves the fakes over an in-memory listener and returns a client connection to them.
func (u *Upstream) Dial(t *testing.T) *grpc.ClientConn {
	t.Helper()
	listener := bufconn.Listen(1024 * 1024)
	server := grpc.NewServer()
	u.Register(server)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///bufnet", grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) {
		return listener.Dial()
	}), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// ListenTCP serves the fakes on a loopback port, for tests that go through the real app wiring.
func (u *Upstream) ListenTCP(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	u.Register(server)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	return listener.Addr().String()
}

func (u *Upstream) Clients(t *testing.T) (client.MetadataClient, client.StorageClient) {
	t.Helper()
	conn := u.Dial(t)
	return metadataclient.NewClient(metadatav1.NewMetadataServiceClient(conn), MetadataTimeout),
		storageclient.NewClient(storagev1.NewDataStorageServiceClient(conn), RetrieveChunkSize)
}

func (u *Upstream) ObjectService(t *testing.T) service.ObjectService {
	t.Helper()
	logger.SetNopLogger()
	meta, storage := u.Clients(t)
	return objectservice.NewService(meta, storage)
}

type metadataServer struct {
	metadatav1.UnimplementedMetadataServiceServer
	u *Upstream
}

func (s *metadataServer) hook(ctx context.Context, op string) error {
	if s.u.OnMetadata == nil {
		return nil
	}
	return s.u.OnMetadata(ctx, op)
}

func (s *metadataServer) HeadBucket(ctx context.Context, req *metadatav1.HeadBucketRequest) (*metadatav1.HeadBucketResponse, error) {
	if err := s.hook(ctx, OpHeadBucket); err != nil {
		return nil, err
	}
	s.u.Lock()
	defer s.u.Unlock()
	bucket := s.u.bucket(req.GetBucketName())
	if bucket == nil {
		return &metadatav1.HeadBucketResponse{}, nil
	}
	return &metadatav1.HeadBucketResponse{Exists: true, BucketId: bucket.info.GetBucketId(), OwnerId: bucket.info.GetOwnerId()}, nil
}

// bucket resolves the test fixture and any buckets created through the fake RPC.
func (u *Upstream) bucket(name string) *fakeBucket {
	if name == Bucket && u.BucketID != "" {
		return &fakeBucket{
			info:    &metadatav1.BucketInfo{BucketId: u.BucketID, Name: Bucket, OwnerId: u.OwnerID},
			objects: u.Meta,
		}
	}
	return u.buckets[name]
}

func (s *metadataServer) CreateBucket(ctx context.Context, req *metadatav1.CreateBucketRequest) (*metadatav1.CreateBucketResponse, error) {
	if err := s.hook(ctx, OpCreateBucket); err != nil {
		return nil, err
	}
	s.u.Lock()
	defer s.u.Unlock()
	if s.u.bucket(req.GetName()) != nil {
		return nil, status.Error(codes.AlreadyExists, "bucket exists")
	}
	info := &metadatav1.BucketInfo{
		BucketId: uuid.NewString(), Name: req.GetName(), OwnerId: req.GetOwnerId(), CreatedAt: time.Now().UnixMilli(),
	}
	s.u.buckets[info.Name] = &fakeBucket{info: info, objects: make(map[string]*metadatav1.GetObjectMetaResponse)}
	return &metadatav1.CreateBucketResponse{BucketId: info.BucketId, CreatedAt: info.CreatedAt}, nil
}

func (s *metadataServer) ListBuckets(ctx context.Context, req *metadatav1.ListBucketsRequest) (*metadatav1.ListBucketsResponse, error) {
	if err := s.hook(ctx, OpListBuckets); err != nil {
		return nil, err
	}
	s.u.Lock()
	defer s.u.Unlock()
	out := &metadatav1.ListBucketsResponse{}
	for _, b := range s.u.buckets {
		if b.info.GetOwnerId() == req.GetOwnerId() {
			out.Buckets = append(out.Buckets, b.info)
		}
	}
	if b := s.u.bucket(Bucket); b != nil && s.u.BucketID != "" && b.info.GetOwnerId() == req.GetOwnerId() {
		out.Buckets = append(out.Buckets, b.info)
	}
	return out, nil
}

func (s *metadataServer) DeleteOwnedBucket(ctx context.Context, req *metadatav1.DeleteBucketRequest) (*metadatav1.DeleteBucketResponse, error) {
	if err := s.hook(ctx, OpDeleteOwnedBucket); err != nil {
		return nil, err
	}
	s.u.Lock()
	defer s.u.Unlock()
	b := s.u.bucket(req.GetBucketName())
	if b == nil || b.info.GetBucketId() != req.GetBucketId() {
		return nil, status.Error(codes.NotFound, "bucket generation not found")
	}
	if b.info.GetOwnerId() != req.GetOwnerId() {
		return nil, status.Error(codes.PermissionDenied, "bucket owner mismatch")
	}
	if len(b.objects) != 0 {
		return nil, status.Error(codes.FailedPrecondition, "bucket not empty")
	}
	if req.GetBucketName() == Bucket {
		s.u.BucketID = ""
	}
	delete(s.u.buckets, req.GetBucketName())
	return &metadatav1.DeleteBucketResponse{Success: true}, nil
}

func (s *metadataServer) ListObjects(ctx context.Context, req *metadatav1.ListObjectsRequest) (*metadatav1.ListObjectsResponse, error) {
	if s.u.ListPage == nil {
		return nil, status.Error(codes.Unimplemented, "listing not configured")
	}
	return s.u.ListPage(req)
}

func (s *metadataServer) CreateOwnedObjectVersion(ctx context.Context, req *metadatav1.CreateObjectVersionRequest) (*metadatav1.CreateObjectVersionResponse, error) {
	if err := s.hook(ctx, OpCreateObjectVersion); err != nil {
		return nil, err
	}
	s.u.Lock()
	defer s.u.Unlock()
	b := s.u.bucket(req.GetBucketName())
	if b == nil || req.GetBucketId() != "" && b.info.GetBucketId() != req.GetBucketId() {
		return nil, status.Error(codes.NotFound, "bucket generation not found")
	}
	if _, ok := s.u.Blobs[req.GetBlobId()]; !ok {
		return nil, status.Error(codes.FailedPrecondition, "metadata published before blob commit")
	}
	b.objects[req.GetKey()] = &metadatav1.GetObjectMetaResponse{
		BlobId:      req.GetBlobId(),
		VersionId:   "version-1",
		SizeBytes:   req.GetSizeBytes(),
		Etag:        req.GetEtag(),
		ContentType: req.GetContentType(),
	}
	return &metadatav1.CreateObjectVersionResponse{VersionId: "version-1"}, nil
}

func (s *metadataServer) GetObjectMeta(ctx context.Context, req *metadatav1.GetObjectMetaRequest) (*metadatav1.GetObjectMetaResponse, error) {
	if err := s.hook(ctx, OpGetObjectMeta); err != nil {
		return nil, err
	}
	s.u.Lock()
	defer s.u.Unlock()
	b := s.u.bucket(req.GetBucketName())
	if b == nil || b.objects[req.GetKey()] == nil || (req.VersionId != "" && b.objects[req.Key].VersionId != req.VersionId) {
		return nil, status.Error(codes.NotFound, "object not found")
	}
	return b.objects[req.GetKey()], nil
}

type storageServer struct {
	storagev1.UnimplementedDataStorageServiceServer
	u *Upstream
}

func (s *storageServer) StoreObject(stream storagev1.DataStorageService_StoreObjectServer) error {
	first, err := stream.Recv()
	if err != nil {
		return err
	}
	if first.GetHeader() == nil {
		return status.Error(codes.InvalidArgument, "missing header")
	}
	if s.u.FailStore != nil {
		return s.u.FailStore
	}
	var content bytes.Buffer
	for {
		message, err := stream.Recv()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		content.Write(message.GetChunk().GetData())
		if s.u.OnChunk != nil {
			s.u.OnChunk()
		}
	}
	if first.GetHeader().Size != nil && *first.GetHeader().Size != int64(content.Len()) {
		return status.Error(codes.InvalidArgument, "size mismatch")
	}
	if s.u.BeforeCommit != nil {
		if err := s.u.BeforeCommit(stream.Context()); err != nil {
			return err
		}
	}
	s.u.Lock()
	s.u.StoreCount++
	blobID := first.GetHeader().GetBlobId()
	if blobID == "" {
		blobID = fmt.Sprintf("blob-%d", s.u.StoreCount)
	}
	s.u.Blobs[blobID] = bytes.Clone(content.Bytes())
	s.u.Unlock()
	return stream.SendAndClose(&storagev1.StoreObjectResponse{BlobId: blobID, ChecksumMd5: fmt.Sprintf("%x", md5.Sum(content.Bytes()))})
}

func (s *storageServer) RetrieveObject(req *storagev1.RetrieveObjectRequest, stream storagev1.DataStorageService_RetrieveObjectServer) error {
	s.u.Lock()
	data, ok := s.u.Blobs[req.GetBlobId()]
	s.u.Unlock()
	if !ok {
		return status.Error(codes.NotFound, "blob not found")
	}
	totalSize := int64(len(data))
	start := min(max(req.GetOffset(), 0), totalSize)
	data = data[start:]
	if length := req.GetLength(); length > 0 && length < int64(len(data)) {
		data = data[:length]
	}
	for offset := 0; offset < len(data); offset += RetrieveChunkSize {
		if offset > 0 && s.u.BeforeNextChunk != nil {
			if err := s.u.BeforeNextChunk(stream.Context()); err != nil {
				return err
			}
		}
		end := min(offset+RetrieveChunkSize, len(data))
		response := &storagev1.RetrieveObjectResponse{Data: data[offset:end]}
		if offset == 0 {
			response.TotalSize = totalSize
		}
		if err := stream.Send(response); err != nil {
			return err
		}
	}
	return s.u.FailRetrieve
}

func (s *metadataServer) ResolveObjectAccess(ctx context.Context, req *metadatav1.ResolveObjectAccessRequest) (*metadatav1.ResolveObjectAccessResponse, error) {
	if err := s.hook(ctx, "ResolveObjectAccess"); err != nil {
		return nil, err
	}
	s.u.Lock()
	defer s.u.Unlock()
	b := s.u.bucket(req.BucketName)
	if req.ObjectId != "" {
		for _, o := range s.u.Meta {
			if o.ObjectId == req.ObjectId {
				return &metadatav1.ResolveObjectAccessResponse{BucketId: s.u.BucketID, OwnerId: s.u.OwnerID, ObjectId: o.ObjectId, VersionId: o.VersionId}, nil
			}
		}
		return nil, status.Error(codes.NotFound, "unknown object")
	}
	if b == nil {
		return nil, status.Error(codes.NotFound, "unknown bucket")
	}
	o := b.objects[req.Key]
	return &metadatav1.ResolveObjectAccessResponse{BucketId: b.info.BucketId, OwnerId: b.info.OwnerId, ObjectId: o.GetObjectId(), VersionId: o.GetVersionId()}, nil
}
