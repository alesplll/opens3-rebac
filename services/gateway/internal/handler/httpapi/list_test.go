package httpapi_test

import (
	"encoding/xml"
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
)

func listRequest(t *testing.T, h http.Handler, k sigv4.Key, path string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, path, nil)
	require.NoError(t, k.Sign(r, sigv4.EmptyHash, time.Now()))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

func TestListObjectsV2Owner(t *testing.T) {
	u := testkit.New()
	owner := sigv4.Key{ID: "owner", Secret: strings.Repeat("x", 32), User: uuid.NewString()}
	other := sigv4.Key{ID: "other", Secret: strings.Repeat("y", 32), User: uuid.NewString(), Admin: true}
	id := uuid.NewString()
	u.BucketID, u.OwnerID = id, owner.User
	const last = "фото/1 +&"
	u.ListPage = func(req *meta.ListObjectsRequest) (*meta.ListObjectsResponse, error) {
		if req.BucketId != id || req.OwnerId != owner.User || req.BucketName != testkit.Bucket || req.Prefix != "фото/" || req.MaxKeys != 1 {
			t.Errorf("wrong list scope: %v", req)
		}
		if req.ContinuationToken != "" {
			if req.ContinuationToken != last {
				t.Errorf("wrong cursor: %q", req.ContinuationToken)
			}
			return &meta.ListObjectsResponse{BucketId: id}, nil
		}
		return &meta.ListObjectsResponse{BucketId: id, IsTruncated: true, NextContinuationToken: last, Objects: []*meta.ObjectInfo{{Key: last, Etag: "abc", SizeBytes: 42, LastModified: 123}}}, nil
	}
	h := httpapi.NewGateway(nil, meta.NewMetadataServiceClient(u.Dial(t)), sigv4.Keys{owner.ID: owner, other.ID: other}, nil, nil, nil, 1, time.Second)
	const path = "/fixture/?list-type=2&max-keys=1&prefix=фото/&encoding-type=url"
	rec := listRequest(t, h, owner, path)
	require.Equal(t, 200, rec.Code, rec.Body.String())
	var page struct {
		XMLName  xml.Name `xml:"http://s3.amazonaws.com/doc/2006-03-01/ ListBucketResult"`
		Contents []struct {
			Key, ETag, LastModified string
			Size                    int64
		}
		NextContinuationToken string
		IsTruncated           bool
		KeyCount              int
	}
	require.NoError(t, xml.Unmarshal(rec.Body.Bytes(), &page))
	require.True(t, page.IsTruncated)
	require.Equal(t, 1, page.KeyCount)
	require.Len(t, page.Contents, 1)
	item := page.Contents[0]
	require.Equal(t, "%D1%84%D0%BE%D1%82%D0%BE%2F1%20%2B%26", item.Key)
	require.Equal(t, `"abc"`, item.ETag)
	require.Equal(t, int64(42), item.Size)
	require.Equal(t, "1970-01-01T00:00:00.123Z", item.LastModified)
	require.NotEmpty(t, page.NextContinuationToken)
	next := path + "&continuation-token=" + page.NextContinuationToken
	rec = listRequest(t, h, owner, next)
	require.Equal(t, 200, rec.Code)
	require.Contains(t, rec.Body.String(), "<KeyCount>0</KeyCount>")
	require.Equal(t, 403, listRequest(t, h, other, path).Code)
	require.Equal(t, 400, listRequest(t, h, owner, next+"x").Code)
	require.Equal(t, 400, listRequest(t, h, owner, next+"%0A").Code)
	require.Equal(t, 400, listRequest(t, h, owner, strings.Replace(next, "фото", "other", 1)).Code)
	u.Lock()
	u.BucketID = uuid.NewString()
	u.Unlock()
	require.Equal(t, 400, listRequest(t, h, owner, next).Code)
}

func TestListObjectsV2Boundaries(t *testing.T) {
	for _, tc := range []struct {
		name, path string
		want       int
	}{
		{"zero", "/fixture?list-type=2&max-keys=0", 200},
		{"unknown generation in legacy response", "/fixture?list-type=2", 502},
		{"missing", "/missing?list-type=2", 404},
		{"duplicate", "/fixture?list-type=2&prefix=a&prefix=b", 400},
		{"negative", "/fixture?list-type=2&max-keys=-1", 400},
		{"too large", "/fixture?list-type=2&max-keys=1001", 400},
		{"unsupported delimiter", "/fixture?list-type=2&delimiter=/", 400},
		{"object path", "/fixture/file?list-type=2", 400},
		{"malformed token", "/fixture?list-type=2&continuation-token=bad", 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := testkit.New()
			u.BucketID, u.OwnerID = uuid.NewString(), uuid.NewString()
			key := sigv4.Key{ID: "owner", Secret: strings.Repeat("x", 32), User: u.OwnerID}
			u.ListPage = func(*meta.ListObjectsRequest) (*meta.ListObjectsResponse, error) {
				return &meta.ListObjectsResponse{}, nil
			}
			h := httpapi.NewGateway(nil, meta.NewMetadataServiceClient(u.Dial(t)), sigv4.Keys{key.ID: key}, nil, nil, nil, 1, time.Second)
			rec := listRequest(t, h, key, tc.path)
			require.Equal(t, tc.want, rec.Code, rec.Body.String())
		})
	}
}
