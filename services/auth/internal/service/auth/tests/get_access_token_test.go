package tests

import (
	"context"
	"errors"
	"testing"

	domainerrors "github.com/alesplll/opens3-rebac/services/auth/internal/errors/domain"
	"github.com/alesplll/opens3-rebac/services/auth/internal/model"
	authService "github.com/alesplll/opens3-rebac/services/auth/internal/service/auth"
	"github.com/alesplll/opens3-rebac/services/auth/pkg/mocks"
	"github.com/brianvoe/gofakeit"
	"github.com/gojuno/minimock/v3"
	"github.com/stretchr/testify/require"
)

func TestGetAccessToken(t *testing.T) {
	type args struct {
		ctx          context.Context
		refreshToken string
	}

	ctx := context.Background()
	refreshToken := gofakeit.UUID()
	accessToken := gofakeit.UUID()
	userID := gofakeit.UUID()
	email := gofakeit.Email()

	tokenErr := errors.New("token generation error")

	tests := []struct {
		name           string
		args           args
		wantToken      string
		wantErr        error
		validClaims    bool
		change         *model.SessionChange
		buildTokenMock func(t *testing.T, mc *minimock.Controller) *mocks.TokenServiceMock
	}{
		{
			name:        "success case",
			validClaims: true, change: &model.SessionChange{Action: model.Check, Current: expectedSession(userID, "initial")},
			args:      args{ctx: ctx, refreshToken: refreshToken},
			wantToken: accessToken,
			buildTokenMock: func(t *testing.T, mc *minimock.Controller) *mocks.TokenServiceMock {
				mock := mocks.NewTokenServiceMock(mc)
				mock.VerifyRefreshTokenMock.Expect(ctx, refreshToken).Return(refreshClaims(userID, email, "initial"), nil)
				mock.GenerateAccessTokenMock.Return(accessToken, nil)
				return mock
			},
		},
		{
			name:    "invalid refresh token",
			args:    args{ctx: ctx, refreshToken: "invalid"},
			wantErr: domainerrors.ErrInvalidRefreshToken,
			buildTokenMock: func(t *testing.T, mc *minimock.Controller) *mocks.TokenServiceMock {
				mock := mocks.NewTokenServiceMock(mc)
				mock.VerifyRefreshTokenMock.Expect(ctx, "invalid").Return(nil, errors.New("invalid"))
				return mock
			},
		},
		{
			name:        "token generation error",
			validClaims: true, change: &model.SessionChange{Action: model.Check, Current: expectedSession(userID, "initial")},
			args:    args{ctx: ctx, refreshToken: refreshToken},
			wantErr: tokenErr,
			buildTokenMock: func(t *testing.T, mc *minimock.Controller) *mocks.TokenServiceMock {
				mock := mocks.NewTokenServiceMock(mc)
				mock.VerifyRefreshTokenMock.Expect(ctx, refreshToken).Return(refreshClaims(userID, email, "initial"), nil)
				mock.GenerateAccessTokenMock.Return("", tokenErr)
				return mock
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := minimock.NewController(t)

			tokenMock := tt.buildTokenMock(t, mc)
			userClientMock := mocks.NewUserClientMock(mc)
			repoMock := mocks.NewAuthRepositoryMock(mc)

			if tt.validClaims {
				userClientMock.ExistsMock.Expect(ctx, userID).Return(true, nil)
			}
			if tt.change != nil {
				repoMock.ApplySessionMock.Expect(ctx, *tt.change).Return(true, nil)
			}
			svc := authService.NewService(userClientMock, tokenMock, repoMock)

			token, err := svc.GetAccessToken(tt.args.ctx, tt.args.refreshToken)

			if tt.change == nil {
				require.Zero(t, repoMock.ApplySessionBeforeCounter())
			}
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				require.Empty(t, token)
				return
			}

			require.NoError(t, err)
			require.Equal(t, tt.wantToken, token)
		})
	}
}
