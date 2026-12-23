package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/alesplll/opens3-rebac/services/gateway/internal/handler/httpapi"
	"github.com/alesplll/opens3-rebac/services/gateway/internal/model"
	"github.com/alesplll/opens3-rebac/services/gateway/pkg/mocks"
	"github.com/gojuno/minimock/v3"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestDeleteObject(t *testing.T) {
	const version = "57a7bff0-c8c1-443b-a8c0-afe6cf5baec8"
	for _, tt := range []struct {
		name, query, version string
		result               model.DeleteResult
		err                  error
		want                 int
	}{
		{"marker", "", "", model.DeleteResult{VersionID: version, DeleteMarker: true}, nil, 204},
		{"permanent", "?versionId=" + version, version, model.DeleteResult{VersionID: version}, nil, 204},
		{"missing", "?versionId=" + version, version, model.DeleteResult{}, status.Error(codes.NotFound, "missing"), 404},
		{"pending", "", "", model.DeleteResult{}, status.Error(codes.FailedPrecondition, "pending"), 409},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodDelete, "/objects/b/path/key"+tt.query, nil)
			mock := mocks.NewObjectServiceMock(minimock.NewController(t))
			mock.DeleteMock.Expect(req.Context(), "b", "path/key", tt.version).Return(tt.result, tt.err)
			w := httptest.NewRecorder()
			httpapi.NewHandler(mock).ServeHTTP(w, req)
			require.Equal(t, tt.want, w.Code)
			require.Equal(t, tt.result.VersionID, w.Header().Get("X-Object-Version-Id"))
			require.Equal(t, tt.result.DeleteMarker, w.Header().Get("X-Amz-Delete-Marker") == "true")
			if tt.err == nil {
				require.Empty(t, w.Body.String())
			}
		})
	}
}

func TestDeleteRejectsAmbiguousVersion(t *testing.T) {
	for _, query := range []string{"versionId=", "versionId=bad", "versionId=%xx", "versionId=x&versionId=y", "versionID=wrong"} {
		t.Run(query, func(t *testing.T) {
			mock := mocks.NewObjectServiceMock(minimock.NewController(t))
			w := httptest.NewRecorder()
			httpapi.NewHandler(mock).ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/objects/b/key?"+query, nil))
			require.Equal(t, 400, w.Code)
			require.Zero(t, mock.DeleteBeforeCounter())
		})
	}
}
