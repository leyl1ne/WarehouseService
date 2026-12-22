package handler_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	warehousev1 "github.com/leyl1ne/WarehouseService/api/proto/warehouse/v1"
	zonemodel "github.com/leyl1ne/WarehouseService/internal/model/zone"
	"github.com/leyl1ne/WarehouseService/internal/service"
	fulfillmentservice "github.com/leyl1ne/WarehouseService/internal/service/fulfillment"
	warehouseservice "github.com/leyl1ne/WarehouseService/internal/service/warehouse"
	grpchandler "github.com/leyl1ne/WarehouseService/internal/transport/grpc/handler"
	"github.com/leyl1ne/WarehouseService/internal/transport/grpc/handler/mocks"
	"github.com/leyl1ne/WarehouseService/pkg/logger"
	"github.com/leyl1ne/WarehouseService/pkg/logger/zl"
)

func testDiscardLogger(t *testing.T) logger.Logger {
	t.Helper()

	l, err := zl.NewZerologLogger(logger.Config{Level: "debug", Format: "", Output: "discard"})
	require.NoError(t, err)
	return l
}

func float64Ptr(v float64) *float64 {
	return &v
}

func newHandler(t *testing.T, fulfillment *mocks.FulfillmentService, warehouse *mocks.WarehouseService) *grpchandler.Handler {
	t.Helper()

	return grpchandler.NewHandler(testDiscardLogger(t), fulfillment, warehouse)
}

func requireGRPCCode(t *testing.T, err error, code codes.Code) {
	t.Helper()

	require.Error(t, err)
	assert.Equal(t, code, status.Code(err))
}

func sampleSuggestion() fulfillmentservice.Suggestion {
	return fulfillmentservice.Suggestion{
		WarehouseID:        uuid.New(),
		WarehouseCompanyID: uuid.New(),
		Name:               "ColdHub Moscow",
		Address:            "Lenina 1",
		City:               "Moscow",
		ZoneID:             uuid.New(),
		TemperatureZone:    zonemodel.TemperatureZoneChilled,
		FreeCapacity:       750.5,
		DistanceKm:         float64Ptr(12.35),
	}
}

// --- FindWarehousesForProduct ---

func TestHandler_FindWarehousesForProduct(t *testing.T) {
	t.Run("success — maps all fields to proto", func(t *testing.T) {
		suggestion := sampleSuggestion()

		mockFulfillment := mocks.NewFulfillmentService(t)
		mockFulfillment.On("FindWarehousesForProduct", mock.Anything, mock.Anything).
			Return([]fulfillmentservice.Suggestion{suggestion}, nil).
			Once()

		h := newHandler(t, mockFulfillment, mocks.NewWarehouseService(t))
		resp, err := h.FindWarehousesForProduct(context.Background(), &warehousev1.FindWarehousesForProductRequest{
			RequestId: uuid.NewString(),
			ProductId: uuid.NewString(),
			Quantity:  120,
		})

		require.NoError(t, err)
		require.Len(t, resp.Suggestions, 1)

		got := resp.Suggestions[0]
		assert.Equal(t, suggestion.WarehouseID.String(), got.WarehouseId)
		assert.Equal(t, suggestion.WarehouseCompanyID.String(), got.WarehouseCompanyId)
		assert.Equal(t, "ColdHub Moscow", got.Name)
		assert.Equal(t, "Lenina 1", got.Address)
		assert.Equal(t, "Moscow", got.City)
		assert.Equal(t, suggestion.ZoneID.String(), got.ZoneId)
		assert.Equal(t, warehousev1.TemperatureZone_TEMPERATURE_ZONE_CHILLED, got.TemperatureZone)
		assert.Equal(t, 750.5, got.FreeCapacity)
		require.NotNil(t, got.DistanceKm)
		assert.Equal(t, 12.35, *got.DistanceKm)
	})

	t.Run("success — distance is omitted without coordinates", func(t *testing.T) {
		suggestion := sampleSuggestion()
		suggestion.DistanceKm = nil

		mockFulfillment := mocks.NewFulfillmentService(t)
		mockFulfillment.On("FindWarehousesForProduct", mock.Anything, mock.Anything).
			Return([]fulfillmentservice.Suggestion{suggestion}, nil).
			Once()

		h := newHandler(t, mockFulfillment, mocks.NewWarehouseService(t))
		resp, err := h.FindWarehousesForProduct(context.Background(), &warehousev1.FindWarehousesForProductRequest{
			ProductId: uuid.NewString(),
			Quantity:  120,
		})

		require.NoError(t, err)
		require.Len(t, resp.Suggestions, 1)
		assert.Nil(t, resp.Suggestions[0].DistanceKm)
	})

	t.Run("request is mapped to the service input", func(t *testing.T) {
		productID := uuid.New()
		zone := zonemodel.TemperatureZoneFrozen

		mockFulfillment := mocks.NewFulfillmentService(t)
		mockFulfillment.On("FindWarehousesForProduct", mock.Anything, mock.MatchedBy(func(in fulfillmentservice.FindWarehousesForProductInput) bool {
			return in.ProductID == productID && in.Quantity == 120 &&
				in.RequiredZone != nil && *in.RequiredZone == zone &&
				in.Location != nil && in.Location.Lat == 55.7558 && in.Location.Lon == 37.6173
		})).Return([]fulfillmentservice.Suggestion{}, nil).Once()

		h := newHandler(t, mockFulfillment, mocks.NewWarehouseService(t))
		resp, err := h.FindWarehousesForProduct(context.Background(), &warehousev1.FindWarehousesForProductRequest{
			ProductId:    productID.String(),
			Quantity:     120,
			RequiredZone: warehousev1.TemperatureZone_TEMPERATURE_ZONE_FROZEN,
			BuyerLat:     float64Ptr(55.7558),
			BuyerLon:     float64Ptr(37.6173),
		})

		require.NoError(t, err)
		assert.Empty(t, resp.Suggestions)
	})

	t.Run("unspecified zone and missing coordinates are passed as nil", func(t *testing.T) {
		productID := uuid.New()

		mockFulfillment := mocks.NewFulfillmentService(t)
		mockFulfillment.On("FindWarehousesForProduct", mock.Anything, mock.MatchedBy(func(in fulfillmentservice.FindWarehousesForProductInput) bool {
			return in.ProductID == productID && in.RequiredZone == nil && in.Location == nil
		})).Return([]fulfillmentservice.Suggestion{}, nil).Once()

		h := newHandler(t, mockFulfillment, mocks.NewWarehouseService(t))
		_, err := h.FindWarehousesForProduct(context.Background(), &warehousev1.FindWarehousesForProductRequest{
			ProductId:    productID.String(),
			Quantity:     10,
			RequiredZone: warehousev1.TemperatureZone_TEMPERATURE_ZONE_UNSPECIFIED,
		})

		require.NoError(t, err)
	})

	for _, tc := range []struct {
		name string
		req  *warehousev1.FindWarehousesForProductRequest
	}{
		{
			name: "invalid product id",
			req:  &warehousev1.FindWarehousesForProductRequest{ProductId: "not-a-uuid", Quantity: 10},
		},
		{
			name: "zero quantity",
			req:  &warehousev1.FindWarehousesForProductRequest{ProductId: uuid.NewString()},
		},
		{
			name: "unknown required zone",
			req: &warehousev1.FindWarehousesForProductRequest{
				ProductId:    uuid.NewString(),
				Quantity:     10,
				RequiredZone: warehousev1.TemperatureZone(42),
			},
		},
		{
			name: "only latitude",
			req: &warehousev1.FindWarehousesForProductRequest{
				ProductId: uuid.NewString(),
				Quantity:  10,
				BuyerLat:  float64Ptr(55.7558),
			},
		},
		{
			name: "only longitude",
			req: &warehousev1.FindWarehousesForProductRequest{
				ProductId: uuid.NewString(),
				Quantity:  10,
				BuyerLon:  float64Ptr(37.6173),
			},
		},
	} {
		t.Run("invalid request — "+tc.name, func(t *testing.T) {
			mockFulfillment := mocks.NewFulfillmentService(t)
			h := newHandler(t, mockFulfillment, mocks.NewWarehouseService(t))

			resp, err := h.FindWarehousesForProduct(context.Background(), tc.req)

			requireGRPCCode(t, err, codes.InvalidArgument)
			assert.Nil(t, resp)
		})
	}

	for _, tc := range []struct {
		name    string
		err     error
		code    codes.Code
		message string
	}{
		{
			name:    "product not found — NOT_FOUND",
			err:     fmt.Errorf("%s: %w", "service.fulfillment.FindWarehousesForProduct", service.ErrProductNotFound),
			code:    codes.NotFound,
			message: "product not found",
		},
		{
			name:    "product service unavailable — UNAVAILABLE",
			err:     service.ErrProductServiceUnavailable,
			code:    codes.Unavailable,
			message: "product service unavailable",
		},
		{
			name: "validation failed — INVALID_ARGUMENT with field names",
			err: service.NewValidationError(map[string]string{
				"quantity":   "must be greater than zero",
				"product_id": "field is required",
			}),
			code:    codes.InvalidArgument,
			message: "product_id: field is required; quantity: must be greater than zero",
		},
		{
			name:    "internal error details are not exposed",
			err:     errors.New("pq: connection reset by peer"),
			code:    codes.Internal,
			message: "internal error",
		},
	} {
		t.Run("service error — "+tc.name, func(t *testing.T) {
			mockFulfillment := mocks.NewFulfillmentService(t)
			mockFulfillment.On("FindWarehousesForProduct", mock.Anything, mock.Anything).Return(nil, tc.err).Once()

			h := newHandler(t, mockFulfillment, mocks.NewWarehouseService(t))
			resp, err := h.FindWarehousesForProduct(context.Background(), &warehousev1.FindWarehousesForProductRequest{
				ProductId: uuid.NewString(),
				Quantity:  10,
			})

			requireGRPCCode(t, err, tc.code)
			assert.Equal(t, tc.message, status.Convert(err).Message())
			assert.Nil(t, resp)
		})
	}
}

// --- FindWarehousesForOrder ---

func TestHandler_FindWarehousesForOrder(t *testing.T) {
	t.Run("success — maps plan and unfulfillable items", func(t *testing.T) {
		warehouseID, companyID := uuid.New(), uuid.New()
		p1, p2 := uuid.New(), uuid.New()

		mockFulfillment := mocks.NewFulfillmentService(t)
		mockFulfillment.On("FindWarehousesForOrder", mock.Anything, mock.Anything).
			Return(&fulfillmentservice.OrderPlan{
				Entries: []fulfillmentservice.PlanEntry{{
					WarehouseID:        warehouseID,
					WarehouseCompanyID: companyID,
					TemperatureZone:    zonemodel.TemperatureZoneFrozen,
					Items:              []fulfillmentservice.PlanItem{{ProductID: p1, Quantity: 30}},
				}},
				Unfulfillable: []fulfillmentservice.UnfulfillableItem{{
					ProductID:         p2,
					RequestedQuantity: 10,
					Reason:            fulfillmentservice.ReasonNoWarehouseAcceptsCategory,
				}},
			}, nil).
			Once()

		h := newHandler(t, mockFulfillment, mocks.NewWarehouseService(t))
		resp, err := h.FindWarehousesForOrder(context.Background(), &warehousev1.FindWarehousesForOrderRequest{
			RequestId: uuid.NewString(),
			Items: []*warehousev1.OrderItem{
				{ProductId: p1.String(), Quantity: 30},
				{ProductId: p2.String(), Quantity: 10},
			},
		})

		require.NoError(t, err)
		assert.False(t, resp.Consolidatable)

		require.Len(t, resp.Plan, 1)
		entry := resp.Plan[0]
		assert.Equal(t, warehouseID.String(), entry.WarehouseId)
		assert.Equal(t, companyID.String(), entry.WarehouseCompanyId)
		assert.Equal(t, warehousev1.TemperatureZone_TEMPERATURE_ZONE_FROZEN, entry.Zone)
		require.Len(t, entry.Items, 1)
		assert.Equal(t, p1.String(), entry.Items[0].ProductId)
		assert.Equal(t, 30.0, entry.Items[0].Quantity)

		require.Len(t, resp.Unfulfillable, 1)
		assert.Equal(t, p2.String(), resp.Unfulfillable[0].ProductId)
		assert.Equal(t, 10.0, resp.Unfulfillable[0].RequestedQuantity)
		assert.Equal(t, "no_warehouse_accepts_category", resp.Unfulfillable[0].Reason)
	})

	t.Run("request is mapped to the service input", func(t *testing.T) {
		p1, p2 := uuid.New(), uuid.New()
		zone := zonemodel.TemperatureZoneChilled

		mockFulfillment := mocks.NewFulfillmentService(t)
		mockFulfillment.On("FindWarehousesForOrder", mock.Anything, mock.MatchedBy(func(in fulfillmentservice.FindWarehousesForOrderInput) bool {
			if len(in.Items) != 2 || in.Location == nil || in.Location.Lat != 55.7558 || in.Location.Lon != 37.6173 {
				return false
			}

			first, second := in.Items[0], in.Items[1]

			return first.ProductID == p1 && first.Quantity == 30 && first.TemperatureZone == nil &&
				second.ProductID == p2 && second.Quantity == 10 &&
				second.TemperatureZone != nil && *second.TemperatureZone == zone
		})).Return(&fulfillmentservice.OrderPlan{Consolidatable: true}, nil).Once()

		h := newHandler(t, mockFulfillment, mocks.NewWarehouseService(t))
		resp, err := h.FindWarehousesForOrder(context.Background(), &warehousev1.FindWarehousesForOrderRequest{
			Items: []*warehousev1.OrderItem{
				{ProductId: p1.String(), Quantity: 30},
				{ProductId: p2.String(), Quantity: 10, RequiredZone: warehousev1.TemperatureZone_TEMPERATURE_ZONE_CHILLED},
			},
			BuyerLat: float64Ptr(55.7558),
			BuyerLon: float64Ptr(37.6173),
		})

		require.NoError(t, err)
		assert.True(t, resp.Consolidatable)
		assert.Empty(t, resp.Plan)
		assert.Empty(t, resp.Unfulfillable)
	})

	for _, tc := range []struct {
		name string
		req  *warehousev1.FindWarehousesForOrderRequest
	}{
		{
			name: "empty items (fail closed)",
			req:  &warehousev1.FindWarehousesForOrderRequest{},
		},
		{
			name: "invalid product id in the second item",
			req: &warehousev1.FindWarehousesForOrderRequest{Items: []*warehousev1.OrderItem{
				{ProductId: uuid.NewString(), Quantity: 10},
				{ProductId: "not-a-uuid", Quantity: 10},
			}},
		},
		{
			name: "zero quantity",
			req: &warehousev1.FindWarehousesForOrderRequest{Items: []*warehousev1.OrderItem{
				{ProductId: uuid.NewString()},
			}},
		},
		{
			name: "unknown required zone",
			req: &warehousev1.FindWarehousesForOrderRequest{Items: []*warehousev1.OrderItem{
				{ProductId: uuid.NewString(), Quantity: 10, RequiredZone: warehousev1.TemperatureZone(42)},
			}},
		},
		{
			name: "only latitude",
			req: &warehousev1.FindWarehousesForOrderRequest{
				Items:    []*warehousev1.OrderItem{{ProductId: uuid.NewString(), Quantity: 10}},
				BuyerLat: float64Ptr(55.7558),
			},
		},
	} {
		t.Run("invalid request — "+tc.name, func(t *testing.T) {
			mockFulfillment := mocks.NewFulfillmentService(t)
			h := newHandler(t, mockFulfillment, mocks.NewWarehouseService(t))

			resp, err := h.FindWarehousesForOrder(context.Background(), tc.req)

			requireGRPCCode(t, err, codes.InvalidArgument)
			assert.Nil(t, resp)
		})
	}

	for _, tc := range []struct {
		name string
		err  error
		code codes.Code
	}{
		{
			name: "product not found — NOT_FOUND",
			err:  fmt.Errorf("get product %s: %w", uuid.NewString(), service.ErrProductNotFound),
			code: codes.NotFound,
		},
		{
			name: "product service unavailable — UNAVAILABLE",
			err:  service.ErrProductServiceUnavailable,
			code: codes.Unavailable,
		},
		{
			name: "unexpected error — INTERNAL",
			err:  errors.New("pq: connection reset by peer"),
			code: codes.Internal,
		},
	} {
		t.Run("service error — "+tc.name, func(t *testing.T) {
			mockFulfillment := mocks.NewFulfillmentService(t)
			mockFulfillment.On("FindWarehousesForOrder", mock.Anything, mock.Anything).Return(nil, tc.err).Once()

			h := newHandler(t, mockFulfillment, mocks.NewWarehouseService(t))
			resp, err := h.FindWarehousesForOrder(context.Background(), &warehousev1.FindWarehousesForOrderRequest{
				Items: []*warehousev1.OrderItem{{ProductId: uuid.NewString(), Quantity: 10}},
			})

			requireGRPCCode(t, err, tc.code)
			assert.Nil(t, resp)
		})
	}
}

// --- GetWarehouseCapacity ---

func TestHandler_GetWarehouseCapacity(t *testing.T) {
	t.Run("success — maps totals and zones", func(t *testing.T) {
		warehouseID, chilledZoneID, frozenZoneID := uuid.New(), uuid.New(), uuid.New()

		mockWarehouse := mocks.NewWarehouseService(t)
		mockWarehouse.On("GetWarehouseCapacity", mock.Anything, warehouseID).
			Return(&warehouseservice.WarehouseCapacityOutput{
				WarehouseID:   warehouseID,
				TotalCapacity: 1500,
				UsedCapacity:  350,
				FreeCapacity:  1150,
				Zones: []warehouseservice.ZoneCapacityOutput{
					{ZoneID: chilledZoneID, TemperatureZone: zonemodel.TemperatureZoneChilled, Total: 1000, Used: 250, Free: 750},
					{ZoneID: frozenZoneID, TemperatureZone: zonemodel.TemperatureZoneFrozen, Total: 500, Used: 100, Free: 400},
				},
			}, nil).
			Once()

		h := newHandler(t, mocks.NewFulfillmentService(t), mockWarehouse)
		resp, err := h.GetWarehouseCapacity(context.Background(), &warehousev1.GetWarehouseCapacityRequest{
			WarehouseId: warehouseID.String(),
		})

		require.NoError(t, err)
		assert.Equal(t, warehouseID.String(), resp.WarehouseId)
		assert.Equal(t, 1500.0, resp.TotalCapacity)
		assert.Equal(t, 350.0, resp.UsedCapacity)
		assert.Equal(t, 1150.0, resp.FreeCapacity)

		require.Len(t, resp.Zones, 2)
		assert.Equal(t, chilledZoneID.String(), resp.Zones[0].ZoneId)
		assert.Equal(t, warehousev1.TemperatureZone_TEMPERATURE_ZONE_CHILLED, resp.Zones[0].TemperatureZone)
		assert.Equal(t, 1000.0, resp.Zones[0].Total)
		assert.Equal(t, 250.0, resp.Zones[0].Used)
		assert.Equal(t, 750.0, resp.Zones[0].Free)
		assert.Equal(t, frozenZoneID.String(), resp.Zones[1].ZoneId)
		assert.Equal(t, warehousev1.TemperatureZone_TEMPERATURE_ZONE_FROZEN, resp.Zones[1].TemperatureZone)
		assert.Equal(t, 400.0, resp.Zones[1].Free)
	})

	t.Run("invalid warehouse id — INVALID_ARGUMENT", func(t *testing.T) {
		mockWarehouse := mocks.NewWarehouseService(t)
		h := newHandler(t, mocks.NewFulfillmentService(t), mockWarehouse)

		resp, err := h.GetWarehouseCapacity(context.Background(), &warehousev1.GetWarehouseCapacityRequest{
			WarehouseId: "not-a-uuid",
		})

		requireGRPCCode(t, err, codes.InvalidArgument)
		assert.Nil(t, resp)
	})

	t.Run("warehouse not found — NOT_FOUND", func(t *testing.T) {
		mockWarehouse := mocks.NewWarehouseService(t)
		mockWarehouse.On("GetWarehouseCapacity", mock.Anything, mock.Anything).
			Return(nil, fmt.Errorf("%s: %w", "service.warehouse.GetWarehouseCapacity", service.ErrWarehouseNotFound)).
			Once()

		h := newHandler(t, mocks.NewFulfillmentService(t), mockWarehouse)
		resp, err := h.GetWarehouseCapacity(context.Background(), &warehousev1.GetWarehouseCapacityRequest{
			WarehouseId: uuid.NewString(),
		})

		requireGRPCCode(t, err, codes.NotFound)
		assert.Equal(t, "warehouse not found", status.Convert(err).Message())
		assert.Nil(t, resp)
	})

	t.Run("unexpected error — INTERNAL", func(t *testing.T) {
		mockWarehouse := mocks.NewWarehouseService(t)
		mockWarehouse.On("GetWarehouseCapacity", mock.Anything, mock.Anything).
			Return(nil, errors.New("pq: connection reset by peer")).
			Once()

		h := newHandler(t, mocks.NewFulfillmentService(t), mockWarehouse)
		resp, err := h.GetWarehouseCapacity(context.Background(), &warehousev1.GetWarehouseCapacityRequest{
			WarehouseId: uuid.NewString(),
		})

		requireGRPCCode(t, err, codes.Internal)
		assert.Equal(t, "internal error", status.Convert(err).Message())
		assert.Nil(t, resp)
	})
}

// --- toGRPCError ---

func TestHandler_toGRPCError(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		code codes.Code
	}{
		{name: "forbidden is not leaked — INTERNAL", err: service.ErrForbidden, code: codes.Internal},
		{name: "bad request — INVALID_ARGUMENT", err: fmt.Errorf("%s: %w", "op", service.ErrBadRequest), code: codes.InvalidArgument},
		{
			name: "validation — INVALID_ARGUMENT",
			err:  fmt.Errorf("%s: %w", "op", service.NewValidationError(map[string]string{"items[0].required_zone": "invalid value"})),
			code: codes.InvalidArgument,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mockFulfillment := mocks.NewFulfillmentService(t)
			mockFulfillment.On("FindWarehousesForProduct", mock.Anything, mock.Anything).Return(nil, tc.err).Once()

			h := newHandler(t, mockFulfillment, mocks.NewWarehouseService(t))
			_, err := h.FindWarehousesForProduct(context.Background(), &warehousev1.FindWarehousesForProductRequest{
				ProductId: uuid.NewString(),
				Quantity:  10,
			})

			requireGRPCCode(t, err, tc.code)
		})
	}
}
