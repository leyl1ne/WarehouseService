package intake_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	intakemodel "github.com/leyl1ne/WarehouseService/internal/model/intake"
	zonemodel "github.com/leyl1ne/WarehouseService/internal/model/zone"
	"github.com/leyl1ne/WarehouseService/internal/service"
	fulfillmentservice "github.com/leyl1ne/WarehouseService/internal/service/fulfillment"
	intakeservice "github.com/leyl1ne/WarehouseService/internal/service/intake"
	intakehandler "github.com/leyl1ne/WarehouseService/internal/transport/http/handler/intake"
	"github.com/leyl1ne/WarehouseService/internal/transport/http/handler/intake/mocks"
	"github.com/leyl1ne/WarehouseService/pkg/logger"
	"github.com/leyl1ne/WarehouseService/pkg/logger/zl"

	// Регистрирует имена полей из json/form-тегов в валидаторе (router.init).
	_ "github.com/leyl1ne/WarehouseService/internal/transport/http/router"
)

func testDiscardLogger(t *testing.T) logger.Logger {
	t.Helper()

	l, err := zl.NewZerologLogger(logger.Config{Level: "debug", Format: "", Output: "discard"})
	require.NoError(t, err)
	return l
}

func setupRouter(h *intakehandler.Handler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/intake-requests", h.CreateIntakeRequest())
	r.GET("/intake-requests", h.ListIntakeRequests())
	r.GET("/intake-requests/:id", h.GetIntakeRequest())
	r.GET("/intake-requests/:id/find-warehouses", h.FindWarehouses())
	r.POST("/intake-requests/:id/schedule", h.ScheduleIntake())
	r.POST("/intake-requests/:id/confirm", h.ConfirmIntake())
	r.POST("/intake-requests/:id/reject", h.RejectIntake())
	return r
}

func stringPtr(s string) *string {
	return &s
}

func float64Ptr(v float64) *float64 {
	return &v
}

// doRequest отправляет запрос с JSON-телом (body == nil — без тела).
func doRequest(t *testing.T, r *gin.Engine, method, target string, body any) *httptest.ResponseRecorder {
	t.Helper()

	var payload []byte
	if body != nil {
		var err error

		payload, err = json.Marshal(body)
		require.NoError(t, err)
	}

	req := httptest.NewRequest(method, target, bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	return rec
}

func decodeBody(t *testing.T, rec *httptest.ResponseRecorder, v any) {
	t.Helper()

	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), v))
}

func requireErrorMessage(t *testing.T, rec *httptest.ResponseRecorder, status int, message string) {
	t.Helper()

	assert.Equal(t, status, rec.Code)

	var resp struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	decodeBody(t, rec, &resp)
	assert.Equal(t, message, resp.Error.Message)
}

func requireValidationFields(t *testing.T, rec *httptest.ResponseRecorder, expected map[string]string) {
	t.Helper()

	assert.Equal(t, http.StatusUnprocessableEntity, rec.Code)

	var resp struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
		Fields map[string]string `json:"fields"`
	}
	decodeBody(t, rec, &resp)
	assert.Equal(t, "validation failed", resp.Error.Message)
	assert.Equal(t, expected, resp.Fields)
}

func sampleDetail(status intakemodel.Status) *intakeservice.IntakeRequestDetailOutput {
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	requestID, warehouseID, slotID, certificateID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	batch := "B-2026-12-01"
	productionDate := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	received := 98.5

	return &intakeservice.IntakeRequestDetailOutput{
		IntakeRequestOutput: intakeservice.IntakeRequestOutput{
			ID:              requestID,
			SellerCompanyID: uuid.New(),
			WarehouseID:     &warehouseID,
			SlotID:          &slotID,
			Status:          status,
			CreatedAt:       now,
			UpdatedAt:       now,
		},
		Items: []intakeservice.IntakeItemOutput{{
			ID:               uuid.New(),
			IntakeRequestID:  requestID,
			ProductID:        uuid.New(),
			CertificateID:    &certificateID,
			ExpectedQuantity: 100,
			ReceivedQuantity: &received,
			BatchNumber:      &batch,
			ProductionDate:   &productionDate,
			TemperatureZone:  zonemodel.TemperatureZoneChilled,
		}},
	}
}

// --- CreateIntakeRequest ---

func TestIntakeHandler_CreateIntakeRequest(t *testing.T) {
	t.Run("success — 201, body is mapped to the service input", func(t *testing.T) {
		productID, certificateID := uuid.New(), uuid.New()
		created := sampleDetail(intakemodel.StatusCreated)
		productionDate := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

		mockSvc := mocks.NewIntakeService(t)
		mockSvc.On("CreateIntakeRequest", mock.Anything, mock.MatchedBy(func(in intakeservice.CreateIntakeRequestInput) bool {
			if len(in.Items) != 1 {
				return false
			}

			item := in.Items[0]

			return item.ProductID == productID &&
				item.CertificateID != nil && *item.CertificateID == certificateID &&
				item.ExpectedQuantity == 120.5 &&
				item.BatchNumber != nil && *item.BatchNumber == "B-2026-12-01" &&
				item.ProductionDate != nil && item.ProductionDate.Equal(productionDate) &&
				item.ExpirationDate == nil &&
				item.TemperatureZone == zonemodel.TemperatureZoneChilled
		})).Return(created, nil).Once()

		r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))
		rec := doRequest(t, r, http.MethodPost, "/intake-requests", map[string]any{
			"items": []map[string]any{{
				"product_id":        productID.String(),
				"certificate_id":    certificateID.String(),
				"expected_quantity": 120.5,
				"batch_number":      "B-2026-12-01",
				"production_date":   "2026-12-01",
				"temperature_zone":  "chilled",
			}},
		})

		require.Equal(t, http.StatusCreated, rec.Code)

		var resp intakehandler.IntakeRequestResponse
		decodeBody(t, rec, &resp)
		assert.Equal(t, created.ID, resp.ID)
		assert.Equal(t, created.SellerCompanyID, resp.SellerCompanyID)
		assert.Equal(t, "created", resp.Status)
		assert.Equal(t, "2026-12-20T10:00:00Z", resp.CreatedAt)
		assert.Nil(t, resp.ScheduledAt)
	})

	t.Run("validation — errors are reported with the item path", func(t *testing.T) {
		mockSvc := mocks.NewIntakeService(t)
		r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodPost, "/intake-requests", map[string]any{
			"items": []map[string]any{
				{},
				{"product_id": uuid.NewString(), "expected_quantity": 10, "temperature_zone": "freezing"},
			},
		})

		requireValidationFields(t, rec, map[string]string{
			"items[0].product_id":        "field is required",
			"items[0].expected_quantity": "field is required",
			"items[0].temperature_zone":  "field is required",
			"items[1].temperature_zone":  "invalid value",
		})
	})

	t.Run("validation — empty items", func(t *testing.T) {
		mockSvc := mocks.NewIntakeService(t)
		r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodPost, "/intake-requests", map[string]any{"items": []map[string]any{}})

		requireValidationFields(t, rec, map[string]string{"items": "too short or below minimum"})
	})

	t.Run("validation — invalid date", func(t *testing.T) {
		mockSvc := mocks.NewIntakeService(t)
		r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodPost, "/intake-requests", map[string]any{
			"items": []map[string]any{{
				"product_id":        uuid.NewString(),
				"expected_quantity": 10,
				"production_date":   "01.12.2026",
				"temperature_zone":  "ambient",
			}},
		})

		requireValidationFields(t, rec, map[string]string{
			"items[0].production_date": "invalid date format, expected YYYY-MM-DD",
		})
	})

	t.Run("forbidden — 403", func(t *testing.T) {
		mockSvc := mocks.NewIntakeService(t)
		mockSvc.On("CreateIntakeRequest", mock.Anything, mock.Anything).Return(nil, service.ErrForbidden).Once()
		r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodPost, "/intake-requests", map[string]any{
			"items": []map[string]any{{
				"product_id":        uuid.NewString(),
				"expected_quantity": 10,
				"temperature_zone":  "ambient",
			}},
		})

		requireErrorMessage(t, rec, http.StatusForbidden, "forbidden")
	})

	t.Run("unexpected error — 500", func(t *testing.T) {
		mockSvc := mocks.NewIntakeService(t)
		mockSvc.On("CreateIntakeRequest", mock.Anything, mock.Anything).Return(nil, errors.New("db connection lost")).Once()
		r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodPost, "/intake-requests", map[string]any{
			"items": []map[string]any{{
				"product_id":        uuid.NewString(),
				"expected_quantity": 10,
				"temperature_zone":  "ambient",
			}},
		})

		requireErrorMessage(t, rec, http.StatusInternalServerError, "internal server error")
	})
}

// --- ListIntakeRequests ---

func TestIntakeHandler_ListIntakeRequests(t *testing.T) {
	t.Run("success — filters and pagination are passed through", func(t *testing.T) {
		warehouseID := uuid.New()
		status := intakemodel.StatusScheduled
		scheduled := sampleDetail(intakemodel.StatusScheduled)

		mockSvc := mocks.NewIntakeService(t)
		mockSvc.On("ListIntakeRequests", mock.Anything, intakeservice.IntakeRequestFilter{Status: &status, WarehouseID: &warehouseID}, 2, 5).
			Return(&intakeservice.IntakeRequestListOutput{
				Requests: []intakeservice.IntakeRequestOutput{scheduled.IntakeRequestOutput},
				Total:    12,
			}, nil).
			Once()

		r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))
		query := url.Values{"status": {"scheduled"}, "warehouse_id": {warehouseID.String()}, "page": {"2"}, "limit": {"5"}}
		rec := doRequest(t, r, http.MethodGet, "/intake-requests?"+query.Encode(), nil)

		require.Equal(t, http.StatusOK, rec.Code)

		var resp intakehandler.IntakeRequestListResponse
		decodeBody(t, rec, &resp)
		assert.Equal(t, 12, resp.Total)
		assert.Equal(t, 2, resp.Page)
		assert.Equal(t, 5, resp.Limit)
		require.Len(t, resp.Requests, 1)
		assert.Equal(t, scheduled.ID, resp.Requests[0].ID)
		assert.Equal(t, "scheduled", resp.Requests[0].Status)
		require.NotNil(t, resp.Requests[0].WarehouseID)
		assert.Equal(t, *scheduled.WarehouseID, *resp.Requests[0].WarehouseID)
	})

	t.Run("success — no filters, empty page", func(t *testing.T) {
		mockSvc := mocks.NewIntakeService(t)
		mockSvc.On("ListIntakeRequests", mock.Anything, intakeservice.IntakeRequestFilter{}, 1, 20).
			Return(&intakeservice.IntakeRequestListOutput{}, nil).
			Once()

		r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))
		rec := doRequest(t, r, http.MethodGet, "/intake-requests", nil)

		require.Equal(t, http.StatusOK, rec.Code)

		var resp intakehandler.IntakeRequestListResponse
		decodeBody(t, rec, &resp)
		assert.Equal(t, 1, resp.Page)
		assert.Equal(t, 20, resp.Limit)
		assert.Empty(t, resp.Requests)
		assert.NotNil(t, resp.Requests)
	})

	for _, tc := range []struct {
		name   string
		query  url.Values
		fields map[string]string
	}{
		{
			name:   "unknown status",
			query:  url.Values{"status": {"done"}},
			fields: map[string]string{"status": "invalid value"},
		},
		{
			name:   "invalid warehouse_id",
			query:  url.Values{"warehouse_id": {"not-a-uuid"}},
			fields: map[string]string{"warehouse_id": "invalid uuid"},
		},
	} {
		t.Run("validation — "+tc.name, func(t *testing.T) {
			mockSvc := mocks.NewIntakeService(t)
			r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))

			rec := doRequest(t, r, http.MethodGet, "/intake-requests?"+tc.query.Encode(), nil)

			requireValidationFields(t, rec, tc.fields)
		})
	}

	t.Run("forbidden — 403", func(t *testing.T) {
		mockSvc := mocks.NewIntakeService(t)
		mockSvc.On("ListIntakeRequests", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
			Return(nil, service.ErrForbidden).
			Once()
		r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodGet, "/intake-requests", nil)

		requireErrorMessage(t, rec, http.StatusForbidden, "forbidden")
	})
}

// --- GetIntakeRequest ---

func TestIntakeHandler_GetIntakeRequest(t *testing.T) {
	t.Run("success — 200 with items", func(t *testing.T) {
		completed := sampleDetail(intakemodel.StatusCompleted)

		mockSvc := mocks.NewIntakeService(t)
		mockSvc.On("GetIntakeRequestByID", mock.Anything, completed.ID).Return(completed, nil).Once()

		r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))
		rec := doRequest(t, r, http.MethodGet, "/intake-requests/"+completed.ID.String(), nil)

		require.Equal(t, http.StatusOK, rec.Code)

		var resp intakehandler.IntakeRequestDetailResponse
		decodeBody(t, rec, &resp)
		assert.Equal(t, completed.ID, resp.ID)
		assert.Equal(t, "completed", resp.Status)
		require.Len(t, resp.Items, 1)
		item := resp.Items[0]
		assert.Equal(t, completed.Items[0].ID, item.ID)
		assert.Equal(t, completed.Items[0].ProductID, item.ProductID)
		assert.Equal(t, completed.Items[0].CertificateID, item.CertificateID)
		assert.Equal(t, 100.0, item.ExpectedQuantity)
		require.NotNil(t, item.ReceivedQuantity)
		assert.Equal(t, 98.5, *item.ReceivedQuantity)
		require.NotNil(t, item.BatchNumber)
		assert.Equal(t, "B-2026-12-01", *item.BatchNumber)
		require.NotNil(t, item.ProductionDate)
		assert.Equal(t, "2026-12-01", *item.ProductionDate)
		assert.Nil(t, item.ExpirationDate)
		assert.Equal(t, "chilled", item.TemperatureZone)
	})

	t.Run("invalid id — 400", func(t *testing.T) {
		mockSvc := mocks.NewIntakeService(t)
		r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodGet, "/intake-requests/not-a-uuid", nil)

		requireErrorMessage(t, rec, http.StatusBadRequest, "invalid intake request id")
	})

	t.Run("not found — 404", func(t *testing.T) {
		mockSvc := mocks.NewIntakeService(t)
		mockSvc.On("GetIntakeRequestByID", mock.Anything, mock.Anything).Return(nil, service.ErrIntakeRequestNotFound).Once()
		r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodGet, "/intake-requests/"+uuid.NewString(), nil)

		requireErrorMessage(t, rec, http.StatusNotFound, "intake request not found")
	})
}

// --- FindWarehouses ---

func TestIntakeHandler_FindWarehouses(t *testing.T) {
	t.Run("success — 200 with suggestions", func(t *testing.T) {
		requestID := uuid.New()
		distance := 12.35
		suggestion := fulfillmentservice.Suggestion{
			WarehouseID:        uuid.New(),
			WarehouseCompanyID: uuid.New(),
			Name:               "ColdHub Moscow",
			Address:            "Lenina 1",
			City:               "Moscow",
			ZoneID:             uuid.New(),
			TemperatureZone:    zonemodel.TemperatureZoneChilled,
			FreeCapacity:       750,
			DistanceKm:         &distance,
		}

		mockSvc := mocks.NewIntakeService(t)
		mockSvc.On("FindWarehouses", mock.Anything, requestID, intakeservice.FindWarehousesInput{}).
			Return([]fulfillmentservice.Suggestion{suggestion}, nil).
			Once()

		r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))
		rec := doRequest(t, r, http.MethodGet, "/intake-requests/"+requestID.String()+"/find-warehouses", nil)

		require.Equal(t, http.StatusOK, rec.Code)

		var resp intakehandler.WarehouseSuggestionsResponse
		decodeBody(t, rec, &resp)
		require.Len(t, resp.Suggestions, 1)
		got := resp.Suggestions[0]
		assert.Equal(t, suggestion.WarehouseID, got.WarehouseID)
		assert.Equal(t, suggestion.WarehouseCompanyID, got.WarehouseCompanyID)
		assert.Equal(t, "ColdHub Moscow", got.Name)
		assert.Equal(t, suggestion.ZoneID, got.ZoneID)
		assert.Equal(t, "chilled", got.TemperatureZone)
		assert.Equal(t, 750.0, got.FreeCapacity)
		require.NotNil(t, got.DistanceKm)
		assert.Equal(t, 12.35, *got.DistanceKm)
	})

	t.Run("coordinates are passed to the service", func(t *testing.T) {
		requestID := uuid.New()

		mockSvc := mocks.NewIntakeService(t)
		mockSvc.On("FindWarehouses", mock.Anything, requestID, intakeservice.FindWarehousesInput{
			Location: &fulfillmentservice.Location{Lat: 55.7, Lon: 37.6},
		}).Return([]fulfillmentservice.Suggestion{}, nil).Once()

		r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))
		query := url.Values{"buyer_lat": {"55.7"}, "buyer_lon": {"37.6"}}
		rec := doRequest(t, r, http.MethodGet, "/intake-requests/"+requestID.String()+"/find-warehouses?"+query.Encode(), nil)

		require.Equal(t, http.StatusOK, rec.Code)
		assert.JSONEq(t, `{"suggestions": []}`, rec.Body.String())
	})

	t.Run("only latitude — 400", func(t *testing.T) {
		mockSvc := mocks.NewIntakeService(t)
		r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodGet, "/intake-requests/"+uuid.NewString()+"/find-warehouses?buyer_lat=55.7", nil)

		requireErrorMessage(t, rec, http.StatusBadRequest, "buyer_lat and buyer_lon must be passed together")
	})

	t.Run("validation — latitude out of range — 422", func(t *testing.T) {
		mockSvc := mocks.NewIntakeService(t)
		r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodGet, "/intake-requests/"+uuid.NewString()+"/find-warehouses?buyer_lat=91&buyer_lon=37.6", nil)

		requireValidationFields(t, rec, map[string]string{"buyer_lat": "must be less than or equal to 90"})
	})

	t.Run("invalid id — 400", func(t *testing.T) {
		mockSvc := mocks.NewIntakeService(t)
		r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodGet, "/intake-requests/not-a-uuid/find-warehouses", nil)

		requireErrorMessage(t, rec, http.StatusBadRequest, "invalid intake request id")
	})

	t.Run("not found — 404", func(t *testing.T) {
		mockSvc := mocks.NewIntakeService(t)
		mockSvc.On("FindWarehouses", mock.Anything, mock.Anything, mock.Anything).Return(nil, service.ErrIntakeRequestNotFound).Once()
		r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodGet, "/intake-requests/"+uuid.NewString()+"/find-warehouses", nil)

		requireErrorMessage(t, rec, http.StatusNotFound, "intake request not found")
	})

	t.Run("service validation — 422 with item paths", func(t *testing.T) {
		mockSvc := mocks.NewIntakeService(t)
		mockSvc.On("FindWarehouses", mock.Anything, mock.Anything, mock.Anything).
			Return(nil, service.NewValidationError(map[string]string{
				"items[0].temperature_zone": "does not match product storage requirements",
			})).
			Once()
		r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodGet, "/intake-requests/"+uuid.NewString()+"/find-warehouses", nil)

		requireValidationFields(t, rec, map[string]string{
			"items[0].temperature_zone": "does not match product storage requirements",
		})
	})

	t.Run("product service unavailable — 500", func(t *testing.T) {
		mockSvc := mocks.NewIntakeService(t)
		mockSvc.On("FindWarehouses", mock.Anything, mock.Anything, mock.Anything).
			Return(nil, fmt.Errorf("%s: %w", "service.intake.FindWarehouses", service.ErrProductServiceUnavailable)).
			Once()
		r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodGet, "/intake-requests/"+uuid.NewString()+"/find-warehouses", nil)

		requireErrorMessage(t, rec, http.StatusInternalServerError, "internal server error")
	})
}

// --- ScheduleIntake ---

func TestIntakeHandler_ScheduleIntake(t *testing.T) {
	t.Run("success — 200", func(t *testing.T) {
		requestID, warehouseID, slotID, zoneID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
		scheduledAt := time.Date(2026, 12, 25, 9, 30, 0, 0, time.UTC)

		mockSvc := mocks.NewIntakeService(t)
		mockSvc.On("ScheduleIntake", mock.Anything, requestID, intakeservice.ScheduleIntakeInput{
			WarehouseID: warehouseID,
			SlotID:      slotID,
			ZoneID:      &zoneID,
		}).Return(&intakeservice.IntakeRequestOutput{
			ID:          requestID,
			WarehouseID: &warehouseID,
			ZoneID:      &zoneID,
			SlotID:      &slotID,
			Status:      intakemodel.StatusScheduled,
			ScheduledAt: &scheduledAt,
		}, nil).Once()

		r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))
		rec := doRequest(t, r, http.MethodPost, "/intake-requests/"+requestID.String()+"/schedule", map[string]any{
			"warehouse_id": warehouseID.String(),
			"slot_id":      slotID.String(),
			"zone_id":      zoneID.String(),
		})

		require.Equal(t, http.StatusOK, rec.Code)

		var resp intakehandler.IntakeRequestResponse
		decodeBody(t, rec, &resp)
		assert.Equal(t, requestID, resp.ID)
		assert.Equal(t, "scheduled", resp.Status)
		require.NotNil(t, resp.WarehouseID)
		assert.Equal(t, warehouseID, *resp.WarehouseID)
		require.NotNil(t, resp.SlotID)
		assert.Equal(t, slotID, *resp.SlotID)
		require.NotNil(t, resp.ZoneID)
		assert.Equal(t, zoneID, *resp.ZoneID)
		require.NotNil(t, resp.ScheduledAt)
		assert.Equal(t, "2026-12-25T09:30:00Z", *resp.ScheduledAt)
	})

	t.Run("zone is optional", func(t *testing.T) {
		requestID := uuid.New()
		warehouseID, slotID := uuid.New(), uuid.New()

		mockSvc := mocks.NewIntakeService(t)
		mockSvc.On("ScheduleIntake", mock.Anything, requestID, intakeservice.ScheduleIntakeInput{
			WarehouseID: warehouseID,
			SlotID:      slotID,
		}).Return(&intakeservice.IntakeRequestOutput{ID: requestID, Status: intakemodel.StatusScheduled}, nil).Once()

		r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))
		rec := doRequest(t, r, http.MethodPost, "/intake-requests/"+requestID.String()+"/schedule", map[string]any{
			"warehouse_id": warehouseID.String(),
			"slot_id":      slotID.String(),
		})

		require.Equal(t, http.StatusOK, rec.Code)
	})

	t.Run("invalid id — 400", func(t *testing.T) {
		mockSvc := mocks.NewIntakeService(t)
		r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodPost, "/intake-requests/not-a-uuid/schedule", map[string]any{
			"warehouse_id": uuid.NewString(),
			"slot_id":      uuid.NewString(),
		})

		requireErrorMessage(t, rec, http.StatusBadRequest, "invalid intake request id")
	})

	t.Run("validation — missing slot_id — 422", func(t *testing.T) {
		mockSvc := mocks.NewIntakeService(t)
		r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodPost, "/intake-requests/"+uuid.NewString()+"/schedule", map[string]any{
			"warehouse_id": uuid.NewString(),
		})

		requireValidationFields(t, rec, map[string]string{"slot_id": "field is required"})
	})

	for _, tc := range []struct {
		name    string
		err     error
		status  int
		message string
	}{
		{name: "request not found — 404", err: service.ErrIntakeRequestNotFound, status: http.StatusNotFound, message: "intake request not found"},
		{name: "warehouse not found — 404", err: service.ErrWarehouseNotFound, status: http.StatusNotFound, message: "warehouse not found"},
		{name: "zone not found — 404", err: service.ErrZoneNotFound, status: http.StatusNotFound, message: "zone not found"},
		{name: "slot not found — 404", err: service.ErrSlotNotFound, status: http.StatusNotFound, message: "slot not found"},
		{name: "invalid status transition — 409", err: service.ErrInvalidStatusTransition, status: http.StatusConflict, message: "invalid intake request status transition"},
		{name: "slot capacity exceeded — 409", err: service.ErrSlotCapacityExceeded, status: http.StatusConflict, message: "slot capacity exceeded"},
		{name: "warehouse cannot accept the request — 409", err: service.ErrIntakeNotAcceptedByWarehouse, status: http.StatusConflict, message: "warehouse cannot accept intake request"},
		{name: "forbidden — 403", err: service.ErrForbidden, status: http.StatusForbidden, message: "forbidden"},
		{name: "unexpected error — 500", err: errors.New("db connection lost"), status: http.StatusInternalServerError, message: "internal server error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mockSvc := mocks.NewIntakeService(t)
			mockSvc.On("ScheduleIntake", mock.Anything, mock.Anything, mock.Anything).
				Return(nil, fmt.Errorf("%s: %w", "service.intake.ScheduleIntake", tc.err)).
				Once()
			r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))

			rec := doRequest(t, r, http.MethodPost, "/intake-requests/"+uuid.NewString()+"/schedule", map[string]any{
				"warehouse_id": uuid.NewString(),
				"slot_id":      uuid.NewString(),
			})

			requireErrorMessage(t, rec, tc.status, tc.message)
		})
	}
}

// --- ConfirmIntake ---

func TestIntakeHandler_ConfirmIntake(t *testing.T) {
	t.Run("success — 200 with received items", func(t *testing.T) {
		requestID := uuid.New()
		itemID, certificateID := uuid.New(), uuid.New()
		completed := sampleDetail(intakemodel.StatusCompleted)
		completed.ID = requestID
		completed.Items[0].IntakeRequestID = requestID

		mockSvc := mocks.NewIntakeService(t)
		mockSvc.On("ConfirmIntake", mock.Anything, requestID, intakeservice.ConfirmIntakeInput{
			Items: []intakemodel.ConfirmItem{{ItemID: itemID, ReceivedQuantity: 98.5, CertificateID: &certificateID}},
		}).Return(completed, nil).Once()

		r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))
		rec := doRequest(t, r, http.MethodPost, "/intake-requests/"+requestID.String()+"/confirm", map[string]any{
			"items": []map[string]any{{
				"item_id":           itemID.String(),
				"received_quantity": 98.5,
				"certificate_id":    certificateID.String(),
			}},
		})

		require.Equal(t, http.StatusOK, rec.Code)

		var resp intakehandler.IntakeRequestDetailResponse
		decodeBody(t, rec, &resp)
		assert.Equal(t, requestID, resp.ID)
		assert.Equal(t, "completed", resp.Status)
		require.Len(t, resp.Items, 1)
		require.NotNil(t, resp.Items[0].ReceivedQuantity)
		assert.Equal(t, 98.5, *resp.Items[0].ReceivedQuantity)
	})

	t.Run("certificate_id is optional", func(t *testing.T) {
		requestID, itemID := uuid.New(), uuid.New()

		mockSvc := mocks.NewIntakeService(t)
		mockSvc.On("ConfirmIntake", mock.Anything, requestID, intakeservice.ConfirmIntakeInput{
			Items: []intakemodel.ConfirmItem{{ItemID: itemID, ReceivedQuantity: 50}},
		}).Return(sampleDetail(intakemodel.StatusCompleted), nil).Once()

		r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))
		rec := doRequest(t, r, http.MethodPost, "/intake-requests/"+requestID.String()+"/confirm", map[string]any{
			"items": []map[string]any{{"item_id": itemID.String(), "received_quantity": 50}},
		})

		require.Equal(t, http.StatusOK, rec.Code)
	})

	t.Run("invalid id — 400", func(t *testing.T) {
		mockSvc := mocks.NewIntakeService(t)
		r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodPost, "/intake-requests/not-a-uuid/confirm", map[string]any{
			"items": []map[string]any{{"item_id": uuid.NewString(), "received_quantity": 50}},
		})

		requireErrorMessage(t, rec, http.StatusBadRequest, "invalid intake request id")
	})

	t.Run("validation — empty items — 422", func(t *testing.T) {
		mockSvc := mocks.NewIntakeService(t)
		r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodPost, "/intake-requests/"+uuid.NewString()+"/confirm", map[string]any{
			"items": []map[string]any{},
		})

		requireValidationFields(t, rec, map[string]string{"items": "too short or below minimum"})
	})

	t.Run("validation — missing received_quantity — 422", func(t *testing.T) {
		mockSvc := mocks.NewIntakeService(t)
		r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodPost, "/intake-requests/"+uuid.NewString()+"/confirm", map[string]any{
			"items": []map[string]any{{"item_id": uuid.NewString()}},
		})

		requireValidationFields(t, rec, map[string]string{"items[0].received_quantity": "field is required"})
	})

	t.Run("invalid certificate — request is rejected, 422", func(t *testing.T) {
		itemID := uuid.New()

		mockSvc := mocks.NewIntakeService(t)
		mockSvc.On("ConfirmIntake", mock.Anything, mock.Anything, mock.Anything).
			Return(nil, service.NewValidationError(map[string]string{
				"items[" + itemID.String() + "].certificate_id": "certificate is invalid",
			})).
			Once()
		r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodPost, "/intake-requests/"+uuid.NewString()+"/confirm", map[string]any{
			"items": []map[string]any{{"item_id": itemID.String(), "received_quantity": 50}},
		})

		requireValidationFields(t, rec, map[string]string{
			"items[" + itemID.String() + "].certificate_id": "certificate is invalid",
		})
	})

	for _, tc := range []struct {
		name    string
		err     error
		status  int
		message string
	}{
		{name: "request not found — 404", err: service.ErrIntakeRequestNotFound, status: http.StatusNotFound, message: "intake request not found"},
		{name: "invalid status transition — 409", err: service.ErrInvalidStatusTransition, status: http.StatusConflict, message: "invalid intake request status transition"},
		{name: "insufficient zone capacity — 409", err: service.ErrInsufficientCapacity, status: http.StatusConflict, message: "insufficient zone capacity"},
		{name: "unknown item — 400", err: service.ErrIntakeItemNotFound, status: http.StatusBadRequest, message: "intake item not found"},
		{name: "forbidden — 403", err: service.ErrForbidden, status: http.StatusForbidden, message: "forbidden"},
		{name: "certificate service unavailable — 500", err: service.ErrCertificateServiceUnavailable, status: http.StatusInternalServerError, message: "internal server error"},
		{name: "unexpected error — 500", err: errors.New("db connection lost"), status: http.StatusInternalServerError, message: "internal server error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mockSvc := mocks.NewIntakeService(t)
			mockSvc.On("ConfirmIntake", mock.Anything, mock.Anything, mock.Anything).
				Return(nil, fmt.Errorf("%s: %w", "service.intake.ConfirmIntake", tc.err)).
				Once()
			r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))

			rec := doRequest(t, r, http.MethodPost, "/intake-requests/"+uuid.NewString()+"/confirm", map[string]any{
				"items": []map[string]any{{"item_id": uuid.NewString(), "received_quantity": 50}},
			})

			requireErrorMessage(t, rec, tc.status, tc.message)
		})
	}
}

// --- RejectIntake ---

func TestIntakeHandler_RejectIntake(t *testing.T) {
	t.Run("success — 200", func(t *testing.T) {
		requestID := uuid.New()
		reason := intakemodel.RejectionReasonProductSpoiled
		receivedAt := time.Date(2026, 12, 25, 11, 0, 0, 0, time.UTC)

		mockSvc := mocks.NewIntakeService(t)
		mockSvc.On("RejectIntake", mock.Anything, requestID, intakeservice.RejectIntakeInput{
			Reason:  intakemodel.RejectionReasonProductSpoiled,
			Details: stringPtr("Visible mold on 30% of apples"),
		}).Return(&intakeservice.IntakeRequestOutput{
			ID:              requestID,
			Status:          intakemodel.StatusRejected,
			RejectionReason: &reason,
			ReceivedAt:      &receivedAt,
		}, nil).Once()

		r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))
		rec := doRequest(t, r, http.MethodPost, "/intake-requests/"+requestID.String()+"/reject", map[string]any{
			"reason":  "product_spoiled",
			"details": "Visible mold on 30% of apples",
		})

		require.Equal(t, http.StatusOK, rec.Code)

		var resp intakehandler.IntakeRequestResponse
		decodeBody(t, rec, &resp)
		assert.Equal(t, requestID, resp.ID)
		assert.Equal(t, "rejected", resp.Status)
		require.NotNil(t, resp.RejectionReason)
		assert.Equal(t, "product_spoiled", *resp.RejectionReason)
		require.NotNil(t, resp.ReceivedAt)
		assert.Equal(t, "2026-12-25T11:00:00Z", *resp.ReceivedAt)
	})

	t.Run("details are optional", func(t *testing.T) {
		requestID := uuid.New()

		mockSvc := mocks.NewIntakeService(t)
		mockSvc.On("RejectIntake", mock.Anything, requestID, intakeservice.RejectIntakeInput{
			Reason: intakemodel.RejectionReasonSlotMissed,
		}).Return(&intakeservice.IntakeRequestOutput{ID: requestID, Status: intakemodel.StatusRejected}, nil).Once()

		r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))
		rec := doRequest(t, r, http.MethodPost, "/intake-requests/"+requestID.String()+"/reject", map[string]any{
			"reason": "slot_missed",
		})

		require.Equal(t, http.StatusOK, rec.Code)
	})

	t.Run("validation — unknown reason — 422", func(t *testing.T) {
		mockSvc := mocks.NewIntakeService(t)
		r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodPost, "/intake-requests/"+uuid.NewString()+"/reject", map[string]any{
			"reason": "changed_my_mind",
		})

		requireValidationFields(t, rec, map[string]string{"reason": "invalid value"})
	})

	t.Run("invalid id — 400", func(t *testing.T) {
		mockSvc := mocks.NewIntakeService(t)
		r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodPost, "/intake-requests/not-a-uuid/reject", map[string]any{
			"reason": "slot_missed",
		})

		requireErrorMessage(t, rec, http.StatusBadRequest, "invalid intake request id")
	})

	for _, tc := range []struct {
		name    string
		err     error
		status  int
		message string
	}{
		{name: "request not found — 404", err: service.ErrIntakeRequestNotFound, status: http.StatusNotFound, message: "intake request not found"},
		{name: "invalid status transition — 409", err: service.ErrInvalidStatusTransition, status: http.StatusConflict, message: "invalid intake request status transition"},
		{name: "forbidden — 403", err: service.ErrForbidden, status: http.StatusForbidden, message: "forbidden"},
		{name: "unexpected error — 500", err: errors.New("db connection lost"), status: http.StatusInternalServerError, message: "internal server error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mockSvc := mocks.NewIntakeService(t)
			mockSvc.On("RejectIntake", mock.Anything, mock.Anything, mock.Anything).
				Return(nil, fmt.Errorf("%s: %w", "service.intake.RejectIntake", tc.err)).
				Once()
			r := setupRouter(intakehandler.NewHandler(testDiscardLogger(t), mockSvc))

			rec := doRequest(t, r, http.MethodPost, "/intake-requests/"+uuid.NewString()+"/reject", map[string]any{
				"reason": "slot_missed",
			})

			requireErrorMessage(t, rec, tc.status, tc.message)
		})
	}
}
