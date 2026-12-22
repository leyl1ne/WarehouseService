package intake

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/leyl1ne/WarehouseService/internal/service"
	fulfillmentservice "github.com/leyl1ne/WarehouseService/internal/service/fulfillment"
	intakeservice "github.com/leyl1ne/WarehouseService/internal/service/intake"
	"github.com/leyl1ne/WarehouseService/internal/transport/http/middleware"
	"github.com/leyl1ne/WarehouseService/internal/transport/http/response"
	"github.com/leyl1ne/WarehouseService/pkg/logger"
)

//go:generate go run github.com/vektra/mockery/v2@latest --name=IntakeService
type IntakeService interface {
	CreateIntakeRequest(ctx context.Context, input intakeservice.CreateIntakeRequestInput) (*intakeservice.IntakeRequestDetailOutput, error)
	ListIntakeRequests(ctx context.Context, filter intakeservice.IntakeRequestFilter, page, limit int) (*intakeservice.IntakeRequestListOutput, error)
	GetIntakeRequestByID(ctx context.Context, id uuid.UUID) (*intakeservice.IntakeRequestDetailOutput, error)
	FindWarehouses(ctx context.Context, id uuid.UUID, input intakeservice.FindWarehousesInput) ([]fulfillmentservice.Suggestion, error)
	ScheduleIntake(ctx context.Context, id uuid.UUID, input intakeservice.ScheduleIntakeInput) (*intakeservice.IntakeRequestOutput, error)
	ConfirmIntake(ctx context.Context, id uuid.UUID, input intakeservice.ConfirmIntakeInput) (*intakeservice.IntakeRequestDetailOutput, error)
	RejectIntake(ctx context.Context, id uuid.UUID, input intakeservice.RejectIntakeInput) (*intakeservice.IntakeRequestOutput, error)
}

type Handler struct {
	log           logger.Logger
	intakeService IntakeService
}

func NewHandler(log logger.Logger, intakeService IntakeService) *Handler {
	return &Handler{
		log:           log,
		intakeService: intakeService,
	}
}

// CreateIntakeRequest godoc
// @Summary      Создать FBO-заявку
// @Description  Продавец (SELLER) создаёт заявку на приёмку партии на склад. Статус: created.
// @Tags         Intake
// @Security     basicAuth
// @Accept       json
// @Produce      json
// @Param        request  body      CreateIntakeRequestRequest  true  "Intake request data"
// @Success      201  {object}  IntakeRequestResponse
// @Failure      400  {object}  response.ErrorResponse
// @Failure      401  {object}  response.ErrorResponse
// @Failure      403  {object}  response.ErrorResponse
// @Failure      422  {object}  response.ValidationErrorResponse
// @Failure      500  {object}  response.ErrorResponse
// @Router       /intake-requests [post]
func (h *Handler) CreateIntakeRequest() gin.HandlerFunc {
	return func(c *gin.Context) {
		const op = "handler.intake.CreateIntakeRequest"

		log := h.log.With(
			logger.Field{Key: "op", Value: op},
			logger.Field{Key: "request_id", Value: middleware.GetRequestID(c)},
		)

		var req CreateIntakeRequestRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			response.WriteBindError(c, err)
			log.Warn("invalid request body", logger.Err(err))
			return
		}

		input, err := req.ToInput()
		if err != nil {
			response.WriteError(c, http.StatusBadRequest, "invalid item uuid or date")
			log.Warn("invalid item uuid or date", logger.Err(err))
			return
		}

		created, err := h.intakeService.CreateIntakeRequest(c.Request.Context(), input)
		if err != nil {
			writeError(c, log, err)
			return
		}

		c.JSON(http.StatusCreated, toIntakeRequestResponse(&created.IntakeRequestOutput))
	}
}

// ListIntakeRequests godoc
// @Summary      Список заявок
// @Description  SELLER видит свои заявки (по X-Company-ID), WAREHOUSE — заявки на свои склады.
// @Tags         Intake
// @Produce      json
// @Param        status        query     string  false  "Фильтр по статусу"  Enums(created,scheduled,received,completed,rejected)
// @Param        warehouse_id  query     string  false  "Фильтр по складу (UUID)"
// @Param        page          query     int     false  "Номер страницы"  default(1)
// @Param        limit         query     int     false  "Записей на странице"  default(20)
// @Success      200  {object}  IntakeRequestListResponse
// @Failure      400  {object}  response.ErrorResponse
// @Failure      403  {object}  response.ErrorResponse
// @Failure      422  {object}  response.ValidationErrorResponse
// @Failure      500  {object}  response.ErrorResponse
// @Router       /intake-requests [get]
func (h *Handler) ListIntakeRequests() gin.HandlerFunc {
	return func(c *gin.Context) {
		const op = "handler.intake.ListIntakeRequests"

		log := h.log.With(
			logger.Field{Key: "op", Value: op},
			logger.Field{Key: "request_id", Value: middleware.GetRequestID(c)},
		)

		var query ListIntakeRequestsQuery
		if err := c.ShouldBindQuery(&query); err != nil {
			response.WriteBindError(c, err)
			log.Warn("invalid query parameters", logger.Err(err))
			return
		}

		filter, page, limit, err := query.ToFilter()
		if err != nil {
			response.WriteError(c, http.StatusBadRequest, "invalid warehouse_id")
			log.Warn("invalid warehouse_id", logger.Err(err))
			return
		}

		result, err := h.intakeService.ListIntakeRequests(c.Request.Context(), filter, page, limit)
		if err != nil {
			writeError(c, log, err)
			return
		}

		c.JSON(http.StatusOK, toIntakeRequestListResponse(result, page, limit))
	}
}

// GetIntakeRequest godoc
// @Summary      Получить заявку по ID
// @Description  Возвращает заявку с позициями. SELLER — только свою, WAREHOUSE — заявку на своём складе.
// @Tags         Intake
// @Produce      json
// @Param        id  path  string  true  "Intake request ID (UUID)"
// @Success      200  {object}  IntakeRequestDetailResponse
// @Failure      400  {object}  response.ErrorResponse
// @Failure      403  {object}  response.ErrorResponse
// @Failure      404  {object}  response.ErrorResponse
// @Failure      500  {object}  response.ErrorResponse
// @Router       /intake-requests/{id} [get]
func (h *Handler) GetIntakeRequest() gin.HandlerFunc {
	return func(c *gin.Context) {
		const op = "handler.intake.GetIntakeRequest"

		log := h.log.With(
			logger.Field{Key: "op", Value: op},
			logger.Field{Key: "request_id", Value: middleware.GetRequestID(c)},
		)

		id, err := uuid.Parse(c.Param("id"))
		if err != nil {
			response.WriteError(c, http.StatusBadRequest, "invalid intake request id")
			log.Warn("invalid intake request id", logger.Err(err))
			return
		}

		detail, err := h.intakeService.GetIntakeRequestByID(c.Request.Context(), id)
		if err != nil {
			writeError(c, log, err)
			return
		}

		c.JSON(http.StatusOK, toIntakeRequestDetailResponse(detail))
	}
}

// FindWarehouses godoc
// @Summary      Подобрать склады под заявку
// @Description  Возвращает склады, способные принять ВСЕ позиции заявки.
// @Tags         Intake
// @Produce      json
// @Param        id         path   string  true   "Intake request ID (UUID)"
// @Param        buyer_lat  query  number  false  "Широта продавца"
// @Param        buyer_lon  query  number  false  "Долгота продавца"
// @Success      200  {object}  WarehouseSuggestionsResponse
// @Failure      400  {object}  response.ErrorResponse
// @Failure      403  {object}  response.ErrorResponse
// @Failure      404  {object}  response.ErrorResponse
// @Failure      422  {object}  response.ValidationErrorResponse
// @Failure      500  {object}  response.ErrorResponse
// @Router       /intake-requests/{id}/find-warehouses [get]
func (h *Handler) FindWarehouses() gin.HandlerFunc {
	return func(c *gin.Context) {
		const op = "handler.intake.FindWarehouses"

		log := h.log.With(
			logger.Field{Key: "op", Value: op},
			logger.Field{Key: "request_id", Value: middleware.GetRequestID(c)},
		)

		id, err := uuid.Parse(c.Param("id"))
		if err != nil {
			response.WriteError(c, http.StatusBadRequest, "invalid intake request id")
			log.Warn("invalid intake request id", logger.Err(err))
			return
		}

		var query FindWarehousesQuery
		if err := c.ShouldBindQuery(&query); err != nil {
			response.WriteBindError(c, err)
			log.Warn("invalid query parameters", logger.Err(err))
			return
		}

		location, err := query.ToLocation()
		if err != nil {
			response.WriteError(c, http.StatusBadRequest, "buyer_lat and buyer_lon must be passed together")
			log.Warn("invalid buyer coordinates", logger.Err(err))
			return
		}

		suggestions, err := h.intakeService.FindWarehouses(c.Request.Context(), id, intakeservice.FindWarehousesInput{
			Location: location,
		})
		if err != nil {
			writeError(c, log, err)
			return
		}

		c.JSON(http.StatusOK, toWarehouseSuggestionsResponse(suggestions))
	}
}

// ScheduleIntake godoc
// @Summary      Выбрать склад и слот
// @Description  Продавец выбирает склад и слот. Статус: created → scheduled.
// @Tags         Intake
// @Security     basicAuth
// @Accept       json
// @Produce      json
// @Param        id       path      string                true  "Intake request ID (UUID)"
// @Param        request  body      ScheduleIntakeRequest  true  "Warehouse, slot and optional zone"
// @Success      200  {object}  IntakeRequestResponse
// @Failure      400  {object}  response.ErrorResponse
// @Failure      403  {object}  response.ErrorResponse
// @Failure      404  {object}  response.ErrorResponse
// @Failure      409  {object}  response.ErrorResponse
// @Failure      422  {object}  response.ValidationErrorResponse
// @Failure      500  {object}  response.ErrorResponse
// @Router       /intake-requests/{id}/schedule [post]
func (h *Handler) ScheduleIntake() gin.HandlerFunc {
	return func(c *gin.Context) {
		const op = "handler.intake.ScheduleIntake"

		log := h.log.With(
			logger.Field{Key: "op", Value: op},
			logger.Field{Key: "request_id", Value: middleware.GetRequestID(c)},
		)

		id, err := uuid.Parse(c.Param("id"))
		if err != nil {
			response.WriteError(c, http.StatusBadRequest, "invalid intake request id")
			log.Warn("invalid intake request id", logger.Err(err))
			return
		}

		var req ScheduleIntakeRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			response.WriteBindError(c, err)
			log.Warn("invalid request body", logger.Err(err))
			return
		}

		input, err := req.ToInput()
		if err != nil {
			response.WriteError(c, http.StatusBadRequest, "invalid warehouse_id, slot_id or zone_id")
			log.Warn("invalid warehouse_id, slot_id or zone_id", logger.Err(err))
			return
		}

		scheduled, err := h.intakeService.ScheduleIntake(c.Request.Context(), id, input)
		if err != nil {
			writeError(c, log, err)
			return
		}

		c.JSON(http.StatusOK, toIntakeRequestResponse(scheduled))
	}
}

// ConfirmIntake godoc
// @Summary      Подтвердить приёмку партии (FBO receive)
// @Description  WAREHOUSE-оператор подтверждает фактическое получение партии. Сертификаты позиций проверяются в CertificateService; при невалидном сертификате заявка отклоняется (reason=certificate_invalid), ответ — 422.
// @Tags         Intake
// @Security     basicAuth
// @Accept       json
// @Produce      json
// @Param        id       path      string               true  "Intake request ID (UUID)"
// @Param        request  body      ConfirmIntakeRequest  true  "Фактические количества по позициям"
// @Success      200  {object}  IntakeRequestDetailResponse
// @Failure      400  {object}  response.ErrorResponse
// @Failure      403  {object}  response.ErrorResponse
// @Failure      404  {object}  response.ErrorResponse
// @Failure      409  {object}  response.ErrorResponse
// @Failure      422  {object}  response.ValidationErrorResponse
// @Failure      500  {object}  response.ErrorResponse
// @Router       /intake-requests/{id}/confirm [post]
func (h *Handler) ConfirmIntake() gin.HandlerFunc {
	return func(c *gin.Context) {
		const op = "handler.intake.ConfirmIntake"

		log := h.log.With(
			logger.Field{Key: "op", Value: op},
			logger.Field{Key: "request_id", Value: middleware.GetRequestID(c)},
		)

		id, err := uuid.Parse(c.Param("id"))
		if err != nil {
			response.WriteError(c, http.StatusBadRequest, "invalid intake request id")
			log.Warn("invalid intake request id", logger.Err(err))
			return
		}

		var req ConfirmIntakeRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			response.WriteBindError(c, err)
			log.Warn("invalid request body", logger.Err(err))
			return
		}

		input, err := req.ToInput()
		if err != nil {
			response.WriteError(c, http.StatusBadRequest, "invalid item_id or certificate_id")
			log.Warn("invalid item_id or certificate_id", logger.Err(err))
			return
		}

		confirmed, err := h.intakeService.ConfirmIntake(c.Request.Context(), id, input)
		if err != nil {
			writeError(c, log, err)
			return
		}

		c.JSON(http.StatusOK, toIntakeRequestDetailResponse(confirmed))
	}
}

// RejectIntake godoc
// @Summary      Отклонить приёмку
// @Description  WAREHOUSE-оператор отклоняет приёмку (например, товар испорчен).
// @Tags         Intake
// @Security     basicAuth
// @Accept       json
// @Produce      json
// @Param        id       path      string              true  "Intake request ID (UUID)"
// @Param        request  body      RejectIntakeRequest  true  "Причина отклонения"
// @Success      200  {object}  IntakeRequestResponse
// @Failure      400  {object}  response.ErrorResponse
// @Failure      403  {object}  response.ErrorResponse
// @Failure      404  {object}  response.ErrorResponse
// @Failure      409  {object}  response.ErrorResponse
// @Failure      422  {object}  response.ValidationErrorResponse
// @Failure      500  {object}  response.ErrorResponse
// @Router       /intake-requests/{id}/reject [post]
func (h *Handler) RejectIntake() gin.HandlerFunc {
	return func(c *gin.Context) {
		const op = "handler.intake.RejectIntake"

		log := h.log.With(
			logger.Field{Key: "op", Value: op},
			logger.Field{Key: "request_id", Value: middleware.GetRequestID(c)},
		)

		id, err := uuid.Parse(c.Param("id"))
		if err != nil {
			response.WriteError(c, http.StatusBadRequest, "invalid intake request id")
			log.Warn("invalid intake request id", logger.Err(err))
			return
		}

		var req RejectIntakeRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			response.WriteBindError(c, err)
			log.Warn("invalid request body", logger.Err(err))
			return
		}

		rejected, err := h.intakeService.RejectIntake(c.Request.Context(), id, req.ToInput())
		if err != nil {
			writeError(c, log, err)
			return
		}

		c.JSON(http.StatusOK, toIntakeRequestResponse(rejected))
	}
}

// writeError переводит ошибки сервисного слоя в HTTP-ответы; детали — в лог.
func writeError(c *gin.Context, log logger.Logger, err error) {
	var ve service.ValidationError

	switch {
	case errors.Is(err, service.ErrForbidden):
		response.WriteError(c, http.StatusForbidden, "forbidden")
		log.Warn("forbidden", logger.Err(err))
	case errors.Is(err, service.ErrIntakeRequestNotFound):
		response.WriteError(c, http.StatusNotFound, "intake request not found")
		log.Warn("intake request not found", logger.Err(err))
	case errors.Is(err, service.ErrWarehouseNotFound):
		response.WriteError(c, http.StatusNotFound, "warehouse not found")
		log.Warn("warehouse not found", logger.Err(err))
	case errors.Is(err, service.ErrZoneNotFound):
		response.WriteError(c, http.StatusNotFound, "zone not found")
		log.Warn("zone not found", logger.Err(err))
	case errors.Is(err, service.ErrSlotNotFound):
		response.WriteError(c, http.StatusNotFound, "slot not found")
		log.Warn("slot not found", logger.Err(err))
	case errors.Is(err, service.ErrProductNotFound):
		response.WriteError(c, http.StatusNotFound, "product not found")
		log.Warn("product not found", logger.Err(err))
	case errors.Is(err, service.ErrIntakeItemNotFound):
		response.WriteError(c, http.StatusBadRequest, "intake item not found")
		log.Warn("intake item not found", logger.Err(err))
	case errors.Is(err, service.ErrInvalidStatusTransition):
		response.WriteError(c, http.StatusConflict, "invalid intake request status transition")
		log.Warn("invalid intake request status transition", logger.Err(err))
	case errors.Is(err, service.ErrSlotCapacityExceeded):
		response.WriteError(c, http.StatusConflict, "slot capacity exceeded")
		log.Warn("slot capacity exceeded", logger.Err(err))
	case errors.Is(err, service.ErrInsufficientCapacity):
		response.WriteError(c, http.StatusConflict, "insufficient zone capacity")
		log.Warn("insufficient zone capacity", logger.Err(err))
	case errors.Is(err, service.ErrIntakeNotAcceptedByWarehouse):
		response.WriteError(c, http.StatusConflict, "warehouse cannot accept intake request")
		log.Warn("warehouse cannot accept intake request", logger.Err(err))
	case errors.As(err, &ve):
		response.WriteServiceValidationError(c, ve)
		log.Warn("validation failed", logger.Err(err))
	case errors.Is(err, service.ErrProductServiceUnavailable),
		errors.Is(err, service.ErrCertificateServiceUnavailable):
		response.WriteInternalServerError(c)
		log.Error("dependent service unavailable", logger.Err(err))
	default:
		response.WriteInternalServerError(c)
		log.Error("internal server error", logger.Err(err))
	}
}
