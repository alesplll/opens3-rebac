package domain_errors

import (
	"github.com/alesplll/grask/shared/pkg/go-kit/sys"
	"github.com/alesplll/grask/shared/pkg/go-kit/sys/codes"
)

var (
	ErrGenerationChanged      = sys.NewCommonError("object generation changed", codes.FailedPrecondition)
	ErrObjectBusy             = sys.NewCommonError("object has a pending write", codes.FailedPrecondition)
	ErrBucketPermissionDenied = sys.NewCommonError("bucket belongs to another owner", codes.PermissionDenied)
	ErrBucketNotFound         = sys.NewCommonError("bucket not found", codes.NotFound)
	ErrObjectNotFound         = sys.NewCommonError("object not found", codes.NotFound)
	ErrBucketAlreadyExists    = sys.NewCommonError("bucket already exists", codes.AlreadyExists)
	ErrBucketNotEmpty         = sys.NewCommonError("bucket is not empty", codes.FailedPrecondition)
	ErrInternal               = sys.NewCommonError("internal error", codes.Internal)
)
