package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"time"

	"google.golang.org/grpc"

	"github.com/leyl1ne/WarehouseService/internal/config/app"
	certificateclient "github.com/leyl1ne/WarehouseService/internal/infra/certificateclient"
	postgresInfra "github.com/leyl1ne/WarehouseService/internal/infra/postgres"
	productclient "github.com/leyl1ne/WarehouseService/internal/infra/productclient"
	postgresRepo "github.com/leyl1ne/WarehouseService/internal/repository/postgres"
	fulfillmentservice "github.com/leyl1ne/WarehouseService/internal/service/fulfillment"
	intakeservice "github.com/leyl1ne/WarehouseService/internal/service/intake"
	warehouseservice "github.com/leyl1ne/WarehouseService/internal/service/warehouse"
	grpchandler "github.com/leyl1ne/WarehouseService/internal/transport/grpc/handler"
	grpcserver "github.com/leyl1ne/WarehouseService/internal/transport/grpc/server"
	docshandler "github.com/leyl1ne/WarehouseService/internal/transport/http/handler/docs"
	healthhandler "github.com/leyl1ne/WarehouseService/internal/transport/http/handler/health"
	intakehandler "github.com/leyl1ne/WarehouseService/internal/transport/http/handler/intake"
	warehousehandler "github.com/leyl1ne/WarehouseService/internal/transport/http/handler/warehouse"
	"github.com/leyl1ne/WarehouseService/internal/transport/http/router"
	"github.com/leyl1ne/WarehouseService/pkg/logger"
	"github.com/leyl1ne/WarehouseService/pkg/logger/zl"
)

func main() {
	cfg, err := app.LoadConfig()
	if err != nil {
		log.Fatalf("failed to load config: %v", err)
	}

	zeroLog, err := zl.NewZerologLogger(cfg.Logger)
	if err != nil {
		log.Fatalf("failed to init zero logger: %v", err)
	}

	zeroLog.Info("http server started!", logger.Field{Key: "Addr", Value: cfg.Server.HTTP.Port})
	zeroLog.Info("grpc server started!", logger.Field{Key: "Addr", Value: cfg.Server.GRPC.Port})
	zeroLog.Debug("logger debug mode enabled")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	db, err := postgresInfra.Open(ctx, cfg.Postgres)
	if err != nil {
		zeroLog.Fatal("failed to connect database", logger.Field{Key: "error", Value: err.Error()})
		os.Exit(1)
	}

	repo := postgresRepo.NewPostgresRepository(db.Pool())

	// gRPC-клиенты соседних сервисов: подключение ленивое, ошибок «сервис не запущен»
	// на старте нет — они проявятся при первом вызове.
	productClient, err := productclient.New(cfg.ProductService)
	if err != nil {
		zeroLog.Fatal("failed to create product service client", logger.Err(err))
		os.Exit(1)
	}
	defer productClient.Close()

	certificateClient, err := certificateclient.New(cfg.CertificateService)
	if err != nil {
		zeroLog.Fatal("failed to create certificate service client", logger.Err(err))
		os.Exit(1)
	}
	defer certificateClient.Close()

	warehouseSvc := warehouseservice.NewService(repo)
	fulfillmentSvc := fulfillmentservice.NewService(repo, productClient)
	intakeSvc := intakeservice.NewService(repo, fulfillmentSvc, certificateClient)

	warehouseH := warehousehandler.NewHandler(zeroLog, warehouseSvc)
	intakeH := intakehandler.NewHandler(zeroLog, intakeSvc)
	healthH := healthhandler.NewHealthHandler(cfg.App.Name, cfg.App.Version, cfg.App.Environment)
	docsH, err := docshandler.NewDocsHandler()
	if err != nil {
		zeroLog.Fatal("failed to create docs handler", logger.Err(err))
		os.Exit(1)
	}

	router := router.SetupRouter(
		zeroLog,
		router.Handlers{
			WarehouseHandler: warehouseH,
			IntakeHandler:    intakeH,
			HealthHandler:    healthH,
			DocsHandler:      docsH,
		},
		cfg.Server,
	)

	httpServer := &http.Server{
		Addr:         fmt.Sprintf(":%d", cfg.Server.HTTP.Port),
		Handler:      router.Handler(),
		ReadTimeout:  cfg.Server.HTTP.ReadTimeout,
		WriteTimeout: cfg.Server.HTTP.WriteTimeout,
	}

	grpcListener, err := net.Listen("tcp", fmt.Sprintf(":%d", cfg.Server.GRPC.Port))
	if err != nil {
		zeroLog.Fatal("failed to listen grpc port", logger.Err(err))
		os.Exit(1)
	}

	grpcSrv := grpcserver.NewServer(zeroLog, grpchandler.NewHandler(zeroLog, fulfillmentSvc, warehouseSvc))

	go func() {
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			zeroLog.Fatal("server failed", logger.Err(err))
		}
	}()

	go func() {
		if err := grpcSrv.Serve(grpcListener); err != nil {
			zeroLog.Fatal("grpc server failed", logger.Err(err))
		}
	}()

	<-ctx.Done()

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), cfg.Server.GracefulShutdown)
	defer shutdownCancel()

	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		zeroLog.Error("failed to stop server gracefully", logger.Err(err))

		if err := httpServer.Close(); err != nil {
			zeroLog.Error("forced shutdown failed", logger.Err(err))
		}
	}

	stopGRPC(grpcSrv, cfg.Server.GracefulShutdown)

	zeroLog.Info("server exiting")

	if err := db.Close(); err != nil {
		zeroLog.Error("failed to close database client", logger.Field{Key: "error", Value: err.Error()})
	}
}

// stopGRPC drains in-flight RPCs and force-stops the server when the
// graceful drain exceeds the shutdown budget.
func stopGRPC(srv *grpc.Server, budget time.Duration) {
	done := make(chan struct{})
	go func() {
		srv.GracefulStop()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(budget):
		srv.Stop()
	}
}
