package bucket

import (
	"github.com/alesplll/grask/services/metadata/internal/repository"
	"github.com/alesplll/grask/services/metadata/internal/service"
	"github.com/alesplll/grask/shared/pkg/go-kit/client/db"
)

type bucketService struct {
	repo      repository.BucketRepository
	txManager db.TxManager
}

func NewService(repo repository.BucketRepository, txManager db.TxManager) service.BucketService {
	return &bucketService{repo: repo, txManager: txManager}
}
