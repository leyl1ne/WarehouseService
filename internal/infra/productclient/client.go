package productclient

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	productv1 "github.com/leyl1ne/WarehouseService/api/proto/product/v1"
	zonemodel "github.com/leyl1ne/WarehouseService/internal/model/zone"
	"github.com/leyl1ne/WarehouseService/internal/service"
	fulfillmentservice "github.com/leyl1ne/WarehouseService/internal/service/fulfillment"
)

// Client — gRPC-клиент ProductService (контракт ProductService/product.proto).
// WarehouseService нужен только GetProduct: категория и требования к хранению товара.
type Client struct {
	conn    *grpc.ClientConn
	client  productv1.ProductServiceClient
	timeout time.Duration
}

// Проверяем на этапе компиляции, что клиент реализует порт сервисного слоя.
var _ fulfillmentservice.ProductProvider = (*Client)(nil)

func New(cfg Config) (*Client, error) {
	const op = "infra.productclient.New"

	conn, err := grpc.NewClient(
		net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		return nil, fmt.Errorf("%s: create connection: %w", op, err)
	}

	return &Client{
		conn:    conn,
		client:  productv1.NewProductServiceClient(conn),
		timeout: cfg.Timeout,
	}, nil
}

func (c *Client) Close() error {
	return c.conn.Close()
}

// GetProduct реализует fulfillmentservice.ProductProvider.
// NotFound → service.ErrProductNotFound, любые другие ошибки gRPC (сервис недоступен,
// таймаут) → service.ErrProductServiceUnavailable.
func (c *Client) GetProduct(ctx context.Context, productID uuid.UUID) (*fulfillmentservice.ProductInfo, error) {
	const op = "infra.productclient.GetProduct"

	ctxTimeout, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	resp, err := c.client.GetProduct(ctxTimeout, &productv1.GetProductRequest{
		ProductId: productID.String(),
	})
	if err != nil {
		return nil, mapError(op, err, service.ErrProductServiceUnavailable)
	}

	id, err := uuid.Parse(resp.GetId())
	if err != nil {
		return nil, fmt.Errorf("%s: invalid product id in response: %w", op, err)
	}

	companyID, err := uuid.Parse(resp.GetCompanyId())
	if err != nil {
		return nil, fmt.Errorf("%s: invalid company id in response: %w", op, err)
	}

	// Категория nullable — в контракте пустая строка, если категории нет.
	var categoryID *uuid.UUID
	if raw := resp.GetCategoryId(); raw != "" {
		parsed, err := uuid.Parse(raw)
		if err != nil {
			return nil, fmt.Errorf("%s: invalid category id in response: %w", op, err)
		}
		categoryID = &parsed
	}

	return &fulfillmentservice.ProductInfo{
		ID:              id,
		CompanyID:       companyID,
		CategoryID:      categoryID,
		TemperatureZone: temperatureZoneFromProto(resp.GetStorageRequirements().GetTemperatureZone()),
	}, nil
}

func temperatureZoneFromProto(z productv1.TemperatureZone) zonemodel.TemperatureZone {
	switch z {
	case productv1.TemperatureZone_TEMPERATURE_ZONE_FROZEN:
		return zonemodel.TemperatureZoneFrozen
	case productv1.TemperatureZone_TEMPERATURE_ZONE_CHILLED:
		return zonemodel.TemperatureZoneChilled
	case productv1.TemperatureZone_TEMPERATURE_ZONE_AMBIENT:
		return zonemodel.TemperatureZoneAmbient
	case productv1.TemperatureZone_TEMPERATURE_ZONE_HOT:
		return zonemodel.TemperatureZoneHot
	default:
		// Требования к хранению не заданы.
		return ""
	}
}

// mapError переводит gRPC-ошибку соседнего сервиса в ошибку сервисного слоя:
// NotFound — сущность не существует, всё остальное — сервис недоступен.
func mapError(op string, err error, unavailable error) error {
	if status.Code(err) == codes.NotFound {
		return fmt.Errorf("%s: %w", op, service.ErrProductNotFound)
	}

	return fmt.Errorf("%s: %s: %w", op, status.Convert(err).Message(), unavailable)
}
