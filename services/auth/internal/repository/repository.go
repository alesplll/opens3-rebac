package repository

import (
	"context"

	"github.com/alesplll/opens3-rebac/services/auth/internal/model"
)

type AuthRepository interface {
	ApplySession(ctx context.Context, change model.SessionChange) (bool, error)
	RevokeUser(ctx context.Context, userID string) error
	IncrementLoginAttempts(ctx context.Context, email string) (int8, error)
	ResetLoginAttempts(ctx context.Context, email string) error
	GetLoginAttempts(ctx context.Context, email string) (int8, error)
}
