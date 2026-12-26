package app

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alesplll/grask/services/gateway/internal/sigv4"
	"github.com/alesplll/grask/services/gateway/internal/testkit"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestSignedUploadTransaction(t *testing.T) {
	for _, tt := range []struct {
		name                             string
		setup                            testkit.UploadState
		chunked, storeFails              bool
		md5                              string
		status                           int
		problem                          string
		checks, commits, refunds, stores int
		bytes, objects                   int64
	}{
		{name: "success", status: 200, checks: 1, commits: 1, stores: 1, bytes: 4, objects: 1, md5: "jXd/OF09/siBXSD3SWAm3A=="},
		{name: "lost commit response", setup: testkit.UploadState{LoseResponses: 1}, status: 200, checks: 1, commits: 2, stores: 1, bytes: 4, objects: 1},
		{name: "abort observes prior commit", setup: testkit.UploadState{LoseResponses: 2}, status: 200, checks: 1, commits: 2, stores: 1, bytes: 4, objects: 1},
		{name: "unknown result retains reservation", setup: testkit.UploadState{LoseResponses: 2, FailAbort: true}, status: 503, problem: "ServiceUnavailable", checks: 1, commits: 2, stores: 1, bytes: 4, objects: 1},
		{name: "catalog rejected", setup: testkit.UploadState{FailPublish: true}, status: 502, problem: "InternalError", checks: 1, commits: 1, stores: 1, refunds: 1},
		{name: "storage failed", storeFails: true, status: 503, problem: "ServiceUnavailable", checks: 1, refunds: 1},
		{name: "unavailable quota", setup: testkit.UploadState{FailQuota: true}, status: 503, problem: "ServiceUnavailable", checks: 1},
		{name: "denied", setup: testkit.UploadState{DenyAfter: 1}, status: 507, problem: "QuotaExceeded", checks: 1},
		{name: "chunked", chunked: true, status: 200, checks: 2, commits: 1, stores: 1, bytes: 4, objects: 1},
		{name: "chunk denied", chunked: true, setup: testkit.UploadState{DenyAfter: 2}, status: 507, problem: "QuotaExceeded", checks: 2, refunds: 1},
		{name: "bad checksum", md5: "1B2M2Y8AsgTpgAmY7PhCfg==", status: 400, problem: "BadDigest", checks: 1, refunds: 1},
		{name: "invalid checksum", md5: "invalid", status: 400, problem: "InvalidDigest"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			u := testkit.New()
			u.OwnerID = uuid.NewString()
			u.Upload = tt.setup
			if tt.storeFails {
				u.FailStore = status.Error(codes.Unavailable, "offline")
			}
			addr := u.ListenTCP(t)
			k := sigv4.Key{ID: "owner", Secret: strings.Repeat("x", 32), User: u.OwnerID}
			keys, err := json.Marshal([]sigv4.Key{k})
			require.NoError(t, err)
			a := newTestApp(t, map[string]string{"GATEWAY_KEYS": string(keys), "METADATA_GRPC_ADDR": addr, "STORAGE_GRPC_ADDR": addr, "QUOTA_GRPC_ADDR": addr})
			req := httptest.NewRequest("PUT", "/fixture/file", strings.NewReader("data"))
			if tt.chunked {
				req.ContentLength = -1
			}
			if tt.md5 != "" {
				req.Header.Set("Content-MD5", tt.md5)
			}
			require.NoError(t, k.Sign(req, fmt.Sprintf("%x", sha256.Sum256([]byte("data"))), time.Now()))
			rec := httptest.NewRecorder()
			a.httpServer.Handler.ServeHTTP(rec, req)
			require.Equal(t, tt.status, rec.Code, rec.Body.String())
			require.Equal(t, tt.problem, rec.Header().Get("X-Error-Code"))
			u.Lock()
			defer u.Unlock()
			state := u.Upload
			if state.OperationID != "" {
				require.Equal(t, state.OperationID, rec.Header().Get("X-Grask-Operation-Id"))
			}
			require.Equal(t, tt.stores, u.StoreCount)
			require.Equal(t, tt.checks, state.Checks)
			require.Equal(t, tt.commits, state.Commits)
			require.Equal(t, tt.refunds, state.Refunds)
			require.Equal(t, tt.bytes, state.Usage)
			require.Equal(t, tt.objects, state.Objects)
			if state.Subject != "" {
				require.Equal(t, "user:"+u.OwnerID, state.Subject)
				require.Equal(t, "bucket:"+u.BucketID, state.Bucket)
			}
		})
	}
}
