package auth

import (
	"github.com/alesplll/grask/services/auth/internal/client/grpc"
	"github.com/alesplll/grask/services/auth/internal/repository"
	"github.com/alesplll/grask/services/auth/internal/service"
	"github.com/alesplll/grask/shared/pkg/go-kit/tokens"
)

type authService struct {
	userClient   grpc.UserClient
	tokenService tokens.TokenService
	repository   repository.AuthRepository
}

func NewService(userClient grpc.UserClient, tokenService tokens.TokenService, repository repository.AuthRepository) service.AuthService {
	return &authService{
		userClient:   userClient,
		tokenService: tokenService,
		repository:   repository,
	}
}
