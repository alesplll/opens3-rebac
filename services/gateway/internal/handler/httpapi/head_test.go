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

func TestHeadObject(t *testing.T) {
	for _, tt := range []struct {
		name string
		err  error
		want int
		code string
	}{
		{"visible", nil, 200, ""}, {"deleted", status.Error(codes.NotFound, "missing"), 404, "NoSuchKey"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodHead, "/objects/b/key", nil)
			mock := mocks.NewObjectServiceMock(minimock.NewController(t))
			mock.HeadMock.Expect(req.Context(), "b", "key", "").Return(model.ObjectMeta{Size: 5}, tt.err)
			w := httptest.NewRecorder()
			httpapi.NewHandler(mock).ServeHTTP(w, req)
			require.Equal(t, tt.want, w.Code)
			require.Equal(t, tt.code, w.Header().Get("X-Error-Code"))
			require.Empty(t, w.Body.String())
			require.Zero(t, mock.GetBeforeCounter())
		})
	}
}
