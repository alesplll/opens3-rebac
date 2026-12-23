package object

import (
	"github.com/IBM/sarama"
	"github.com/alesplll/grask/services/metadata/internal/repository"
	"github.com/alesplll/grask/services/metadata/internal/service"
	"github.com/alesplll/grask/shared/pkg/go-kit/client/db"
)

type objectService struct {
	repo         repository.ObjectRepository
	txManager    db.TxManager
	pgClient     db.Client
	saramaClient sarama.Client
}

func NewService(
	repo repository.ObjectRepository,
	txManager db.TxManager,
	pgClient db.Client,
	saramaClient sarama.Client,
) service.ObjectService {
	return &objectService{
		repo:         repo,
		txManager:    txManager,
		pgClient:     pgClient,
		saramaClient: saramaClient,
	}
}
