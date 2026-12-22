package warehouse

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/leyl1ne/WarehouseService/internal/service"
	warehouseservice "github.com/leyl1ne/WarehouseService/internal/service/warehouse"
	"github.com/leyl1ne/WarehouseService/internal/transport/http/middleware"
	"github.com/leyl1ne/WarehouseService/internal/transport/http/response"
	"github.com/leyl1ne/WarehouseService/pkg/logger"
)

//go:generate go run github.com/vektra/mockery/v2@latest --name=WarehouseService
type WarehouseService interface {
	CreateWarehouse(ctx context.Context, input warehouseservice.CreateWarehouseInput) (*warehouseservice.WarehouseOutput, error)
	GetWarehouseByID(ctx context.Context, id uuid.UUID) (*warehouseservice.WarehouseOutput, error)
	ListWarehouses(ctx context.Context, filter warehouseservice.WarehouseFilter, page, limit int) (*warehouseservice.WarehouseListOutput, error)
	GetWarehouseDetail(ctx context.Context, id uuid.UUID) (*warehouseservice.WarehouseDetailOutput, error)
	GetWarehouseCapacity(ctx context.Context, id uuid.UUID) (*warehouseservice.WarehouseCapacityOutput, error)
	ListWarehouseSlots(ctx context.Context, id uuid.UUID, from time.Time, days int) (*warehouseservice.SlotListOutput, error)
	AddZone(ctx context.Context, warehouseID uuid.UUID, input warehouseservice.CreateZoneInput) (*warehouseservice.ZoneOutput, error)
	AddCategoryAcceptance(ctx context.Context, warehouseID uuid.UUID, input warehouseservice.CreateAcceptanceInput) (*warehouseservice.AcceptanceOutput, error)
}

type Handler struct {
	log              logger.Logger
	warehouseService WarehouseService
}

func NewHandler(log logger.Logger, warehouseService WarehouseService) *Handler {
	return &Handler{
		log:              log,
		warehouseService: warehouseService,
	}
}

// ListWarehouses godoc
// @Summary      Список складов
// @Description  Возвращает склады с фильтром по городу и активности. Доступен всем аутентифицированным пользователям.
// @Tags         Warehouses
// @Produce      json
// @Param        city       query     string  false  "Фильтр по городу"
// @Param        is_active  query     bool    false  "Только активные"  default(true)
// @Param        page       query     int     false  "Номер страницы"  default(1)
// @Param        limit      query     int     false  "Записей на странице"  default(20)
// @Success      200  {object}  WarehouseListResponse
// @Failure      400  {object}  response.ErrorResponse
// @Failure      500  {object}  response.ErrorResponse
// @Router       /warehouses [get]
func (h *Handler) ListWarehouses() gin.HandlerFunc {
	return func(c *gin.Context) {
		const op = "handler.warehouse.ListWarehouses"

		log := h.log.With(
			logger.Field{Key: "op", Value: op},
			logger.Field{Key: "request_id", Value: middleware.GetRequestID(c)},
		)

		var query ListWarehousesQuery
		if err := c.ShouldBindQuery(&query); err != nil {
			response.WriteBindError(c, err)
			log.Warn("invalid query parameters", logger.Err(err))
			return
		}

		filter, page, limit := query.ToFilter()

		result, err := h.warehouseService.ListWarehouses(c.Request.Context(), filter, page, limit)
		if err != nil {
			writeError(c, log, err)
			return
		}

		c.JSON(http.StatusOK, toWarehouseListResponse(result, page, limit))
	}
}

// GetWarehouse godoc
// @Summary      Детали склада с зонами
// @Description  Возвращает склад со всеми его температурными зонами и принимаемыми категориями.
// @Tags         Warehouses
// @Produce      json
// @Param        id  path  string  true  "Warehouse ID (UUID)"
// @Success      200  {object}  WarehouseDetailResponse
// @Failure      400  {object}  response.ErrorResponse
// @Failure      404  {object}  response.ErrorResponse
// @Failure      500  {object}  response.ErrorResponse
// @Router       /warehouses/{id} [get]
func (h *Handler) GetWarehouse() gin.HandlerFunc {
	return func(c *gin.Context) {
		const op = "handler.warehouse.GetWarehouse"

		log := h.log.With(
			logger.Field{Key: "op", Value: op},
			logger.Field{Key: "request_id", Value: middleware.GetRequestID(c)},
		)

		id, err := uuid.Parse(c.Param("id"))
		if err != nil {
			response.WriteError(c, http.StatusBadRequest, "invalid warehouse id")
			log.Warn("invalid warehouse id", logger.Err(err))
			return
		}

		detail, err := h.warehouseService.GetWarehouseDetail(c.Request.Context(), id)
		if err != nil {
			writeError(c, log, err)
			return
		}

		c.JSON(http.StatusOK, toWarehouseDetailResponse(detail))
	}
}

// GetWarehouseCapacity godoc
// @Summary      Текущая вместимость склада
// @Description  Возвращает суммарную и позонную вместимость. Используется дашбордом аналитики.
// @Tags         Warehouses
// @Produce      json
// @Param        id  path  string  true  "Warehouse ID (UUID)"
// @Success      200  {object}  WarehouseCapacityResponse
// @Failure      400  {object}  response.ErrorResponse
// @Failure      404  {object}  response.ErrorResponse
// @Failure      500  {object}  response.ErrorResponse
// @Router       /warehouses/{id}/capacity [get]
func (h *Handler) GetWarehouseCapacity() gin.HandlerFunc {
	return func(c *gin.Context) {
		const op = "handler.warehouse.GetWarehouseCapacity"

		log := h.log.With(
			logger.Field{Key: "op", Value: op},
			logger.Field{Key: "request_id", Value: middleware.GetRequestID(c)},
		)

		id, err := uuid.Parse(c.Param("id"))
		if err != nil {
			response.WriteError(c, http.StatusBadRequest, "invalid warehouse id")
			log.Warn("invalid warehouse id", logger.Err(err))
			return
		}

		capacity, err := h.warehouseService.GetWarehouseCapacity(c.Request.Context(), id)
		if err != nil {
			writeError(c, log, err)
			return
		}

		c.JSON(http.StatusOK, toWarehouseCapacityResponse(capacity))
	}
}

// ListWarehouseSlots godoc
// @Summary      Слоты приёмки склада
// @Description  Возвращает активные слоты приёмки на ближайшие N дней (по умолчанию 14).
// @Tags         Slots
// @Produce      json
// @Param        id    path  string  true  "Warehouse ID (UUID)"
// @Param        from  query  string  false  "Начало окна слотов (date-time)"
// @Param        days  query  int     false  "Длина окна в днях"  default(14)
// @Success      200  {object}  SlotListResponse
// @Failure      400  {object}  response.ErrorResponse
// @Failure      404  {object}  response.ErrorResponse
// @Failure      422  {object}  response.ValidationErrorResponse
// @Failure      500  {object}  response.ErrorResponse
// @Router       /warehouses/{id}/slots [get]
func (h *Handler) ListWarehouseSlots() gin.HandlerFunc {
	return func(c *gin.Context) {
		const op = "handler.warehouse.ListWarehouseSlots"

		log := h.log.With(
			logger.Field{Key: "op", Value: op},
			logger.Field{Key: "request_id", Value: middleware.GetRequestID(c)},
		)

		id, err := uuid.Parse(c.Param("id"))
		if err != nil {
			response.WriteError(c, http.StatusBadRequest, "invalid warehouse id")
			log.Warn("invalid warehouse id", logger.Err(err))
			return
		}

		var query ListWarehouseSlotsQuery
		if err := c.ShouldBindQuery(&query); err != nil {
			response.WriteBindError(c, err)
			log.Warn("invalid query parameters", logger.Err(err))
			return
		}

		from, days, err := query.ToWindow()
		if err != nil {
			response.WriteError(c, http.StatusBadRequest, "invalid from, expected RFC3339 date-time")
			log.Warn("invalid from", logger.Err(err))
			return
		}

		slots, err := h.warehouseService.ListWarehouseSlots(c.Request.Context(), id, from, days)
		if err != nil {
			writeError(c, log, err)
			return
		}

		c.JSON(http.StatusOK, toSlotListResponse(slots))
	}
}

// CreateWarehouse godoc
// @Summary      Создать склад
// @Description  Создаёт новый склад. Только WAREHOUSE-компания (company_id = X-Company-ID) или администратор платформы.
// @Tags         Warehouses
// @Security     basicAuth
// @Accept       json
// @Produce      json
// @Param        request  body      CreateWarehouseRequest  true  "Warehouse data"
// @Success      201  {object}  WarehouseResponse
// @Failure      400  {object}  response.ErrorResponse
// @Failure      401  {object}  response.ErrorResponse
// @Failure      403  {object}  response.ErrorResponse
// @Failure      422  {object}  response.ValidationErrorResponse
// @Failure      500  {object}  response.ErrorResponse
// @Router       /admin/warehouses [post]
func (h *Handler) CreateWarehouse() gin.HandlerFunc {
	return func(c *gin.Context) {
		const op = "handler.warehouse.CreateWarehouse"

		log := h.log.With(
			logger.Field{Key: "op", Value: op},
			logger.Field{Key: "request_id", Value: middleware.GetRequestID(c)},
		)

		var req CreateWarehouseRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			response.WriteBindError(c, err)
			log.Warn("invalid request body", logger.Err(err))
			return
		}

		warehouse, err := h.warehouseService.CreateWarehouse(c.Request.Context(), req.ToInput())
		if err != nil {
			writeError(c, log, err)
			return
		}

		c.JSON(http.StatusCreated, toWarehouseResponse(warehouse))
	}
}

// AddZone godoc
// @Summary      Добавить температурную зону
// @Description  Добавляет зону (frozen/chilled/ambient/hot) с вместимостью. WAREHOUSE-менеджер склада или администратор.
// @Tags         Warehouses
// @Security     basicAuth
// @Accept       json
// @Produce      json
// @Param        id       path      string            true  "Warehouse ID (UUID)"
// @Param        request  body      CreateZoneRequest  true  "Zone data"
// @Success      201  {object}  ZoneResponse
// @Failure      400  {object}  response.ErrorResponse
// @Failure      403  {object}  response.ErrorResponse
// @Failure      404  {object}  response.ErrorResponse
// @Failure      409  {object}  response.ErrorResponse
// @Failure      422  {object}  response.ValidationErrorResponse
// @Failure      500  {object}  response.ErrorResponse
// @Router       /admin/warehouses/{id}/zones [post]
func (h *Handler) AddZone() gin.HandlerFunc {
	return func(c *gin.Context) {
		const op = "handler.warehouse.AddZone"

		log := h.log.With(
			logger.Field{Key: "op", Value: op},
			logger.Field{Key: "request_id", Value: middleware.GetRequestID(c)},
		)

		id, err := uuid.Parse(c.Param("id"))
		if err != nil {
			response.WriteError(c, http.StatusBadRequest, "invalid warehouse id")
			log.Warn("invalid warehouse id", logger.Err(err))
			return
		}

		var req CreateZoneRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			response.WriteBindError(c, err)
			log.Warn("invalid request body", logger.Err(err))
			return
		}

		zone, err := h.warehouseService.AddZone(c.Request.Context(), id, req.ToInput())
		if err != nil {
			writeError(c, log, err)
			return
		}

		c.JSON(http.StatusCreated, toZoneResponse(zone))
	}
}

// AddCategoryAcceptance godoc
// @Summary      Разрешить складу принимать категорию
// @Description  Связывает зону склада с category_id (из ProductService). WAREHOUSE-менеджер склада или администратор.
// @Tags         Warehouses
// @Security     basicAuth
// @Accept       json
// @Produce      json
// @Param        id       path      string                  true  "Warehouse ID (UUID)"
// @Param        request  body      CreateAcceptanceRequest  true  "Acceptance data"
// @Success      201  {object}  AcceptanceResponse
// @Failure      400  {object}  response.ErrorResponse
// @Failure      403  {object}  response.ErrorResponse
// @Failure      404  {object}  response.ErrorResponse
// @Failure      409  {object}  response.ErrorResponse
// @Failure      422  {object}  response.ValidationErrorResponse
// @Failure      500  {object}  response.ErrorResponse
// @Router       /admin/warehouses/{id}/acceptance [post]
func (h *Handler) AddCategoryAcceptance() gin.HandlerFunc {
	return func(c *gin.Context) {
		const op = "handler.warehouse.AddCategoryAcceptance"

		log := h.log.With(
			logger.Field{Key: "op", Value: op},
			logger.Field{Key: "request_id", Value: middleware.GetRequestID(c)},
		)

		id, err := uuid.Parse(c.Param("id"))
		if err != nil {
			response.WriteError(c, http.StatusBadRequest, "invalid warehouse id")
			log.Warn("invalid warehouse id", logger.Err(err))
			return
		}

		var req CreateAcceptanceRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			response.WriteBindError(c, err)
			log.Warn("invalid request body", logger.Err(err))
			return
		}

		input, err := req.ToInput()
		if err != nil {
			response.WriteError(c, http.StatusBadRequest, "invalid zone_id or category_id")
			log.Warn("invalid zone_id or category_id", logger.Err(err))
			return
		}

		acceptance, err := h.warehouseService.AddCategoryAcceptance(c.Request.Context(), id, input)
		if err != nil {
			writeError(c, log, err)
			return
		}

		c.JSON(http.StatusCreated, toAcceptanceResponse(acceptance))
	}
}

// writeError переводит ошибки сервисного слоя в HTTP-ответы; детали — в лог.
func writeError(c *gin.Context, log logger.Logger, err error) {
	var ve service.ValidationError

	switch {
	case errors.Is(err, service.ErrForbidden):
		response.WriteError(c, http.StatusForbidden, "forbidden")
		log.Warn("forbidden", logger.Err(err))
	case errors.Is(err, service.ErrWarehouseNotFound):
		response.WriteError(c, http.StatusNotFound, "warehouse not found")
		log.Warn("warehouse not found", logger.Err(err))
	case errors.Is(err, service.ErrZoneNotFound):
		response.WriteError(c, http.StatusNotFound, "zone not found")
		log.Warn("zone not found", logger.Err(err))
	case errors.Is(err, service.ErrZoneAlreadyExists):
		response.WriteError(c, http.StatusConflict, "zone already exists")
		log.Warn("zone already exists", logger.Err(err))
	case errors.Is(err, service.ErrAcceptanceAlreadyExists):
		response.WriteError(c, http.StatusConflict, "acceptance already exists")
		log.Warn("acceptance already exists", logger.Err(err))
	case errors.As(err, &ve):
		response.WriteServiceValidationError(c, ve)
		log.Warn("validation failed", logger.Err(err))
	default:
		response.WriteInternalServerError(c)
		log.Error("internal server error", logger.Err(err))
	}
}
