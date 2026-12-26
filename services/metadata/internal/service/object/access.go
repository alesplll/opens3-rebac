package object

import (
	"context"
	"errors"

	domainerrors "github.com/alesplll/grask/services/metadata/internal/errors/domain_errors"
	"github.com/alesplll/grask/services/metadata/internal/model"
	"github.com/alesplll/grask/services/metadata/internal/repository"
	"github.com/alesplll/grask/services/metadata/internal/repository/object"
	"github.com/alesplll/grask/shared/pkg/go-kit/client/db"
	"github.com/alesplll/grask/shared/pkg/go-kit/sys/validate"
	"github.com/google/uuid"
)

type AccessService struct {
	Catalog object.AccessRepository
	Objects repository.ObjectRepository
	Tx      db.TxManager
}

func (s AccessService) Resolve(ctx context.Context, bucket, key, version, id string) (model.Access, error) {
	byID := id != "" && uuid.Validate(id) == nil && bucket == "" && key == "" && version == ""
	byKey := id == "" && bucket != "" && key != "" && (version == "" || uuid.Validate(version) == nil)
	if !byID && !byKey {
		return model.Access{}, validate.NewValidationErrors("expected object_id or bucket_name and key")
	}
	return s.Catalog.Resolve(ctx, bucket, key, version, id)
}

// Mutate rechecks ownership and generation in the publication/deletion transaction.
// A rejected upload still needs a committed cleanup command.
func (s AccessService) Mutate(ctx context.Context, bucket, key, blob string, a model.Access, apply db.Handler) error {
	if bucket == "" || key == "" || uuid.Validate(a.BucketID) != nil || uuid.Validate(a.OwnerID) != nil || (a.ObjectID != "" && uuid.Validate(a.ObjectID) != nil) {
		return validate.NewValidationErrors("invalid object write scope")
	}
	var rejected error
	err := s.Tx.ReadCommitted(ctx, func(ctx context.Context) error {
		err := s.Catalog.Lock(ctx, bucket, key, a)
		if err == nil {
			return apply(ctx)
		}
		if blob != "" && (errors.Is(err, domainerrors.ErrBucketNotFound) || errors.Is(err, domainerrors.ErrGenerationChanged)) {
			rejected = err
			return s.Objects.DiscardUnpublishedBlob(ctx, blob)
		}
		return err
	})
	if err != nil {
		return err
	}
	return rejected
}
