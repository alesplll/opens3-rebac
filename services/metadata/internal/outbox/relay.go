// Package outbox delivers committed deletion events at least once.
package outbox

import (
	"context"
	"errors"
	"time"

	"github.com/alesplll/grask/shared/pkg/go-kit/client/db"
	"github.com/alesplll/grask/shared/pkg/go-kit/kafka"
	"github.com/alesplll/grask/shared/pkg/go-kit/logger"
	"github.com/jackc/pgx/v4"
	"go.uber.org/zap"
)

type Relay struct {
	DB            db.DB
	Transactions  db.TxManager
	Producer      kafka.Producer
	BucketDeletes bool
}

// PublishOne locks only the queued command, never the object being deleted.
// A lost ACK or a failed commit replays the same event_id.
func (r Relay) PublishOne(ctx context.Context) (bool, error) {
	sent := false
	err := r.Transactions.ReadCommitted(ctx, func(ctx context.Context) error {
		var eventID, resourceID, payload string
		q, ack := r.statements()
		err := r.DB.QueryRowContext(ctx, q).Scan(&eventID, &resourceID, &payload)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if err = r.Producer.Send(ctx, []byte(resourceID), []byte(payload), nil); err != nil {
			return err
		}
		_, err = r.DB.ExecContext(ctx, ack, eventID)
		sent = err == nil
		return err
	})
	return sent && err == nil, err
}

func (r Relay) Run(ctx context.Context) {
	for ctx.Err() == nil {
		sent, err := r.PublishOne(ctx)
		if sent {
			continue
		}
		delay := 500 * time.Millisecond
		if err != nil {
			logger.Error(ctx, "delete outbox delivery failed", zap.Error(err))
			delay = 2 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

// Each topic has its own queue so unavailable consumers cannot block the other relay.
func (r Relay) statements() (db.Query, db.Query) {
	if r.BucketDeletes {
		return db.Query{Name: "bucket_outbox:claim", QueryRaw: `
 SELECT event_id::text, bucket_id::text,
        json_build_object('event_id', event_id, 'bucket_id', bucket_id,
          'generation', bucket_id, 'bucket_name', bucket_name)::text
 FROM bucket_delete_outbox
 ORDER BY created_at, event_id LIMIT 1 FOR UPDATE SKIP LOCKED`},
			db.Query{Name: "bucket_outbox:ack", QueryRaw: "DELETE FROM bucket_delete_outbox WHERE event_id=$1"}
	}
	return db.Query{Name: "outbox:claim", QueryRaw: `
 SELECT event_id::text, object_id::text,
        json_build_object('event_id', event_id, 'object_id', object_id,
          'generation', object_id, 'version_id', version_id,
          'blob_id', blob_id, 'retire_object', retire_object)::text
 FROM object_delete_outbox
 ORDER BY created_at, event_id LIMIT 1 FOR UPDATE SKIP LOCKED`},
		db.Query{Name: "outbox:ack", QueryRaw: "DELETE FROM object_delete_outbox WHERE event_id=$1"}
}
