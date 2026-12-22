package server

import (
	"google.golang.org/grpc"

	warehousev1 "github.com/leyl1ne/WarehouseService/api/proto/warehouse/v1"
	grpchandler "github.com/leyl1ne/WarehouseService/internal/transport/grpc/handler"
	"github.com/leyl1ne/WarehouseService/internal/transport/grpc/interceptor"
	"github.com/leyl1ne/WarehouseService/pkg/logger"
)

// NewServer builds the WarehouseService gRPC server with recovery and logging interceptors.
// Recovery is the outermost interceptor so that panics in logging and handlers are both caught.
func NewServer(log logger.Logger, warehouseHandler *grpchandler.Handler) *grpc.Server {
	grpcServer := grpc.NewServer(
		grpc.ChainUnaryInterceptor(
			interceptor.RecoveryInterceptor(log),
			interceptor.LoggerInterceptor(log),
		),
	)

	warehousev1.RegisterWarehouseServiceServer(grpcServer, warehouseHandler)

	return grpcServer
}
