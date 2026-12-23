package grpc

import (
	"context"

	"github.com/alesplll/opens3-rebac/services/auth/internal/model"
)

type UserClient interface {
	Exists(context.Context, string) (bool, error)
	ValidateCredentials(context.Context, string, string) (model.ValidateCredentialsResult, error)
}
