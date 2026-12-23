package tests

import (
	"context"
	"testing"

	domainerrors "github.com/alesplll/opens3-rebac/services/auth/internal/errors/domain"
	auth "github.com/alesplll/opens3-rebac/services/auth/internal/handler/auth"
	"github.com/alesplll/opens3-rebac/services/auth/pkg/mocks"
	api "github.com/alesplll/opens3-rebac/shared/pkg/go/auth/v1"
	"github.com/gojuno/minimock/v3"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/emptypb"
)

func TestRevocationRPCs(t *testing.T) {
	ctx := context.Background()
	req := &api.RevokeSessionRequest{RefreshToken: "current"}
	for _, tt := range []struct {
		name    string
		wantErr error
		call    func(*mocks.AuthServiceMock, error) (*emptypb.Empty, error)
	}{
		{"logout", nil, func(m *mocks.AuthServiceMock, err error) (*emptypb.Empty, error) {
			m.LogoutMock.Expect(ctx, "current").Return(err)
			return auth.NewHandler(m).Logout(ctx, req)
		}},
		{"revoke all error", domainerrors.ErrInvalidRefreshToken, func(m *mocks.AuthServiceMock, err error) (*emptypb.Empty, error) {
			m.RevokeAllMock.Expect(ctx, "current").Return(err)
			return auth.NewHandler(m).RevokeAll(ctx, req)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := mocks.NewAuthServiceMock(minimock.NewController(t))
			result, err := tt.call(m, tt.wantErr)
			require.ErrorIs(t, err, tt.wantErr)
			require.Equal(t, tt.wantErr == nil, result != nil)
		})
	}
}
