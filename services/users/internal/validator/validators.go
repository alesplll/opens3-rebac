package validator

import (
	domainerrors "github.com/alesplll/grask/services/users/internal/errors/domain_errors"
	"github.com/alesplll/grask/shared/pkg/go-kit/sys/validate"
	"golang.org/x/net/context"
)

func ValidatePassword(ctx context.Context, password, passwordConfirm string) error {
	return validate.Validate(
		ctx,
		ValidateNotEmptyString(password, domainerrors.ErrPasswordRequired),
		ValidatePasswordTooShort(password),
		ValidatePasswordMismatch(password, passwordConfirm),
	)
}
