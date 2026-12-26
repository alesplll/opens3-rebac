package httpapi_test

import (
	"context"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alesplll/grask/services/gateway/internal/handler/httpapi"
	"github.com/alesplll/grask/services/gateway/internal/model"
	objectservice "github.com/alesplll/grask/services/gateway/internal/service/object"
	"github.com/alesplll/grask/services/gateway/pkg/mocks"
	"github.com/gojuno/minimock/v3"
	"github.com/stretchr/testify/require"
)

func TestConditionalReadUsesSelectedBlob(t *testing.T) {
	const version = "99c484b2-ec2e-4390-9899-4c98f77367a4"
	for _, tt := range []struct {
		name, method, match, none string
		status                    int
		body                      bool
	}{
		{"cached", "GET", "", "\"tag\"", 304, false},
		{"failed", "GET", "\"old\"", "", 412, false},
		{"metadata only", "HEAD", "\"tag\"", "", 200, false},
		{"selected", "GET", "\"tag\"", "", 200, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			mc := minimock.NewController(t)
			meta, storage := mocks.NewMetadataClientMock(mc), mocks.NewStorageClientMock(mc)
			req := httptest.NewRequest(tt.method, "/objects/b/key?versionId="+version, nil)
			if tt.match != "" {
				req.Header.Set("If-Match", tt.match)
			}
			if tt.none != "" {
				req.Header.Set("If-None-Match", tt.none)
			}
			meta.GetObjectMock.Expect(req.Context(), "b", "key", version).Return(model.ObjectMeta{BlobID: "checked", VersionID: version, Size: 4, ETag: "tag"}, nil)
			if tt.body {
				storage.RetrieveMock.Set(func(_ context.Context, id string, size int64) (io.ReadCloser, error) {
					require.Equal(t, "checked", id)
					require.EqualValues(t, 4, size)
					return io.NopCloser(strings.NewReader("data")), nil
				})
			}
			rec := httptest.NewRecorder()
			httpapi.NewHandler(objectservice.NewService(meta, storage)).ServeHTTP(rec, req)
			require.Equal(t, tt.status, rec.Code)
			require.EqualValues(t, 1, meta.GetObjectAfterCounter())
			if tt.body {
				require.Equal(t, "data", rec.Body.String())
			} else {
				require.Zero(t, storage.RetrieveAfterCounter())
			}
			if tt.method == "HEAD" || tt.status == 304 {
				require.Empty(t, rec.Body.String())
			}
			if tt.status == 304 {
				require.Equal(t, "\"tag\"", rec.Header().Get("ETag"))
			}
		})
	}
}
