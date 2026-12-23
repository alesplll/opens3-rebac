package auth

import (
	"context"

	domainerrors "github.com/alesplll/opens3-rebac/services/auth/internal/errors/domain"
	"github.com/alesplll/opens3-rebac/services/auth/internal/model"
	"github.com/alesplll/opens3-rebac/shared/pkg/go-kit/tokens"
)

func (s *authService) refreshClaims(ctx context.Context, raw string) (*tokens.UserClaims, error) {
	c, err := s.tokenService.VerifyRefreshToken(ctx, raw)
	if err != nil || c == nil || c.UserId == "" || c.SessionID == "" || c.ID == "" || c.ExpiresAt == nil {
		return nil, domainerrors.ErrInvalidRefreshToken
	}
	return c, nil
}

func session(c *tokens.UserClaims) model.Session {
	return model.Session{UserID: c.UserId, Family: c.SessionID, TokenID: c.ID, ExpiresAt: c.ExpiresAt.Unix()}
}

func (s *authService) apply(ctx context.Context, change model.SessionChange) error {
	ok, err := s.repository.ApplySession(ctx, change)
	if err != nil {
		return domainerrors.ErrSessionUnavailable
	}
	if !ok {
		return domainerrors.ErrInvalidRefreshToken
	}
	return nil
}

// Use the signed expiration, including JWT second rounding, as Redis's deadline.
func (s *authService) issue(ctx context.Context, user model.UserInfo, old *tokens.UserClaims) (string, error) {
	identity := model.RefreshIdentity{UserInfo: user}
	if old != nil {
		identity.SessionID = old.SessionID
	}
	raw, err := s.tokenService.GenerateRefreshToken(ctx, identity)
	if err != nil {
		return "", err
	}
	issued, err := s.refreshClaims(ctx, raw)
	if err != nil || issued.UserId != user.UserId {
		return "", domainerrors.ErrInvalidRefreshToken
	}
	change := model.SessionChange{Action: model.Start, Current: session(issued)}
	if old != nil {
		change = model.SessionChange{Action: model.Rotate, Current: session(old), Next: session(issued)}
	}
	if err := s.apply(ctx, change); err != nil {
		return "", err
	}
	return raw, nil
}

// Users currently exposes deletion, but no disabled flag. An unavailable
// directory must not be mistaken for a deleted account.
func (s *authService) exchangeClaims(ctx context.Context, raw string) (*tokens.UserClaims, error) {
	c, err := s.refreshClaims(ctx, raw)
	if err != nil {
		return nil, err
	}
	exists, err := s.userClient.Exists(ctx, c.UserId)
	if err != nil {
		return nil, domainerrors.ErrSessionUnavailable
	}
	if !exists {
		if err := s.repository.RevokeUser(ctx, c.UserId); err != nil {
			return nil, domainerrors.ErrSessionUnavailable
		}
		return nil, domainerrors.ErrInvalidRefreshToken
	}
	return c, nil
}
