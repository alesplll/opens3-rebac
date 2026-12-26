package domainerrors

import (
	"github.com/alesplll/grask/shared/pkg/go-kit/sys"
	"github.com/alesplll/grask/shared/pkg/go-kit/sys/codes"
)

var (
	ErrBlobNotFound   = sys.NewCommonError("blob not found", codes.NotFound)
	ErrUploadNotFound = sys.NewCommonError("upload not found", codes.NotFound)

	ErrInvalidBlobID     = sys.NewCommonError("blob_id must be a canonical nonzero UUID", codes.InvalidArgument)
	ErrBlobAlreadyExists = sys.NewCommonError("blob already exists", codes.AlreadyExists)
	ErrInvalidBlobSize   = sys.NewCommonError("invalid blob size", codes.InvalidArgument)
	ErrInvalidUpload     = sys.NewCommonError("invalid upload", codes.InvalidArgument)
	ErrInvalidParts      = sys.NewCommonError("invalid parts", codes.InvalidArgument)
	ErrInvalidPartNumber = sys.NewCommonError("invalid part number", codes.InvalidArgument)
	ErrChecksumMismatch  = sys.NewCommonError("checksum mismatch", codes.InvalidArgument)

	ErrDiskFull = sys.NewCommonError("insufficient disk space", codes.ResourceExhausted)

	ErrInternal = sys.NewCommonError("internal error", codes.Internal)
)
