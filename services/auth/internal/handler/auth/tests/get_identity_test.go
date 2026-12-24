package tests

import (
	"context"
	"testing"
	"time"

	authHandler "github.com/alesplll/grask/services/auth/internal/handler/auth"
	"github.com/alesplll/grask/services/auth/internal/model"
	authService "github.com/alesplll/grask/services/auth/internal/service/auth"
	"github.com/alesplll/grask/shared/pkg/go-kit/sys"
	"github.com/alesplll/grask/shared/pkg/go-kit/sys/codes"
	tokenjwt "github.com/alesplll/grask/shared/pkg/go-kit/tokens/jwt"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/types/known/emptypb"
)

type identityTestConfig struct {
	accessExpiration time.Duration
}

func (identityTestConfig) AccessTokenSecretKey() string           { return "test-signing-key" }
func (identityTestConfig) RefreshTokenSecretKey() string          { return "test-signing-key" }
func (c identityTestConfig) AccessTokenExpiration() time.Duration { return c.accessExpiration }
func (identityTestConfig) RefreshTokenExpiration() time.Duration  { return time.Hour }

func TestGetIdentity(t *testing.T) {
	ctx := context.Background()
	tokens := tokenjwt.NewJWTService(identityTestConfig{accessExpiration: time.Hour})
	handler := authHandler.NewHandler(authService.NewService(nil, tokens, nil))

	user := model.UserInfo{UserId: "550e8400-e29b-41d4-a716-446655440000", Email: "user@example.test"}
	token, err := tokens.GenerateAccessToken(ctx, user)
	require.NoError(t, err)
	claims, err := tokens.VerifyAccessToken(ctx, token)
	require.NoError(t, err)

	ctx = metadata.NewIncomingContext(ctx, metadata.Pairs("authorization", "Bearer "+token))
	response, err := handler.GetIdentity(ctx, &emptypb.Empty{})
	require.NoError(t, err)
	require.Equal(t, user.UserId, response.GetUserId())
	require.Equal(t, claims.ExpiresAt.Unix(), response.GetExpiresAt())
}

func TestGetIdentityRejectsInvalidCredentials(t *testing.T) {
	ctx := context.Background()
	tokens := tokenjwt.NewJWTService(identityTestConfig{accessExpiration: time.Hour})
	handler := authHandler.NewHandler(authService.NewService(nil, tokens, nil))

	user := model.UserInfo{UserId: "550e8400-e29b-41d4-a716-446655440000", Email: "user@example.test"}
	refreshToken, err := tokens.GenerateRefreshToken(ctx, user)
	require.NoError(t, err)

	expiredTokens := tokenjwt.NewJWTService(identityTestConfig{accessExpiration: -time.Minute})
	expiredToken, err := expiredTokens.GenerateAccessToken(ctx, user)
	require.NoError(t, err)

	tokenWithoutUser, err := tokens.GenerateAccessToken(ctx, model.UserInfo{})
	require.NoError(t, err)

	tests := []struct {
		name          string
		authorization []string
	}{
		{name: "missing authorization"},
		{name: "wrong scheme", authorization: []string{"Basic token"}},
		{name: "empty bearer token", authorization: []string{"Bearer "}},
		{name: "duplicate authorization", authorization: []string{"Bearer token", "Bearer token"}},
		{name: "malformed JWT", authorization: []string{"Bearer invalid-token"}},
		{name: "refresh JWT", authorization: []string{"Bearer " + refreshToken}},
		{name: "expired access JWT", authorization: []string{"Bearer " + expiredToken}},
		{name: "missing user ID", authorization: []string{"Bearer " + tokenWithoutUser}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := metadata.NewIncomingContext(ctx, metadata.MD{"authorization": tt.authorization})
			response, err := handler.GetIdentity(ctx, &emptypb.Empty{})
			require.Nil(t, response)
			require.Error(t, err)
			require.True(t, sys.IsCommonError(err))
			require.Equal(t, codes.Unauthenticated, sys.GetCommonError(err).Code())
		})
	}
}
