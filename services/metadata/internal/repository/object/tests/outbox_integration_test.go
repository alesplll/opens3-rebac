//go:build integration

package tests

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/alesplll/opens3-rebac/services/metadata/internal/outbox"
	"github.com/alesplll/opens3-rebac/services/metadata/pkg/mocks"
	"github.com/alesplll/opens3-rebac/shared/pkg/go-kit/client/db/transaction"
	"github.com/alesplll/opens3-rebac/shared/pkg/go-kit/kafka"
	"github.com/gojuno/minimock/v3"
)

func (s *ObjectRepositorySuite) TestOutbox_RetryPreservesCommand() {
	ctx := s.Context()
	id, key := s.objectID("one"), s.objectKey("one")
	s.mustRecreateObjectWithoutCurrentVersion(id, key)
	version, _, err := s.repo.InsertVersion(ctx, id, s.blobID("one"), 5, "tag", "text/plain")
	s.Require().NoError(err)
	s.Require().NoError(s.repo.SetCurrentVersion(ctx, id, version))
	_, err = s.repo.Delete(ctx, s.bucketName(), key, "")
	s.Require().NoError(err)
	producer := mocks.NewProducerMock(minimock.NewController(s.T()))
	offline := errors.New("offline")
	var payloads []string
	producer.SendMock.Set(func(_ context.Context, key, value []byte, _ kafka.PrettyDecoder) error {
		s.Equal(id, string(key))
		payloads = append(payloads, string(value))
		if len(payloads) == 1 {
			return offline
		}
		return nil
	})
	relay := outbox.Relay{DB: s.client.DB(), Transactions: transaction.NewTransactionManager(s.client.DB()), Producer: producer}
	sent, err := relay.PublishOne(ctx)
	s.ErrorIs(err, offline)
	s.False(sent)
	s.Equal(int64(1), s.MustCount("object_delete_outbox"))
	sent, err = relay.PublishOne(ctx)
	s.Require().NoError(err)
	s.True(sent)
	s.Equal(int64(0), s.MustCount("object_delete_outbox"))
	s.Require().Len(payloads, 2)
	s.Equal(payloads[0], payloads[1])
	var event map[string]any
	s.Require().NoError(json.Unmarshal([]byte(payloads[0]), &event))
	s.NotEmpty(event["event_id"])
	s.Equal(id, event["generation"])
	s.Equal(version, event["version_id"])
	s.Equal(s.blobID("one"), event["blob_id"])
	s.Equal(true, event["retire_object"])
}
