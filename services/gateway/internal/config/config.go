package config

import (
	"errors"
	"os"

	"github.com/alesplll/grask/services/gateway/internal/config/env"
	"github.com/alesplll/grask/services/gateway/internal/sigv4"
	envparse "github.com/caarlos0/env/v11"
	"github.com/joho/godotenv"
)

type Config struct {
	Keys           sigv4.Keys
	AuthAddress    string
	AuthZAddress   string
	QuotaAddress   string
	MaxObjectBytes int64
	HTTP           HTTPConfig
	Metadata       MetadataClientConfig
	Storage        StorageClientConfig
	Logger         LoggerConfig
	Tracing        TracingConfig
	Metrics        MetricsConfig
}

// Load uses the process environment and, when present, a local .env file.
func Load(path ...string) (*Config, error) {
	if err := godotenv.Load(path...); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	httpConfig, err := env.NewHTTPConfig()
	if err != nil {
		return nil, err
	}
	metadataConfig, err := env.NewMetadataConfig()
	if err != nil {
		return nil, err
	}
	storageConfig, err := env.NewStorageConfig()
	if err != nil {
		return nil, err
	}
	loggerConfig, err := env.NewLoggerConfig()
	if err != nil {
		return nil, err
	}
	tracingConfig, err := env.NewTracingConfig()
	if err != nil {
		return nil, err
	}
	metricsConfig, err := env.NewMetricsConfig()
	if err != nil {
		return nil, err
	}
	var gateway struct {
		AuthAddress    string `env:"AUTH_GRPC_ADDR" envDefault:"localhost:50050"`
		AuthZAddress   string `env:"AUTHZ_GRPC_ADDR" envDefault:"localhost:50051"`
		QuotaAddress   string `env:"QUOTA_GRPC_ADDR" envDefault:"localhost:50055"`
		MaxObjectBytes int64  `env:"GATEWAY_MAX_OBJECT_BYTES" envDefault:"5368709120"`
	}
	if err := envparse.Parse(&gateway); err != nil {
		return nil, err
	}
	if gateway.MaxObjectBytes <= 0 || gateway.MaxObjectBytes > 5<<30 {
		return nil, errors.New("GATEWAY_MAX_OBJECT_BYTES must be between 1 and 5368709120")
	}
	keys, err := sigv4.ParseKeys(os.Getenv("GATEWAY_KEYS"))
	if err != nil {
		return nil, err
	}
	return &Config{
		Keys:           keys,
		QuotaAddress:   gateway.QuotaAddress,
		AuthAddress:    gateway.AuthAddress,
		AuthZAddress:   gateway.AuthZAddress,
		MaxObjectBytes: gateway.MaxObjectBytes,
		HTTP:           httpConfig,
		Metadata:       metadataConfig,
		Storage:        storageConfig,
		Logger:         loggerConfig,
		Tracing:        tracingConfig,
		Metrics:        metricsConfig,
	}, nil
}
