package httpapi

import (
	"context"
	"encoding/xml"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/alesplll/grask/services/gateway/internal/sigv4"
	meta "github.com/alesplll/grask/shared/pkg/go/metadata/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func bucketPath(path string) (string, bool) {
	if path == "/" {
		return "", true
	}
	name, ok := strings.CutPrefix(path, "/")
	name = strings.TrimSuffix(name, "/")
	return name, ok && name != "" && !strings.ContainsRune(name, '/')
}

var (
	bucketNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	dottedIPPattern   = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$`)
)

func validBucketName(name string) bool {
	if !bucketNamePattern.MatchString(name) || strings.Contains(name, "..") || dottedIPPattern.MatchString(name) {
		return false
	}
	for _, prefix := range []string{"xn--", "sthree-", "amzn-s3-demo-"} {
		if strings.HasPrefix(name, prefix) {
			return false
		}
	}
	for _, suffix := range []string{"-s3alias", "--ol-s3", ".mrap", "--x-s3", "--table-s3", "-an"} {
		if strings.HasSuffix(name, suffix) {
			return false
		}
	}
	return true
}

// These names collide with Gateway endpoints or the legacy object route.
func reservedBucketRoute(name string) bool {
	switch name {
	case "healthz", "readyz", "swagger", "objects", "_grask":
		return true
	default:
		return false
	}
}

func (g *Gateway) bucketRequest(w http.ResponseWriter, r *http.Request, user, bucket string) {
	if !validID(user) {
		fail(w, r, 403, "AccessDenied")
		return
	}
	q := r.URL.Query()
	if len(q["x-id"]) > 1 {
		fail(w, r, 400, "InvalidArgument")
		return
	}
	q.Del("x-id")
	if len(q) != 0 {
		fail(w, r, 400, "InvalidArgument")
		return
	}
	if !emptyPayload(r) {
		fail(w, r, 400, "InvalidRequest")
		return
	}
	if len(r.Header.Values("X-Amz-Checksum-Mode")) != 0 {
		fail(w, r, 501, "NotImplemented")
		return
	}
	if bucket == "" {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			fail(w, r, 405, "MethodNotAllowed")
			return
		}
		g.listBuckets(w, r, user)
		return
	}
	if reservedBucketRoute(bucket) || !validBucketName(bucket) {
		fail(w, r, 400, "InvalidBucketName")
		return
	}
	switch r.Method {
	case http.MethodPut:
		g.createBucket(w, r, user, bucket)
	case http.MethodHead:
		g.headBucket(w, r, user, bucket)
	case http.MethodDelete:
		g.deleteBucket(w, r, user, bucket)
	case http.MethodGet:
		// GET /{bucket} without list-type=2 requests ListObjects V1.
		fail(w, r, 501, "NotImplemented")
	default:
		w.Header().Set("Allow", "GET, HEAD, PUT, DELETE")
		fail(w, r, 405, "MethodNotAllowed")
	}
}

// CreateBucket godoc
// @Summary Create a bucket owned by the SigV4 user
// @Description Accepts an empty body in us-east-1.
// @Tags buckets
// @Param bucket path string true "Bucket name"
// @Success 200
// @Header 200 {string} Location "Bucket path"
// @Failure 400 {string} string "InvalidBucketName or InvalidRequest"
// @Failure 403 {string} string "AccessDenied"
// @Failure 409 {string} string "BucketAlreadyExists or BucketAlreadyOwnedByYou"
// @Router /{bucket} [put]
func (g *Gateway) createBucket(w http.ResponseWriter, r *http.Request, user, name string) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	out, err := g.catalog.CreateBucket(ctx, &meta.CreateBucketRequest{Name: name, OwnerId: user})
	if status.Code(err) == codes.AlreadyExists {
		problem := "BucketAlreadyExists"
		current, err := g.catalog.HeadBucket(ctx, &meta.HeadBucketRequest{BucketName: name})
		if err == nil && current.GetExists() && current.GetOwnerId() == user {
			problem = "BucketAlreadyOwnedByYou"
		}
		fail(w, r, 409, problem)
		return
	}
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	if !validID(out.GetBucketId()) {
		fail(w, r, 502, "InternalError")
		return
	}
	w.Header().Set("Location", "/"+name)
	w.WriteHeader(http.StatusOK)
}

func (g *Gateway) ownedBucket(ctx context.Context, w http.ResponseWriter, r *http.Request, user, name string) (string, bool) {
	bucket, err := g.catalog.HeadBucket(ctx, &meta.HeadBucketRequest{BucketName: name})
	if err != nil {
		writeServiceError(w, r, err)
		return "", false
	}
	if !bucket.GetExists() {
		fail(w, r, 404, "NoSuchBucket")
		return "", false
	}
	if bucket.GetOwnerId() != user {
		fail(w, r, 403, "AccessDenied")
		return "", false
	}
	if !validID(bucket.GetBucketId()) {
		fail(w, r, 502, "InternalError")
		return "", false
	}
	return bucket.GetBucketId(), true
}

// HeadBucket godoc
// @Summary Check for a bucket owned by the SigV4 user
// @Tags buckets
// @Param bucket path string true "Bucket name"
// @Success 200
// @Header 200 {string} x-amz-bucket-region "Bucket region"
// @Failure 400
// @Failure 403
// @Failure 404
// @Router /{bucket} [head]
func (g *Gateway) headBucket(w http.ResponseWriter, r *http.Request, user, name string) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	if _, ok := g.ownedBucket(ctx, w, r, user, name); !ok {
		return
	}
	w.Header().Set("X-Amz-Bucket-Region", sigv4.Region)
	w.WriteHeader(http.StatusOK)
}

// DeleteBucket godoc
// @Summary Delete an empty bucket owned by the SigV4 user
// @Tags buckets
// @Produce xml
// @Param bucket path string true "Bucket name"
// @Success 204
// @Failure 400 {string} string "InvalidBucketName or InvalidRequest"
// @Failure 403 {string} string "AccessDenied"
// @Failure 404 {string} string "NoSuchBucket"
// @Failure 409 {string} string "BucketNotEmpty"
// @Router /{bucket} [delete]
func (g *Gateway) deleteBucket(w http.ResponseWriter, r *http.Request, user, name string) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	id, ok := g.ownedBucket(ctx, w, r, user, name)
	if !ok {
		return
	}
	out, err := g.catalog.DeleteOwnedBucket(ctx, &meta.DeleteBucketRequest{BucketName: name, OwnerId: user, BucketId: id})
	switch status.Code(err) {
	case codes.FailedPrecondition:
		fail(w, r, 409, "BucketNotEmpty")
	case codes.PermissionDenied:
		fail(w, r, 403, "AccessDenied")
	case codes.OK:
		if !out.GetSuccess() {
			fail(w, r, 502, "InternalError")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		writeServiceError(w, r, err)
	}
}

type listedBucket struct {
	Name         string
	CreationDate string
}

type listBucketsResult struct {
	XMLName xml.Name       `xml:"http://s3.amazonaws.com/doc/2006-03-01/ ListAllMyBucketsResult"`
	OwnerID string         `xml:"Owner>ID"`
	Buckets []listedBucket `xml:"Buckets>Bucket"`
}

// ListBuckets godoc
// @Summary List buckets owned by the SigV4 user
// @Tags buckets
// @Produce xml
// @Success 200 {string} string "ListAllMyBucketsResult XML"
// @Failure 400 {string} string "InvalidArgument"
// @Failure 403 {string} string "AccessDenied"
// @Router / [get]
func (g *Gateway) listBuckets(w http.ResponseWriter, r *http.Request, user string) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	buckets, err := g.catalog.ListBuckets(ctx, &meta.ListBucketsRequest{OwnerId: user})
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	out := listBucketsResult{OwnerID: user}
	for _, bucket := range buckets.GetBuckets() {
		if bucket.GetOwnerId() != user || !validID(bucket.GetBucketId()) || bucket.GetName() == "" {
			fail(w, r, 502, "InternalError")
			return
		}
		out.Buckets = append(out.Buckets, listedBucket{
			Name:         bucket.GetName(),
			CreationDate: time.UnixMilli(bucket.GetCreatedAt()).UTC().Format("2006-01-02T15:04:05.000Z"),
		})
	}
	w.Header().Set("Content-Type", "application/xml")
	_ = xml.NewEncoder(w).Encode(out)
}
