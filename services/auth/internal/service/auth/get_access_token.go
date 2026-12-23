package auth

import (
	"context"

	"github.com/alesplll/opens3-rebac/services/auth/internal/model"
)

func (s *authService) GetAccessToken(ctx context.Context, raw string) (string, error) {
	c, err := s.exchangeClaims(ctx, raw)
	if err != nil {
		return "", err
	}
	if err := s.apply(ctx, model.SessionChange{Action: model.Check, Current: session(c)}); err != nil {
		return "", err
	}
	return s.tokenService.GenerateAccessToken(ctx, model.UserInfo{UserId: c.UserId, Email: c.Email})
}
