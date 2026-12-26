package httpapi_test

import (
	"context"
	"crypto/sha256"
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
)

func TestGatewayBoundaries(t *testing.T) {
	for _, tt := range []struct {
		name, method, path, body              string
		unsigned, reader, chunked, copySource bool
		status                                int
		problem                               string
	}{
		{name: "anonymous", method: "GET", unsigned: true, status: 403, problem: "AccessDenied"},
		{name: "reader create", method: "PUT", reader: true, status: 403, problem: "AccessDenied"},
		{name: "reader delete", method: "DELETE", reader: true, status: 403, problem: "AccessDenied"},
		{name: "reader grant", method: "PUT", path: "/_grask/grants/" + uuid.NewString() + "/" + uuid.NewString(), reader: true, status: 403, problem: "AccessDenied"},
		{name: "reader revoke", method: "DELETE", path: "/_grask/grants/" + uuid.NewString() + "/" + uuid.NewString(), reader: true, status: 403, problem: "AccessDenied"},
		{name: "invalid admin resource", method: "PUT", path: "/_grask/grants/*", status: 400, problem: "InvalidRequest"},
		{name: "exact limit", method: "PUT", body: "abcd", status: 200},
		{name: "known length", method: "PUT", body: "abcde", status: 413, problem: "EntityTooLarge"},
		{name: "chunked", method: "PUT", body: "abcde", chunked: true, status: 413, problem: "EntityTooLarge"},
		{name: "copy is not empty PUT", method: "PUT", copySource: true, status: 501, problem: "NotImplemented"},
		{name: "live", method: "GET", path: "/healthz", unsigned: true, status: 200},
		{name: "dependency down", method: "GET", path: "/readyz", unsigned: true, status: 503, problem: "ServiceUnavailable"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			upstream := testkit.New()
			upstream.OwnerID = uuid.NewString()
			user := upstream.OwnerID
			if tt.reader {
				user = uuid.NewString()
			}
			key := sigv4.Key{User: user, ID: "test", Secret: strings.Repeat("x", 32), Admin: !tt.reader}
			handler := httpapi.NewGateway(upstream.ObjectService(t), meta.NewMetadataServiceClient(upstream.Dial(t)), sigv4.Keys{key.ID: key}, nil, nil, func(context.Context) bool { return false }, 4, time.Second)
			path := tt.path
			if path == "" {
				path = "/" + testkit.Bucket + "/file"
			}
			req := httptest.NewRequest(tt.method, path, strings.NewReader(tt.body))
			if tt.chunked {
				req.ContentLength = -1
			}
			if tt.copySource {
				req.Header.Set("X-Amz-Copy-Source", "/source/key")
			}
			if !tt.unsigned {
				require.NoError(t, key.Sign(req, fmt.Sprintf("%x", sha256.Sum256([]byte(tt.body))), time.Now()))
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			require.Equal(t, tt.status, rec.Code, rec.Body.String())
			require.Equal(t, tt.problem, rec.Header().Get("X-Error-Code"))
			id := rec.Header().Get("X-Amz-Request-Id")
			require.NotEmpty(t, id)
			if tt.problem != "" {
				require.Contains(t, rec.Body.String(), "<RequestId>"+id+"</RequestId>")
				upstream.Lock()
				defer upstream.Unlock()
				require.Empty(t, upstream.Blobs)
			}
		})
	}
}

func TestGatewayWithoutCredentials(t *testing.T) {
	handler := httpapi.NewGateway(nil, nil, nil, nil, nil, func(context.Context) bool { return true }, 4, time.Second)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	require.Equal(t, 503, rec.Code)
}
