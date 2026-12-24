package auth

import (
	"context"

	domainerrors "github.com/alesplll/grask/services/auth/internal/errors/domain"
	"github.com/alesplll/grask/services/auth/internal/model"
)

func (s *authService) GetIdentity(ctx context.Context, token string) (model.AccessIdentity, error) {
	claims, err := s.tokenService.VerifyAccessToken(ctx, token)
	if err != nil || claims == nil || claims.UserId == "" || claims.ExpiresAt == nil {
		return model.AccessIdentity{}, domainerrors.ErrInvalidAccessToken
	}

	return model.AccessIdentity{UserID: claims.UserId, ExpiresAt: claims.ExpiresAt.Unix()}, nil
}
