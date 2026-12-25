package httpapi_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alesplll/grask/services/gateway/internal/handler/httpapi"
	"github.com/alesplll/grask/services/gateway/internal/testkit"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestPutCannotPublishIntoRecreatedBucket(t *testing.T) {
	u := testkit.New()
	u.BeforeCommit = func(context.Context) error {
		u.Lock()
		defer u.Unlock()
		u.BucketID = uuid.NewString()
		return nil
	}
	h := httpapi.NewHandler(u.ObjectService(t))
	req := httptest.NewRequest(http.MethodPut, "/objects/fixture/photo", strings.NewReader("bytes"))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, 404, rec.Code, rec.Body.String())
	require.Equal(t, "NoSuchBucket", rec.Header().Get("X-Error-Code"))
	blobs, versions := u.Stats()
	require.Equal(t, 1, blobs)
	require.Zero(t, versions)
}
