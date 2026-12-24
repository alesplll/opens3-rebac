package service

import (
	"context"

	"github.com/alesplll/grask/services/auth/internal/model"
)

type AuthService interface {
	Login(context.Context, string, string) (string, error)
	GetRefreshToken(context.Context, string) (string, error)
	GetAccessToken(context.Context, string) (string, error)
	ValidateToken(context.Context, string) error
	GetIdentity(context.Context, string) (model.AccessIdentity, error)
	Logout(context.Context, string) error
	RevokeAll(context.Context, string) error
}
