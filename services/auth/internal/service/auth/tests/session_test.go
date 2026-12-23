package tests

import (
	"context"
	"errors"
	"testing"

	domainerrors "github.com/alesplll/opens3-rebac/services/auth/internal/errors/domain"
	auth "github.com/alesplll/opens3-rebac/services/auth/internal/service/auth"
	"github.com/alesplll/opens3-rebac/services/auth/pkg/mocks"
	"github.com/alesplll/opens3-rebac/shared/pkg/go-kit/tokens"
	"github.com/gojuno/minimock/v3"
	"github.com/stretchr/testify/require"
)

func TestSessionAccountState(t *testing.T) {
	ctx := context.Background()
	claims := refreshClaims("alice", "a@example.org", "initial")
	offline := errors.New("offline")
	for _, tt := range []struct {
		name    string
		claims  *tokens.UserClaims
		wantErr error
		setup   func(*mocks.UserClientMock, *mocks.AuthRepositoryMock)
	}{
		{"legacy JWT", &tokens.UserClaims{UserId: "alice"}, domainerrors.ErrInvalidRefreshToken, func(*mocks.UserClientMock, *mocks.AuthRepositoryMock) {}},
		{"deleted account", claims, domainerrors.ErrInvalidRefreshToken, func(u *mocks.UserClientMock, r *mocks.AuthRepositoryMock) {
			u.ExistsMock.Expect(ctx, "alice").Return(false, nil)
			r.RevokeUserMock.Expect(ctx, "alice").Return(nil)
		}},
		{"directory unavailable", claims, domainerrors.ErrSessionUnavailable, func(u *mocks.UserClientMock, r *mocks.AuthRepositoryMock) {
			u.ExistsMock.Expect(ctx, "alice").Return(false, offline)
		}},
		{"cleanup unavailable", claims, domainerrors.ErrSessionUnavailable, func(u *mocks.UserClientMock, r *mocks.AuthRepositoryMock) {
			u.ExistsMock.Expect(ctx, "alice").Return(false, nil)
			r.RevokeUserMock.Expect(ctx, "alice").Return(offline)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			mc := minimock.NewController(t)
			u, r, signer := mocks.NewUserClientMock(mc), mocks.NewAuthRepositoryMock(mc), mocks.NewTokenServiceMock(mc)
			signer.VerifyRefreshTokenMock.Expect(ctx, "presented").Return(tt.claims, nil)
			tt.setup(u, r)
			result, err := auth.NewService(u, signer, r).GetAccessToken(ctx, "presented")
			require.ErrorIs(t, err, tt.wantErr)
			require.Empty(t, result)
			require.Zero(t, r.ApplySessionBeforeCounter())
			require.Zero(t, signer.GenerateAccessTokenBeforeCounter())
		})
	}
}
