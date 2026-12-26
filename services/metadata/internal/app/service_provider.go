package app

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/IBM/sarama"
	"github.com/alesplll/grask/services/metadata/internal/config"
	metadataHandler "github.com/alesplll/grask/services/metadata/internal/handler/metadata"
	"github.com/alesplll/grask/services/metadata/internal/outbox"
	"github.com/alesplll/grask/services/metadata/internal/repository"
	bucketRepo "github.com/alesplll/grask/services/metadata/internal/repository/bucket"
	objectRepo "github.com/alesplll/grask/services/metadata/internal/repository/object"
	"github.com/alesplll/grask/services/metadata/internal/service"
	bucketSvc "github.com/alesplll/grask/services/metadata/internal/service/bucket"
	objectSvc "github.com/alesplll/grask/services/metadata/internal/service/object"
	"github.com/alesplll/grask/shared/pkg/go-kit/client/db"
	"github.com/alesplll/grask/shared/pkg/go-kit/client/db/pg"
	"github.com/alesplll/grask/shared/pkg/go-kit/client/db/transaction"
	"github.com/alesplll/grask/shared/pkg/go-kit/closer"
	"github.com/alesplll/grask/shared/pkg/go-kit/kafka"
	kafkaProducer "github.com/alesplll/grask/shared/pkg/go-kit/kafka/producer"
	"github.com/alesplll/grask/shared/pkg/go-kit/logger"
	metadatav1 "github.com/alesplll/grask/shared/pkg/go/metadata/v1"
	"go.uber.org/zap"
)

type serviceProvider struct {
	pgClient     db.Client
	txManager    db.TxManager
	saramaClient sarama.Client
	syncProducer sarama.SyncProducer

	bucketRepository repository.BucketRepository
	objectRepository repository.ObjectRepository

	objectDeletedProducer kafka.Producer
	bucketDeletedProducer kafka.Producer

	bucketService service.BucketService
	objectService service.ObjectService

	metadataHandler metadatav1.MetadataServiceServer
}

func newServiceProvider() *serviceProvider {
	return &serviceProvider{}
}

func (s *serviceProvider) PGClient(ctx context.Context) db.Client {
	if s.pgClient == nil {
		client, err := pg.NewPGClient(ctx, logger.Logger(), config.AppConfig().PG)
		if err != nil {
			panic(err)
		}

		if err := client.DB().Ping(ctx); err != nil {
			panic(err)
		}

		closer.AddNamed("PGClient", func(ctx context.Context) error {
			return client.Close()
		})

		s.pgClient = client
	}

	return s.pgClient
}

func (s *serviceProvider) TxManager(ctx context.Context) db.TxManager {
	if s.txManager == nil {
		s.txManager = transaction.NewTransactionManager(s.PGClient(ctx).DB())
	}

	return s.txManager
}

func (s *serviceProvider) SaramaClient(_ context.Context) sarama.Client {
	if s.saramaClient == nil {
		brokers := strings.Split(config.AppConfig().Kafka.BootstrapServers(), ",")

		cfg := sarama.NewConfig()
		cfg.Producer.RequiredAcks = sarama.WaitForAll
		cfg.Producer.Return.Successes = true
		cfg.Producer.Return.Errors = true

		client, err := sarama.NewClient(brokers, cfg)
		if err != nil {
			panic(err)
		}

		closer.AddNamed("SaramaClient", func(_ context.Context) error {
			return client.Close()
		})

		s.saramaClient = client
	}

	return s.saramaClient
}

func (s *serviceProvider) SyncProducer(ctx context.Context) sarama.SyncProducer {
	if s.syncProducer == nil {
		p, err := sarama.NewSyncProducerFromClient(s.SaramaClient(ctx))
		if err != nil {
			panic(err)
		}

		s.syncProducer = p
	}

	return s.syncProducer
}

func (s *serviceProvider) ObjectDeletedProducer(ctx context.Context) kafka.Producer {
	if s.objectDeletedProducer == nil {
		s.objectDeletedProducer = kafkaProducer.NewProducer(
			s.SyncProducer(ctx),
			config.AppConfig().Kafka.ObjectDeletedTopic(),
			logger.Logger(),
		)
	}

	return s.objectDeletedProducer
}

func (s *serviceProvider) BucketDeletedProducer(ctx context.Context) kafka.Producer {
	if s.bucketDeletedProducer == nil {
		s.bucketDeletedProducer = kafkaProducer.NewProducer(
			s.SyncProducer(ctx),
			config.AppConfig().Kafka.BucketDeletedTopic(),
			logger.Logger(),
		)
	}

	return s.bucketDeletedProducer
}

func (s *serviceProvider) BucketRepository(ctx context.Context) repository.BucketRepository {
	if s.bucketRepository == nil {
		s.bucketRepository = bucketRepo.NewRepository(s.PGClient(ctx))
	}

	return s.bucketRepository
}

func (s *serviceProvider) ObjectRepository(ctx context.Context) repository.ObjectRepository {
	if s.objectRepository == nil {
		s.objectRepository = objectRepo.NewRepository(s.PGClient(ctx))
	}

	return s.objectRepository
}

func (s *serviceProvider) BucketService(ctx context.Context) service.BucketService {
	if s.bucketService == nil {
		s.bucketService = bucketSvc.NewService(
			s.BucketRepository(ctx),
			s.TxManager(ctx),
		)
	}

	return s.bucketService
}

func (s *serviceProvider) ObjectService(ctx context.Context) service.ObjectService {
	if s.objectService == nil {
		s.objectService = objectSvc.NewService(
			s.ObjectRepository(ctx),
			s.TxManager(ctx),
			s.PGClient(ctx),
			s.SaramaClient(ctx),
		)
	}

	return s.objectService
}

func (s *serviceProvider) UploadHandler(ctx context.Context) metadatav1.UploadServiceServer {
	return metadataHandler.NewUploadHandler(s.PGClient(ctx).DB(), s.TxManager(ctx), s.ObjectRepository(ctx), s.MetadataHandler(ctx))
}

func (s *serviceProvider) MetadataHandler(ctx context.Context) metadatav1.MetadataServiceServer {
	if s.metadataHandler == nil {
		s.metadataHandler = metadataHandler.NewHandler(
			s.BucketService(ctx),
			s.ObjectService(ctx),
			objectSvc.AccessService{Catalog: objectRepo.AccessRepository{DB: s.PGClient(ctx).DB()}, Objects: s.ObjectRepository(ctx), Tx: s.TxManager(ctx)},
		)
	}

	return s.metadataHandler
}

func (s *serviceProvider) startDeleteRelay(ctx context.Context) {
	database, tx := s.PGClient(ctx).DB(), s.TxManager(ctx)
	objects := outbox.Relay{DB: database, Transactions: tx, Producer: s.ObjectDeletedProducer(ctx)}
	buckets := outbox.Relay{DB: database, Transactions: tx, Producer: s.BucketDeletedProducer(ctx), BucketDeletes: true}
	runCtx, cancel := context.WithCancel(ctx)
	var workers sync.WaitGroup
	workers.Go(func() { objects.Run(runCtx) })
	workers.Go(func() { buckets.Run(runCtx) })
	workers.Go(func() {
		journal := objectRepo.UploadJournal{DB: database}
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for runCtx.Err() == nil {
			if err := journal.ExpirePending(runCtx); err != nil && runCtx.Err() == nil {
				logger.Error(runCtx, "expire pending uploads", zap.Error(err))
			}
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
			}
		}
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		workers.Wait()
	}()
	closer.AddNamed("DeleteRelayAndProducer", func(shutdown context.Context) error {
		cancel()
		select {
		case <-done:
			return s.syncProducer.Close()
		case <-shutdown.Done():
			return shutdown.Err()
		}
	})
}
