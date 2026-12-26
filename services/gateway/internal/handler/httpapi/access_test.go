package httpapi_test

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alesplll/grask/services/gateway/internal/handler/httpapi"
	"github.com/alesplll/grask/services/gateway/internal/sigv4"
	"github.com/alesplll/grask/services/gateway/internal/testkit"
	authz "github.com/alesplll/grask/shared/pkg/go/authz/v1"
	meta "github.com/alesplll/grask/shared/pkg/go/metadata/v1"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
)

type replacingPermissions struct {
	authz.PermissionServiceClient
	check func(*authz.CheckRequest)
}

func (p replacingPermissions) Check(_ context.Context, r *authz.CheckRequest, _ ...grpc.CallOption) (*authz.CheckResponse, error) {
	p.check(r)
	return &authz.CheckResponse{Allowed: true}, nil
}

func TestReadCannotFollowReplacementAfterCheck(t *testing.T) {
	for _, method := range []string{"GET", "HEAD"} {
		t.Run(method, func(t *testing.T) {
			u := testkit.New()
			u.OwnerID = uuid.NewString()
			u.Seed("file", []byte("original"))
			old := u.Meta["file"]
			key := sigv4.Key{ID: "reader", Secret: strings.Repeat("x", 32), User: uuid.NewString(), Admin: true}
			checked := false
			permissions := replacingPermissions{check: func(r *authz.CheckRequest) {
				require.Equal(t, "object:"+old.ObjectId, r.Object)
				require.Equal(t, "user:"+key.User, r.Subject)
				require.Equal(t, authz.Action_ACTION_READ, r.Action)
				checked = true
				u.Seed("file", []byte("private replacement"))
			}}
			h := httpapi.NewGateway(u.ObjectService(t), meta.NewMetadataServiceClient(u.Dial(t)), sigv4.Keys{key.ID: key}, nil, permissions, nil, 100, time.Second)
			req := httptest.NewRequest(method, "/fixture/file", nil)
			require.NoError(t, key.Sign(req, sigv4.EmptyHash, time.Now()))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			require.True(t, checked)
			require.Equal(t, 404, rec.Code)
			require.Empty(t, rec.Header().Get("X-Grask-Object-Id"))
			require.NotContains(t, rec.Body.String(), "private replacement")
		})
	}
}
