package productclient_test

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	productv1 "github.com/leyl1ne/WarehouseService/api/proto/product/v1"
	"github.com/leyl1ne/WarehouseService/internal/infra/productclient"
	zonemodel "github.com/leyl1ne/WarehouseService/internal/model/zone"
	"github.com/leyl1ne/WarehouseService/internal/service"
)

// fakeProductServer — ProductService на время теста: отвечает на GetProduct заглушкой.
type fakeProductServer struct {
	productv1.UnimplementedProductServiceServer

	getProduct func(ctx context.Context, req *productv1.GetProductRequest) (*productv1.ProductResponse, error)
}

func (s *fakeProductServer) GetProduct(ctx context.Context, req *productv1.GetProductRequest) (*productv1.ProductResponse, error) {
	return s.getProduct(ctx, req)
}

// newClient поднимает in-process gRPC-сервер и подключает к нему клиент.
func newClient(
	t *testing.T,
	timeout time.Duration,
	getProduct func(ctx context.Context, req *productv1.GetProductRequest) (*productv1.ProductResponse, error),
) *productclient.Client {
	t.Helper()

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	srv := grpc.NewServer()
	productv1.RegisterProductServiceServer(srv, &fakeProductServer{getProduct: getProduct})

	go func() {
		_ = srv.Serve(lis)
	}()
	t.Cleanup(srv.Stop)

	addr := lis.Addr().(*net.TCPAddr)

	client, err := productclient.New(productclient.Config{Host: addr.IP.String(), Port: addr.Port, Timeout: timeout})
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = client.Close()
	})

	return client
}

func Test_Client_GetProduct(t *testing.T) {
	t.Run("success — category and storage zone are mapped", func(t *testing.T) {
		productID, companyID, categoryID := uuid.New(), uuid.New(), uuid.New()

		client := newClient(t, time.Second, func(_ context.Context, req *productv1.GetProductRequest) (*productv1.ProductResponse, error) {
			assert.Equal(t, productID.String(), req.GetProductId())

			return &productv1.ProductResponse{
				Id:         productID.String(),
				CompanyId:  companyID.String(),
				CategoryId: categoryID.String(),
				Name:       "Apples",
				StorageRequirements: &productv1.StorageRequirements{
					TemperatureZone: productv1.TemperatureZone_TEMPERATURE_ZONE_CHILLED,
				},
			}, nil
		})

		product, err := client.GetProduct(context.Background(), productID)

		require.NoError(t, err)
		assert.Equal(t, productID, product.ID)
		assert.Equal(t, companyID, product.CompanyID)
		require.NotNil(t, product.CategoryID)
		assert.Equal(t, categoryID, *product.CategoryID)
		assert.Equal(t, zonemodel.TemperatureZoneChilled, product.TemperatureZone)
	})

	for _, tc := range []struct {
		name     string
		proto    productv1.TemperatureZone
		expected zonemodel.TemperatureZone
	}{
		{name: "frozen", proto: productv1.TemperatureZone_TEMPERATURE_ZONE_FROZEN, expected: zonemodel.TemperatureZoneFrozen},
		{name: "chilled", proto: productv1.TemperatureZone_TEMPERATURE_ZONE_CHILLED, expected: zonemodel.TemperatureZoneChilled},
		{name: "ambient", proto: productv1.TemperatureZone_TEMPERATURE_ZONE_AMBIENT, expected: zonemodel.TemperatureZoneAmbient},
		{name: "hot", proto: productv1.TemperatureZone_TEMPERATURE_ZONE_HOT, expected: zonemodel.TemperatureZoneHot},
		{name: "unspecified — no storage requirements", proto: productv1.TemperatureZone_TEMPERATURE_ZONE_UNSPECIFIED, expected: ""},
	} {
		t.Run("storage zone — "+tc.name, func(t *testing.T) {
			productID := uuid.New()

			client := newClient(t, time.Second, func(context.Context, *productv1.GetProductRequest) (*productv1.ProductResponse, error) {
				return &productv1.ProductResponse{
					Id:                  productID.String(),
					CompanyId:           uuid.NewString(),
					StorageRequirements: &productv1.StorageRequirements{TemperatureZone: tc.proto},
				}, nil
			})

			product, err := client.GetProduct(context.Background(), productID)

			require.NoError(t, err)
			assert.Equal(t, tc.expected, product.TemperatureZone)
		})
	}

	t.Run("product without category and storage requirements", func(t *testing.T) {
		productID := uuid.New()

		client := newClient(t, time.Second, func(context.Context, *productv1.GetProductRequest) (*productv1.ProductResponse, error) {
			return &productv1.ProductResponse{Id: productID.String(), CompanyId: uuid.NewString()}, nil
		})

		product, err := client.GetProduct(context.Background(), productID)

		require.NoError(t, err)
		assert.Nil(t, product.CategoryID)
		assert.Empty(t, product.TemperatureZone)
	})

	t.Run("product not found", func(t *testing.T) {
		client := newClient(t, time.Second, func(context.Context, *productv1.GetProductRequest) (*productv1.ProductResponse, error) {
			return nil, status.Error(codes.NotFound, "product not found")
		})

		product, err := client.GetProduct(context.Background(), uuid.New())

		require.ErrorIs(t, err, service.ErrProductNotFound)
		assert.Nil(t, product)
	})

	for _, tc := range []struct {
		name string
		code codes.Code
	}{
		{name: "invalid argument", code: codes.InvalidArgument},
		{name: "internal error", code: codes.Internal},
		{name: "service unavailable", code: codes.Unavailable},
		{name: "deadline exceeded", code: codes.DeadlineExceeded},
	} {
		t.Run("grpc error — "+tc.name+" is reported as unavailable", func(t *testing.T) {
			client := newClient(t, time.Second, func(context.Context, *productv1.GetProductRequest) (*productv1.ProductResponse, error) {
				return nil, status.Error(tc.code, "upstream failure")
			})

			product, err := client.GetProduct(context.Background(), uuid.New())

			require.ErrorIs(t, err, service.ErrProductServiceUnavailable)
			assert.NotErrorIs(t, err, service.ErrProductNotFound)
			assert.Nil(t, product)
		})
	}

	t.Run("server does not answer in time", func(t *testing.T) {
		client := newClient(t, 100*time.Millisecond, func(ctx context.Context, _ *productv1.GetProductRequest) (*productv1.ProductResponse, error) {
			<-ctx.Done()

			return nil, ctx.Err()
		})

		product, err := client.GetProduct(context.Background(), uuid.New())

		require.ErrorIs(t, err, service.ErrProductServiceUnavailable)
		assert.Nil(t, product)
	})

	t.Run("nothing is listening on the address", func(t *testing.T) {
		lis, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		addr := lis.Addr().(*net.TCPAddr)
		require.NoError(t, lis.Close())

		client, err := productclient.New(productclient.Config{Host: addr.IP.String(), Port: addr.Port, Timeout: time.Second})
		require.NoError(t, err)
		t.Cleanup(func() {
			_ = client.Close()
		})

		product, err := client.GetProduct(context.Background(), uuid.New())

		require.ErrorIs(t, err, service.ErrProductServiceUnavailable)
		assert.Nil(t, product)
	})

	for _, tc := range []struct {
		name    string
		product *productv1.ProductResponse
	}{
		{name: "id", product: &productv1.ProductResponse{Id: "not-a-uuid", CompanyId: uuid.NewString()}},
		{name: "company_id", product: &productv1.ProductResponse{Id: uuid.NewString(), CompanyId: "not-a-uuid"}},
		{name: "category_id", product: &productv1.ProductResponse{Id: uuid.NewString(), CompanyId: uuid.NewString(), CategoryId: "not-a-uuid"}},
	} {
		t.Run("malformed response — invalid "+tc.name, func(t *testing.T) {
			client := newClient(t, time.Second, func(context.Context, *productv1.GetProductRequest) (*productv1.ProductResponse, error) {
				return tc.product, nil
			})

			product, err := client.GetProduct(context.Background(), uuid.New())

			require.Error(t, err)
			assert.NotErrorIs(t, err, service.ErrProductServiceUnavailable)
			assert.NotErrorIs(t, err, service.ErrProductNotFound)
			assert.Nil(t, product)
		})
	}
}
