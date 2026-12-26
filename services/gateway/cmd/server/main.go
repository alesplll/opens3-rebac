package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	_ "github.com/alesplll/grask/services/gateway/docs"
	"github.com/alesplll/grask/services/gateway/internal/app"
	"github.com/alesplll/grask/shared/pkg/go-kit/logger"
	"go.uber.org/zap"
)

// @title Grask Gateway
// @version 0.1.0
// @description Bucket lifecycle, object PUT/GET/HEAD/DELETE and ListObjectsV2 with S3 SigV4 headers (us-east-1). Swagger UI does not sign requests.
// @BasePath /
// @schemes http

func main() {
	configPath := flag.String("config-path", ".env", "path to config file")
	flag.Parse()
	a, err := app.NewApp(*configPath)
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := a.Run(ctx); err != nil {
		logger.Error(ctx, "Gateway stopped", zap.Error(err))
		os.Exit(1)
	}
}
