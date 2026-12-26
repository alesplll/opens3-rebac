package httpapi_test

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alesplll/grask/services/gateway/internal/handler/httpapi"
	auth "github.com/alesplll/grask/shared/pkg/go/auth/v1"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
)

// The generated Auth client has no minimock in Gateway. Embed the RPC interface
// so a call to any method other than GetIdentity fails the test.
type identityClient struct {
	auth.AuthV1Client
	calls int
	code  codes.Code
	token string
}

func (c *identityClient) GetIdentity(ctx context.Context, _ *emptypb.Empty, _ ...grpc.CallOption) (*auth.GetIdentityResponse, error) {
	c.calls++
	md, _ := metadata.FromOutgoingContext(ctx)
	c.token = strings.Join(md.Get("authorization"), ",")
	if c.code != codes.OK {
		return nil, status.Error(c.code, "private details")
	}
	return &auth.GetIdentityResponse{UserId: "65db9198-b830-4ffa-9f31-6029c5d97354", ExpiresAt: time.Now().Unix() + 60}, nil
}

func TestCredentialExchange(t *testing.T) {
	for _, tt := range []struct {
		name, token, header, body, query string
		code                             codes.Code
		want, calls                      int
	}{
		{name: "no credentials", want: 401},
		{name: "untrusted header", token: "Bearer token", header: "attacker", want: 400},
		{name: "untrusted subject", token: "Bearer token", body: `{"user_id":"attacker"}`, want: 400},
		{name: "query", token: "Bearer token", query: "?admin=true", want: 400},
		{name: "invalid token", token: "Bearer token", code: codes.Unauthenticated, want: 401, calls: 1},
		{name: "unavailable", token: "Bearer token", code: codes.Unavailable, want: 503, calls: 1},
		{name: "valid", token: "Bearer token", want: 200, calls: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := &identityClient{code: tt.code}
			h := httpapi.NewGateway(nil, nil, nil, c, nil, nil, 1, time.Second)
			r := httptest.NewRequest("POST", "/_grask/credentials"+tt.query, strings.NewReader(tt.body))
			r.Header.Set("Authorization", tt.token)
			if tt.header != "" {
				r.Header.Set("X-User-Id", tt.header)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			require.Equal(t, tt.want, w.Code)
			require.Equal(t, tt.calls, c.calls)
			if tt.calls != 0 {
				require.Equal(t, tt.token, c.token)
			}
			require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
			require.NotContains(t, w.Body.String(), "private details")
			require.NotContains(t, w.Body.String(), "Bearer token")
		})
	}
}
