package httpapi

import (
	"errors"
	"net/http"

	domainerrors "github.com/alesplll/grask/services/gateway/internal/errors/domain_errors"
	"github.com/alesplll/grask/services/gateway/internal/sigv4"
	"github.com/alesplll/grask/shared/pkg/go-kit/logger"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// nginx convention: a client that went away is not an upstream failure.
const statusClientClosedRequest = 499

func writeServiceError(w http.ResponseWriter, r *http.Request, err error) {
	code, problem := classifyServiceError(err)
	if r.Context().Err() != nil {
		code, problem = statusClientClosedRequest, "RequestTimeout"
	}
	if code >= http.StatusInternalServerError {
		logger.Error(r.Context(), "request failed",
			zap.String("method", r.Method),
			zap.String("path", r.URL.Path),
			zap.Int("status", code),
			zap.Error(err),
		)
		trace.SpanFromContext(r.Context()).RecordError(err)
	}
	fail(w, r, code, problem)
}

func classifyServiceError(err error) (int, string) {
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		return 413, "EntityTooLarge"
	case errors.Is(err, sigv4.ErrDigest):
		return 400, "XAmzContentSHA256Mismatch"
	case errors.Is(err, domainerrors.ErrBucketNotFound):
		return 404, "NoSuchBucket"
	case errors.Is(err, domainerrors.ErrQuotaExceeded):
		return 507, "QuotaExceeded"
	case errors.Is(err, domainerrors.ErrQuotaUnavailable):
		return 503, "ServiceUnavailable"
	case errors.Is(err, domainerrors.ErrBadDigest):
		return 400, "BadDigest"
	case errors.Is(err, domainerrors.ErrBodyRead):
		return 400, "InvalidRequest"
	case errors.Is(err, domainerrors.ErrInsufficientStorage):
		return 507, "InternalError"
	case errors.Is(err, domainerrors.ErrMetadataOverloaded):
		return 503, "ServiceUnavailable"
	case errors.Is(err, domainerrors.ErrBlobMissing):
		return 502, "InternalError"
	}
	switch status.Code(err) {
	case codes.InvalidArgument:
		return 400, "InvalidRequest"
	case codes.NotFound:
		return 404, "NoSuchBucket"
	case codes.Unavailable:
		return 503, "ServiceUnavailable"
	case codes.DeadlineExceeded:
		return 504, "ServiceUnavailable"
	default:
		return 502, "InternalError"
	}
}
