package object

import (
	"context"
	"io"
	"time"

	domainerrors "github.com/alesplll/grask/services/gateway/internal/errors/domain_errors"
	quota "github.com/alesplll/grask/shared/pkg/go/quota/v1"
)

type reservation struct {
	service         quota.QuotaServiceClient
	timeout         time.Duration
	subject, bucket string
	bytes, objects  int64
}

func (r *reservation) reserve(ctx context.Context, n, objects int64) error {
	call, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	response, err := r.service.CheckQuota(call, &quota.CheckQuotaRequest{SubjectId: r.subject, BucketId: r.bucket, Delta: &quota.ResourceDelta{Bytes: n, Objects: objects}})
	if err != nil || response == nil {
		return domainerrors.ErrQuotaUnavailable
	}
	if !response.Allowed {
		return domainerrors.ErrQuotaExceeded
	}
	r.bytes += n
	r.objects += objects
	return nil
}

func (r *reservation) release(ctx context.Context) error {
	if r.objects == 0 && r.bytes == 0 {
		return nil
	}
	call, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	_, err := r.service.UpdateUsage(call, &quota.UpdateUsageRequest{SubjectId: r.subject, BucketId: r.bucket, Delta: &quota.ResourceDelta{Bytes: -r.bytes, Objects: -r.objects}})
	return err
}

// For chunked HTTP reserve new bytes before forwarding them to the gRPC stream.
type meteredReader struct {
	ctx   context.Context
	body  io.Reader
	quota *reservation
}

func (m *meteredReader) Read(p []byte) (int, error) {
	n, err := m.body.Read(p)
	if n > 0 {
		if reserveErr := m.quota.reserve(m.ctx, int64(n), 0); reserveErr != nil {
			return 0, reserveErr
		}
	}
	return n, err
}
