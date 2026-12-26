package httpapi_test

import (
	"context"
	"crypto/sha256"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alesplll/grask/services/gateway/internal/handler/httpapi"
	"github.com/alesplll/grask/services/gateway/internal/sigv4"
	"github.com/alesplll/grask/services/gateway/internal/testkit"
	meta "github.com/alesplll/grask/shared/pkg/go/metadata/v1"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestBucketLifecycle(t *testing.T) {
	u := testkit.New()
	owner := sigv4.Key{ID: "owner", Secret: strings.Repeat("x", 32), User: uuid.NewString()}
	admin := sigv4.Key{ID: "admin", Secret: strings.Repeat("y", 32), User: uuid.NewString(), Admin: true}
	h := httpapi.NewGateway(nil, meta.NewMetadataServiceClient(u.Dial(t)), sigv4.Keys{owner.ID: owner, admin.ID: admin}, nil, nil, nil, 1, time.Second)
	request := func(method, path string, key sigv4.Key) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, nil)
		require.NoError(t, key.Sign(r, sigv4.EmptyHash, time.Now()))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec
	}
	list := func(key sigv4.Key, names ...string) {
		t.Helper()
		rec := request(http.MethodGet, "/?x-id=ListBuckets", key)
		require.Equal(t, 200, rec.Code, rec.Body.String())
		require.Equal(t, "application/xml", rec.Header().Get("Content-Type"))
		var out struct {
			XMLName xml.Name `xml:"http://s3.amazonaws.com/doc/2006-03-01/ ListAllMyBucketsResult"`
			OwnerID string   `xml:"Owner>ID"`
			Buckets []struct {
				Name, CreationDate string
			} `xml:"Buckets>Bucket"`
		}
		require.NoError(t, xml.Unmarshal(rec.Body.Bytes(), &out))
		require.Equal(t, key.User, out.OwnerID)
		require.Len(t, out.Buckets, len(names))
		var got []string
		for _, bucket := range out.Buckets {
			_, err := time.Parse(time.RFC3339, bucket.CreationDate)
			require.NoError(t, err)
			got = append(got, bucket.Name)
		}
		require.ElementsMatch(t, names, got)
	}
	problem := func(rec *httptest.ResponseRecorder, code int, name string) {
		t.Helper()
		require.Equal(t, code, rec.Code, rec.Body.String())
		require.Equal(t, name, rec.Header().Get("X-Error-Code"))
	}

	list(owner)
	const bucket = "/owner.bucket"
	rec := request(http.MethodPut, bucket+"?x-id=CreateBucket", owner)
	require.Equal(t, 200, rec.Code, rec.Body.String())
	require.Equal(t, bucket, rec.Header().Get("Location"))
	require.Equal(t, 200, request(http.MethodPut, "/other-bucket", admin).Code)
	problem(request(http.MethodPut, bucket, admin), 409, "BucketAlreadyExists")
	problem(request(http.MethodPut, bucket, owner), 409, "BucketAlreadyOwnedByYou")
	list(owner, "owner.bucket")
	list(admin, "other-bucket")

	rec = request(http.MethodHead, bucket+"/", owner)
	require.Equal(t, 200, rec.Code)
	require.Equal(t, sigv4.Region, rec.Header().Get("X-Amz-Bucket-Region"))
	require.Empty(t, rec.Body.String())
	rec = request(http.MethodHead, bucket, admin)
	problem(rec, 403, "AccessDenied")
	require.Empty(t, rec.Body.String())
	problem(request(http.MethodDelete, bucket, admin), 403, "AccessDenied")

	rec = request(http.MethodDelete, bucket, owner)
	require.Equal(t, 204, rec.Code, rec.Body.String())
	require.Empty(t, rec.Body.String())
	list(owner)
	rec = request(http.MethodHead, bucket, owner)
	problem(rec, 404, "NoSuchBucket")
	require.Empty(t, rec.Body.String())
	problem(request(http.MethodDelete, bucket, owner), 404, "NoSuchBucket")

	u.Lock()
	u.OwnerID = owner.User
	u.Unlock()
	u.Seed("file", []byte("stored"))
	problem(request(http.MethodDelete, "/"+testkit.Bucket, owner), 409, "BucketNotEmpty")
}

func TestBucketRequestBoundaries(t *testing.T) {
	owner := sigv4.Key{ID: "owner", Secret: strings.Repeat("x", 32), User: uuid.NewString()}
	unbound := sigv4.Key{ID: "admin", Secret: strings.Repeat("y", 32), Admin: true}
	u := testkit.New()
	u.OnMetadata = func(_ context.Context, op string) error {
		t.Errorf("unexpected RPC %s", op)
		return status.Error(codes.Internal, "unexpected call")
	}
	h := httpapi.NewGateway(nil, meta.NewMetadataServiceClient(u.Dial(t)), sigv4.Keys{owner.ID: owner, unbound.ID: unbound}, nil, nil, nil, 1, time.Second)
	for _, tc := range []struct {
		name, method, path, body, header string
		anonymous, unbound               bool
		status                           int
		problem                          string
	}{
		{name: "anonymous", method: "GET", path: "/", anonymous: true, status: 403, problem: "AccessDenied"},
		{name: "admin without user", method: "PUT", path: "/name", unbound: true, status: 403, problem: "AccessDenied"},
		{name: "unsupported operation", method: "PUT", path: "/name?versioning", status: 400, problem: "InvalidArgument"},
		{name: "duplicate operation ID", method: "HEAD", path: "/name?x-id=HeadBucket&x-id=DeleteBucket", status: 400, problem: "InvalidArgument"},
		{name: "unsupported listing filter", method: "GET", path: "/?prefix=foo", status: 400, problem: "InvalidArgument"},
		{name: "unsupported ACL", method: "PUT", path: "/name", header: "X-Amz-Acl", status: 501, problem: "NotImplemented"},
		{name: "unsupported checksum mode", method: "HEAD", path: "/name", header: "X-Amz-Checksum-Mode", status: 501, problem: "NotImplemented"},
		{name: "unsupported create payload", method: "PUT", path: "/name", body: "<CreateBucketConfiguration/>", status: 400, problem: "InvalidRequest"},
		{name: "invalid bucket name", method: "PUT", path: "/xn--example", status: 400, problem: "InvalidBucketName"},
		{name: "reserved route", method: "PUT", path: "/objects", status: 400, problem: "InvalidBucketName"},
		{name: "legacy listing", method: "GET", path: "/name", status: 501, problem: "NotImplemented"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			if tc.header != "" {
				r.Header.Set(tc.header, "test")
			}
			if !tc.anonymous {
				key := owner
				if tc.unbound {
					key = unbound
				}
				digest := fmt.Sprintf("%x", sha256.Sum256([]byte(tc.body)))
				require.NoError(t, key.Sign(r, digest, time.Now()))
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			require.Equal(t, tc.status, rec.Code, rec.Body.String())
			require.Equal(t, tc.problem, rec.Header().Get("X-Error-Code"))
			id := rec.Header().Get("X-Amz-Request-Id")
			require.NotEmpty(t, id)
			if tc.method == http.MethodHead {
				require.Empty(t, rec.Body.String())
			} else {
				require.Contains(t, rec.Body.String(), "<RequestId>"+id+"</RequestId>")
				require.Contains(t, rec.Body.String(), "<Code>"+tc.problem+"</Code>")
			}
		})
	}
}
