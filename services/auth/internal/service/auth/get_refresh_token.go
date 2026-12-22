package auth

import (
	"context"

	"github.com/alesplll/opens3-rebac/services/auth/internal/model"
)

func (s *authService) GetRefreshToken(ctx context.Context, raw string) (string, error) {
	c, err := s.exchangeClaims(ctx, raw)
	if err != nil {
		return "", err
	}
	return s.issue(ctx, model.UserInfo{UserId: c.UserId, Email: c.Email}, c)
}
