//go:build integration

package tests

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/alesplll/grask/services/metadata/internal/outbox"
	"github.com/alesplll/grask/services/metadata/pkg/mocks"
	"github.com/alesplll/grask/shared/pkg/go-kit/client/db/transaction"
	"github.com/alesplll/grask/shared/pkg/go-kit/kafka"
	"github.com/gojuno/minimock/v3"
)

func (s *BucketRepositorySuite) TestBucketOutbox_RetryAfterNameReuse() {
	ctx := s.Context()
	id, name, owner := s.bucketID("old"), s.bucketName("shared"), s.ownerID("old")
	s.mustRecreateBucket(id, name, owner)
	tx := transaction.NewTransactionManager(s.client.DB())
	s.Require().NoError(tx.ReadCommitted(ctx, func(ctx context.Context) error { return s.repo.Delete(ctx, name, owner, id) }))
	s.mustRecreateBucket(s.bucketID("new"), name, s.ownerID("new"))
	producer := mocks.NewProducerMock(minimock.NewController(s.T()))
	offline := errors.New("lost acknowledgement")
	var payloads []string
	producer.SendMock.Set(func(_ context.Context, key, value []byte, _ kafka.PrettyDecoder) error {
		s.Equal(id, string(key))
		payloads = append(payloads, string(value))
		if len(payloads) == 1 {
			return offline
		}
		return nil
	})
	relay := outbox.Relay{DB: s.client.DB(), Transactions: tx, Producer: producer, BucketDeletes: true}
	sent, err := relay.PublishOne(ctx)
	s.ErrorIs(err, offline)
	s.False(sent)
	s.Equal(int64(1), s.MustCount("bucket_delete_outbox"))
	sent, err = relay.PublishOne(ctx)
	s.Require().NoError(err)
	s.True(sent)
	s.Require().Len(payloads, 2)
	s.Equal(payloads[0], payloads[1])
	var event map[string]string
	s.Require().NoError(json.Unmarshal([]byte(payloads[0]), &event))
	s.NotEmpty(event["event_id"])
	s.Equal(id, event["generation"])
	s.Equal(id, event["bucket_id"])
	s.Equal(name, event["bucket_name"])
	sent, err = relay.PublishOne(ctx)
	s.NoError(err)
	s.False(sent)
	b, err := s.repo.Get(ctx, name)
	s.Require().NoError(err)
	s.Equal(s.bucketID("new"), b.ID)
}
