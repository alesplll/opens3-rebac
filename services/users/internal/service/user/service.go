package user

import (
	"github.com/alesplll/grask/services/users/internal/repository"
	"github.com/alesplll/grask/services/users/internal/service"
	"github.com/alesplll/grask/shared/pkg/go-kit/client/db"
)

type userService struct {
	repo     repository.UserRepository
	txManger db.TxManager
}

func NewService(
	repo repository.UserRepository,
	txManger db.TxManager,
) service.UserService {
	return &userService{
		repo:     repo,
		txManger: txManger,
	}
}
