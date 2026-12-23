package httpapi

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	domainerrors "github.com/alesplll/grask/services/gateway/internal/errors/domain_errors"
	"github.com/alesplll/grask/shared/pkg/go-kit/logger"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestWriteServiceError(t *testing.T) {
	logger.SetNopLogger()
	type testCase struct {
		name       string
		err        error
		canceled   bool
		wantStatus int
		wantCode   string
	}
	tests := []testCase{
		{name: "missing bucket", err: fmt.Errorf("wrapped: %w", domainerrors.ErrBucketNotFound), wantStatus: http.StatusNotFound, wantCode: "NoSuchBucket"},
		{name: "body read", err: &domainerrors.BodyReadError{Err: io.ErrUnexpectedEOF}, wantStatus: http.StatusBadRequest, wantCode: "InvalidRequest"},
		{name: "empty stream", err: domainerrors.ErrEmptyStorageStream, wantStatus: http.StatusBadGateway, wantCode: "InternalError"},
		{name: "client gone", err: status.Error(codes.Canceled, "x"), canceled: true, wantStatus: 499, wantCode: "RequestTimeout"},
		{name: "non grpc error", err: errors.New("private detail"), wantStatus: http.StatusBadGateway, wantCode: "InternalError"},
		{name: "insufficient storage", err: fmt.Errorf("%w: %w", domainerrors.ErrInsufficientStorage, status.Error(codes.ResourceExhausted, "x")), wantStatus: http.StatusInsufficientStorage, wantCode: "InternalError"},
		{name: "metadata overloaded", err: fmt.Errorf("%w: %w", domainerrors.ErrMetadataOverloaded, status.Error(codes.ResourceExhausted, "x")), wantStatus: http.StatusServiceUnavailable, wantCode: "ServiceUnavailable"},
		{name: "blob missing", err: fmt.Errorf("%w: %w", domainerrors.ErrBlobMissing, status.Error(codes.NotFound, "x")), wantStatus: http.StatusBadGateway, wantCode: "InternalError"},
	}
	for _, tc := range []struct {
		code   codes.Code
		status int
	}{
		{codes.InvalidArgument, http.StatusBadRequest},
		{codes.NotFound, http.StatusNotFound},
		{codes.ResourceExhausted, http.StatusBadGateway},
		{codes.Unavailable, http.StatusServiceUnavailable},
		{codes.DeadlineExceeded, http.StatusGatewayTimeout},
		{codes.Canceled, http.StatusBadGateway},
		{codes.Unknown, http.StatusBadGateway},
		{codes.AlreadyExists, http.StatusBadGateway},
		{codes.PermissionDenied, http.StatusBadGateway},
		{codes.Unauthenticated, http.StatusBadGateway},
		{codes.FailedPrecondition, http.StatusBadGateway},
		{codes.Aborted, http.StatusBadGateway},
		{codes.OutOfRange, http.StatusBadGateway},
		{codes.Unimplemented, http.StatusBadGateway},
		{codes.Internal, http.StatusBadGateway},
		{codes.DataLoss, http.StatusBadGateway},
	} {
		problem := "InternalError"
		switch tc.status {
		case 404:
			problem = "NoSuchBucket"
		case 400:
			problem = "InvalidRequest"
		case 503, 504:
			problem = "ServiceUnavailable"
		}
		tests = append(tests, testCase{
			name: tc.code.String(), err: status.Error(tc.code, "private detail"), wantStatus: tc.status, wantCode: problem,
		})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, "/objects/bucket/key", nil)
			if tt.canceled {
				ctx, cancel := context.WithCancel(request.Context())
				cancel()
				request = request.WithContext(ctx)
			}
			writeServiceError(response, request, tt.err)
			require.Equal(t, tt.wantStatus, response.Code)
			var result errorResponse
			require.NoError(t, xml.Unmarshal(response.Body.Bytes(), &result))
			require.Equal(t, tt.wantCode, result.Code)
			require.NotContains(t, result.Message, "private detail")
		})
	}
}
