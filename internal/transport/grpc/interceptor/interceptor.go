package interceptor

import (
	"context"
	"fmt"
	"runtime/debug"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/leyl1ne/WarehouseService/pkg/logger"
)

const (
	// HeaderRequestID is the metadata key used to correlate gRPC calls with the caller's request.
	HeaderRequestID = "x-request-id"
)

type contextKey string

const requestIDContextKey contextKey = "request_id"

// RequestIDFromContext returns the request id propagated by LoggerInterceptor.
func RequestIDFromContext(ctx context.Context) string {
	val := ctx.Value(requestIDContextKey)
	if val == nil {
		return ""
	}

	id, ok := val.(string)
	if !ok {
		return ""
	}

	return id
}

// RecoveryInterceptor converts a panic inside a handler into codes.Internal
// so that a single broken call does not bring the whole server down.
func RecoveryInterceptor(log logger.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (resp any, err error) {
		defer func() {
			if r := recover(); r != nil {
				log.Error("panic recovered",
					logger.Field{Key: "component", Value: "interceptor/recovery"},
					logger.Field{Key: "method", Value: info.FullMethod},
					logger.Field{Key: "error", Value: fmt.Sprintf("%v", r)},
					logger.Field{Key: "stack", Value: string(debug.Stack())},
				)

				resp = nil
				err = status.Error(codes.Internal, "internal error")
			}
		}()

		return handler(ctx, req)
	}
}

// LoggerInterceptor propagates x-request-id (taken from the caller metadata or generated),
// puts it into the request context and logs the completed call with its status code and latency.
func LoggerInterceptor(log logger.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		requestID := requestIDFromMetadata(ctx)
		if requestID == "" {
			requestID = uuid.NewString()
		}

		_ = grpc.SetTrailer(ctx, metadata.Pairs(HeaderRequestID, requestID))

		ctx = context.WithValue(ctx, requestIDContextKey, requestID)

		reqLogger := log.With(
			logger.Field{Key: "component", Value: "interceptor/logger"},
			logger.Field{Key: "request_id", Value: requestID},
			logger.Field{Key: "method", Value: info.FullMethod},
		)

		start := time.Now()

		resp, err := handler(ctx, req)

		reqLogger.Info("request completed",
			logger.Field{Key: "code", Value: status.Code(err).String()},
			logger.Field{Key: "latency", Value: time.Since(start).String()},
		)

		return resp, err
	}
}

func requestIDFromMetadata(ctx context.Context) string {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return ""
	}

	values := md.Get(HeaderRequestID)
	if len(values) == 0 {
		return ""
	}

	return values[0]
}
