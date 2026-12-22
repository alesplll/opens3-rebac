package auth

import (
	"context"

	"github.com/alesplll/opens3-rebac/services/auth/internal/model"
)

func (s *authService) Logout(ctx context.Context, raw string) error {
	return s.revoke(ctx, raw, model.Logout)
}

func (s *authService) RevokeAll(ctx context.Context, raw string) error {
	return s.revoke(ctx, raw, model.RevokeAll)
}

func (s *authService) revoke(ctx context.Context, raw string, action model.SessionAction) error {
	c, err := s.refreshClaims(ctx, raw)
	if err != nil {
		return err
	}
	return s.apply(ctx, model.SessionChange{Action: action, Current: session(c)})
}
