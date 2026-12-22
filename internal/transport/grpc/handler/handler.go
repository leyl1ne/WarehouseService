package handler

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	warehousev1 "github.com/leyl1ne/WarehouseService/api/proto/warehouse/v1"
	"github.com/leyl1ne/WarehouseService/internal/service"
	fulfillmentservice "github.com/leyl1ne/WarehouseService/internal/service/fulfillment"
	warehouseservice "github.com/leyl1ne/WarehouseService/internal/service/warehouse"
	"github.com/leyl1ne/WarehouseService/internal/transport/grpc/interceptor"
	"github.com/leyl1ne/WarehouseService/pkg/logger"
)

//go:generate go run github.com/vektra/mockery/v2@latest --name "^(FulfillmentService|WarehouseService)$"
type FulfillmentService interface {
	FindWarehousesForProduct(ctx context.Context, input fulfillmentservice.FindWarehousesForProductInput) ([]fulfillmentservice.Suggestion, error)
	FindWarehousesForOrder(ctx context.Context, input fulfillmentservice.FindWarehousesForOrderInput) (*fulfillmentservice.OrderPlan, error)
}

// WarehouseService — методы сервисного слоя складов, нужные gRPC-контракту.
type WarehouseService interface {
	GetWarehouseCapacity(ctx context.Context, warehouseID uuid.UUID) (*warehouseservice.WarehouseCapacityOutput, error)
}

// Handler implements warehousev1.WarehouseServiceServer. Вызывается OrderService (checkout Saga),
// DeliveryService и REST-хендлером find-warehouses, поэтому пользовательского контекста
// не несёт: авторизация остаётся на REST/gateway-стороне.
type Handler struct {
	warehousev1.UnimplementedWarehouseServiceServer

	log                logger.Logger
	fulfillmentService FulfillmentService
	warehouseService   WarehouseService
}

func NewHandler(log logger.Logger, fulfillmentService FulfillmentService, warehouseService WarehouseService) *Handler {
	return &Handler{
		log:                log,
		fulfillmentService: fulfillmentService,
		warehouseService:   warehouseService,
	}
}

// FindWarehousesForProduct подбирает склады под один товар
// (checkout в OrderService, FBO-заявка в WarehouseService).
func (h *Handler) FindWarehousesForProduct(ctx context.Context, req *warehousev1.FindWarehousesForProductRequest) (*warehousev1.FindWarehousesForProductResponse, error) {
	const op = "handler.grpc.FindWarehousesForProduct"

	log := h.log.With(
		logger.Field{Key: "op", Value: op},
		logger.Field{Key: "request_id", Value: interceptor.RequestIDFromContext(ctx)},
		logger.Field{Key: "grpc_request_id", Value: req.GetRequestId()},
	)

	productID, err := uuid.Parse(req.GetProductId())
	if err != nil {
		log.Warn("invalid product id", logger.Err(err))
		return nil, status.Error(codes.InvalidArgument, "invalid product id")
	}

	if req.GetQuantity() <= 0 {
		log.Warn("invalid quantity")
		return nil, status.Error(codes.InvalidArgument, "quantity must be greater than zero")
	}

	input := fulfillmentservice.FindWarehousesForProductInput{
		ProductID: productID,
		Quantity:  req.GetQuantity(),
	}

	// required_zone необязателен: если не задан, зона берётся из карточки товара.
	if zone := req.GetRequiredZone(); zone != warehousev1.TemperatureZone_TEMPERATURE_ZONE_UNSPECIFIED {
		requiredZone, ok := temperatureZoneFromProto(zone)
		if !ok {
			log.Warn("invalid required zone")
			return nil, status.Error(codes.InvalidArgument, "invalid required_zone")
		}

		input.RequiredZone = &requiredZone
	}

	location, err := locationFromProto(req.BuyerLat, req.BuyerLon)
	if err != nil {
		log.Warn("invalid buyer coordinates")
		return nil, status.Error(codes.InvalidArgument, "buyer_lat and buyer_lon must be passed together")
	}
	input.Location = location

	suggestions, err := h.fulfillmentService.FindWarehousesForProduct(ctx, input)
	if err != nil {
		return nil, toGRPCError(log, err)
	}

	resp := &warehousev1.FindWarehousesForProductResponse{
		Suggestions: make([]*warehousev1.WarehouseSuggestion, 0, len(suggestions)),
	}
	for _, s := range suggestions {
		resp.Suggestions = append(resp.Suggestions, toProtoSuggestion(s))
	}

	return resp, nil
}

// FindWarehousesForOrder подбирает набор складов для выполнения всего заказа
// (fulfilment-план для checkout).
func (h *Handler) FindWarehousesForOrder(ctx context.Context, req *warehousev1.FindWarehousesForOrderRequest) (*warehousev1.FindWarehousesForOrderResponse, error) {
	const op = "handler.grpc.FindWarehousesForOrder"

	log := h.log.With(
		logger.Field{Key: "op", Value: op},
		logger.Field{Key: "request_id", Value: interceptor.RequestIDFromContext(ctx)},
		logger.Field{Key: "grpc_request_id", Value: req.GetRequestId()},
	)

	// Fail closed: пустой заказ нельзя считать «скомплектованным».
	if len(req.GetItems()) == 0 {
		log.Warn("empty items")
		return nil, status.Error(codes.InvalidArgument, "items is required")
	}

	items := make([]fulfillmentservice.ItemNeed, 0, len(req.GetItems()))
	for i, item := range req.GetItems() {
		productID, err := uuid.Parse(item.GetProductId())
		if err != nil {
			log.Warn("invalid product id", logger.Err(err))
			return nil, status.Error(codes.InvalidArgument, "invalid product id")
		}

		if item.GetQuantity() <= 0 {
			log.Warn("invalid quantity", logger.Field{Key: "item", Value: i})
			return nil, status.Error(codes.InvalidArgument, "quantity must be greater than zero")
		}

		need := fulfillmentservice.ItemNeed{
			ProductID: productID,
			Quantity:  item.GetQuantity(),
		}

		if zone := item.GetRequiredZone(); zone != warehousev1.TemperatureZone_TEMPERATURE_ZONE_UNSPECIFIED {
			requiredZone, ok := temperatureZoneFromProto(zone)
			if !ok {
				log.Warn("invalid required zone", logger.Field{Key: "item", Value: i})
				return nil, status.Error(codes.InvalidArgument, "invalid required_zone")
			}

			need.TemperatureZone = &requiredZone
		}

		items = append(items, need)
	}

	location, err := locationFromProto(req.BuyerLat, req.BuyerLon)
	if err != nil {
		log.Warn("invalid buyer coordinates")
		return nil, status.Error(codes.InvalidArgument, "buyer_lat and buyer_lon must be passed together")
	}

	plan, err := h.fulfillmentService.FindWarehousesForOrder(ctx, fulfillmentservice.FindWarehousesForOrderInput{
		Items:    items,
		Location: location,
	})
	if err != nil {
		return nil, toGRPCError(log, err)
	}

	resp := &warehousev1.FindWarehousesForOrderResponse{
		Consolidatable: plan.Consolidatable,
		Plan:           make([]*warehousev1.FulfillmentPlanEntry, 0, len(plan.Entries)),
		Unfulfillable:  make([]*warehousev1.UnfulfillableItem, 0, len(plan.Unfulfillable)),
	}
	for _, entry := range plan.Entries {
		resp.Plan = append(resp.Plan, toProtoPlanEntry(entry))
	}
	for _, item := range plan.Unfulfillable {
		resp.Unfulfillable = append(resp.Unfulfillable, toProtoUnfulfillableItem(item))
	}

	return resp, nil
}

// GetWarehouseCapacity возвращает текущую вместимость склада (суммарную и по зонам).
func (h *Handler) GetWarehouseCapacity(ctx context.Context, req *warehousev1.GetWarehouseCapacityRequest) (*warehousev1.GetWarehouseCapacityResponse, error) {
	const op = "handler.grpc.GetWarehouseCapacity"

	log := h.log.With(
		logger.Field{Key: "op", Value: op},
		logger.Field{Key: "request_id", Value: interceptor.RequestIDFromContext(ctx)},
	)

	warehouseID, err := uuid.Parse(req.GetWarehouseId())
	if err != nil {
		log.Warn("invalid warehouse id", logger.Err(err))
		return nil, status.Error(codes.InvalidArgument, "invalid warehouse id")
	}

	capacity, err := h.warehouseService.GetWarehouseCapacity(ctx, warehouseID)
	if err != nil {
		return nil, toGRPCError(log, err)
	}

	resp := &warehousev1.GetWarehouseCapacityResponse{
		WarehouseId:   capacity.WarehouseID.String(),
		TotalCapacity: capacity.TotalCapacity,
		UsedCapacity:  capacity.UsedCapacity,
		FreeCapacity:  capacity.FreeCapacity,
		Zones:         make([]*warehousev1.ZoneCapacity, 0, len(capacity.Zones)),
	}
	for _, z := range capacity.Zones {
		resp.Zones = append(resp.Zones, &warehousev1.ZoneCapacity{
			ZoneId:          z.ZoneID.String(),
			TemperatureZone: toProtoTemperatureZone(z.TemperatureZone),
			Total:           z.Total,
			Used:            z.Used,
			Free:            z.Free,
		})
	}

	return resp, nil
}

// locationFromProto собирает координату покупателя из optional-полей: либо оба, либо ни один.
func locationFromProto(lat, lon *float64) (*fulfillmentservice.Location, error) {
	if lat == nil && lon == nil {
		return nil, nil
	}

	if lat == nil || lon == nil {
		return nil, errors.New("buyer_lat and buyer_lon must be passed together")
	}

	return &fulfillmentservice.Location{Lat: *lat, Lon: *lon}, nil
}

// toGRPCError maps service errors to gRPC codes (grpc_contracts.md §4):
// NOT_FOUND — сущность не существует, INVALID_ARGUMENT — некорректный ввод,
// UNAVAILABLE — соседний сервис (ProductService) недоступен, INTERNAL — всё остальное.
// Детали внутренних ошибок логируются и наружу не отдаются.
func toGRPCError(log logger.Logger, err error) error {
	var ve service.ValidationError

	switch {
	case errors.Is(err, service.ErrWarehouseNotFound):
		log.Warn("warehouse not found", logger.Err(err))
		return status.Error(codes.NotFound, "warehouse not found")
	case errors.Is(err, service.ErrProductNotFound):
		log.Warn("product not found", logger.Err(err))
		return status.Error(codes.NotFound, "product not found")
	case errors.Is(err, service.ErrProductServiceUnavailable):
		log.Error("product service unavailable", logger.Err(err))
		return status.Error(codes.Unavailable, "product service unavailable")
	case errors.As(err, &ve):
		log.Warn("validation failed", logger.Err(err))
		return status.Error(codes.InvalidArgument, validationMessage(ve))
	case errors.Is(err, service.ErrBadRequest):
		log.Warn("bad request", logger.Err(err))
		return status.Error(codes.InvalidArgument, "bad request")
	default:
		log.Error("internal server error", logger.Err(err))
		return status.Error(codes.Internal, "internal error")
	}
}
