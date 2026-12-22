package interceptor

import (
	"context"
	"errors"
	"testing"

	"github.com/leyl1ne/WarehouseService/pkg/logger"
	"github.com/leyl1ne/WarehouseService/pkg/logger/zl"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func testDiscardLogger(t *testing.T) logger.Logger {
	t.Helper()

	l, err := zl.NewZerologLogger(logger.Config{Level: "debug", Format: "", Output: "discard"})
	require.NoError(t, err)
	return l
}

func TestRecoveryInterceptor(t *testing.T) {
	log := testDiscardLogger(t)
	ic := RecoveryInterceptor(log)

	panicHandler := func(ctx context.Context, req any) (any, error) {
		panic("boom")
	}

	info := &grpc.UnaryServerInfo{FullMethod: "/test/Service/Method"}

	require.NotPanics(t, func() {
		resp, err := ic(context.Background(), nil, info, panicHandler)
		assert.Nil(t, resp)
		require.Error(t, err)
		assert.Equal(t, codes.Internal, status.Code(err))
	})
}

func TestLoggerInterceptor(t *testing.T) {
	log := testDiscardLogger(t)
	ic := LoggerInterceptor(log)

	info := &grpc.UnaryServerInfo{FullMethod: "/test/Service/Method"}

	t.Run("generates request id when metadata is missing", func(t *testing.T) {
		var capturedID string

		handler := func(ctx context.Context, req any) (any, error) {
			capturedID = RequestIDFromContext(ctx)
			return "ok", nil
		}

		resp, err := ic(context.Background(), nil, info, handler)

		require.NoError(t, err)
		assert.Equal(t, "ok", resp)
		assert.NotEmpty(t, capturedID)
	})

	t.Run("propagates x-request-id from caller metadata", func(t *testing.T) {
		var capturedID string

		handler := func(ctx context.Context, req any) (any, error) {
			capturedID = RequestIDFromContext(ctx)
			return "ok", nil
		}

		md := metadata.Pairs(HeaderRequestID, "fixed-request-id")
		ctx := metadata.NewIncomingContext(context.Background(), md)

		_, err := ic(ctx, nil, info, handler)

		require.NoError(t, err)
		assert.Equal(t, "fixed-request-id", capturedID)
	})

	t.Run("passes handler error through unchanged", func(t *testing.T) {
		handlerErr := status.Error(codes.NotFound, "warehouse not found")

		handler := func(ctx context.Context, req any) (any, error) {
			return nil, handlerErr
		}

		_, err := ic(context.Background(), nil, info, handler)

		require.Error(t, err)
		assert.True(t, errors.Is(err, handlerErr))
		assert.Equal(t, codes.NotFound, status.Code(err))
	})
}
