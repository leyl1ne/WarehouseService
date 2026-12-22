package warehouse_test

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

	zonemodel "github.com/leyl1ne/WarehouseService/internal/model/zone"
	"github.com/leyl1ne/WarehouseService/internal/service"
	warehouseservice "github.com/leyl1ne/WarehouseService/internal/service/warehouse"
	warehousehandler "github.com/leyl1ne/WarehouseService/internal/transport/http/handler/warehouse"
	"github.com/leyl1ne/WarehouseService/internal/transport/http/handler/warehouse/mocks"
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

func setupRouter(h *warehousehandler.Handler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/warehouses", h.ListWarehouses())
	r.GET("/warehouses/:id", h.GetWarehouse())
	r.GET("/warehouses/:id/capacity", h.GetWarehouseCapacity())
	r.GET("/warehouses/:id/slots", h.ListWarehouseSlots())
	r.POST("/admin/warehouses", h.CreateWarehouse())
	r.POST("/admin/warehouses/:id/zones", h.AddZone())
	r.POST("/admin/warehouses/:id/acceptance", h.AddCategoryAcceptance())
	return r
}

func boolPtr(v bool) *bool {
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

func sampleWarehouse() warehouseservice.WarehouseOutput {
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	lat, lon := 55.7558, 37.6173

	return warehouseservice.WarehouseOutput{
		ID:        uuid.New(),
		CompanyID: uuid.New(),
		Name:      "ColdHub Moscow",
		Address:   "Lenina 1",
		City:      "Moscow",
		Latitude:  &lat,
		Longitude: &lon,
		IsActive:  true,
		CreatedAt: now,
		UpdatedAt: now,
	}
}

func sampleZone(warehouseID uuid.UUID, zone zonemodel.TemperatureZone, total, used float64) warehouseservice.ZoneOutput {
	humidity := 85.0

	return warehouseservice.ZoneOutput{
		ID:              uuid.New(),
		WarehouseID:     warehouseID,
		TemperatureZone: zone,
		TemperatureMin:  0,
		TemperatureMax:  7,
		HumidityMin:     &humidity,
		TotalCapacity:   total,
		UsedCapacity:    used,
		FreeCapacity:    total - used,
		IsActive:        true,
	}
}

// --- ListWarehouses ---

func TestWarehouseHandler_ListWarehouses(t *testing.T) {
	t.Run("success — defaults: page=1, limit=20, is_active=true", func(t *testing.T) {
		w := sampleWarehouse()
		city := "Moscow"

		mockSvc := mocks.NewWarehouseService(t)
		mockSvc.On("ListWarehouses", mock.Anything, warehouseservice.WarehouseFilter{City: &city, IsActive: boolPtr(true)}, 1, 20).
			Return(&warehouseservice.WarehouseListOutput{Warehouses: []warehouseservice.WarehouseOutput{w}, Total: 1}, nil).
			Once()

		r := setupRouter(warehousehandler.NewHandler(testDiscardLogger(t), mockSvc))
		rec := doRequest(t, r, http.MethodGet, "/warehouses?city=Moscow", nil)

		require.Equal(t, http.StatusOK, rec.Code)

		var resp warehousehandler.WarehouseListResponse
		decodeBody(t, rec, &resp)
		assert.Equal(t, 1, resp.Total)
		assert.Equal(t, 1, resp.Page)
		assert.Equal(t, 20, resp.Limit)
		require.Len(t, resp.Warehouses, 1)
		assert.Equal(t, w.ID, resp.Warehouses[0].ID)
		assert.Equal(t, w.CompanyID, resp.Warehouses[0].CompanyID)
		assert.Equal(t, "ColdHub Moscow", resp.Warehouses[0].Name)
		assert.Equal(t, "2026-12-20T10:00:00Z", resp.Warehouses[0].CreatedAt)
	})

	t.Run("is_active=false and pagination are passed through", func(t *testing.T) {
		mockSvc := mocks.NewWarehouseService(t)
		mockSvc.On("ListWarehouses", mock.Anything, warehouseservice.WarehouseFilter{IsActive: boolPtr(false)}, 2, 5).
			Return(&warehouseservice.WarehouseListOutput{}, nil).
			Once()

		r := setupRouter(warehousehandler.NewHandler(testDiscardLogger(t), mockSvc))
		rec := doRequest(t, r, http.MethodGet, "/warehouses?is_active=false&page=2&limit=5", nil)

		require.Equal(t, http.StatusOK, rec.Code)

		var resp warehousehandler.WarehouseListResponse
		decodeBody(t, rec, &resp)
		assert.Equal(t, 2, resp.Page)
		assert.Equal(t, 5, resp.Limit)
		assert.Empty(t, resp.Warehouses)
		assert.NotNil(t, resp.Warehouses)
	})

	for _, tc := range []struct {
		name    string
		query   string
		field   string
		message string
	}{
		{name: "negative page", query: "page=-1", field: "page", message: "too short or below minimum"},
		{name: "limit above maximum", query: "limit=101", field: "limit", message: "too long or above maximum"},
	} {
		t.Run("validation — "+tc.name, func(t *testing.T) {
			mockSvc := mocks.NewWarehouseService(t)
			r := setupRouter(warehousehandler.NewHandler(testDiscardLogger(t), mockSvc))

			rec := doRequest(t, r, http.MethodGet, "/warehouses?"+tc.query, nil)

			requireValidationFields(t, rec, map[string]string{tc.field: tc.message})
		})
	}

	t.Run("non-numeric page — 400", func(t *testing.T) {
		mockSvc := mocks.NewWarehouseService(t)
		r := setupRouter(warehousehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodGet, "/warehouses?page=abc", nil)

		requireErrorMessage(t, rec, http.StatusBadRequest, "invalid request body")
	})

	t.Run("service error — 500", func(t *testing.T) {
		mockSvc := mocks.NewWarehouseService(t)
		mockSvc.On("ListWarehouses", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
			Return(nil, errors.New("db connection lost")).
			Once()
		r := setupRouter(warehousehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodGet, "/warehouses", nil)

		requireErrorMessage(t, rec, http.StatusInternalServerError, "internal server error")
	})
}

// --- GetWarehouse ---

func TestWarehouseHandler_GetWarehouse(t *testing.T) {
	t.Run("success — warehouse with zones and acceptances", func(t *testing.T) {
		w := sampleWarehouse()
		chilled := sampleZone(w.ID, zonemodel.TemperatureZoneChilled, 1000, 250)
		acceptance := warehouseservice.AcceptanceOutput{
			ID:              uuid.New(),
			WarehouseID:     w.ID,
			ZoneID:          chilled.ID,
			CategoryID:      uuid.New(),
			TemperatureZone: zonemodel.TemperatureZoneChilled,
			CreatedAt:       time.Date(2026, 12, 20, 11, 0, 0, 0, time.UTC),
		}

		mockSvc := mocks.NewWarehouseService(t)
		mockSvc.On("GetWarehouseDetail", mock.Anything, w.ID).
			Return(&warehouseservice.WarehouseDetailOutput{
				Warehouse:   w,
				Zones:       []warehouseservice.ZoneOutput{chilled},
				Acceptances: []warehouseservice.AcceptanceOutput{acceptance},
			}, nil).
			Once()

		r := setupRouter(warehousehandler.NewHandler(testDiscardLogger(t), mockSvc))
		rec := doRequest(t, r, http.MethodGet, "/warehouses/"+w.ID.String(), nil)

		require.Equal(t, http.StatusOK, rec.Code)

		var resp warehousehandler.WarehouseDetailResponse
		decodeBody(t, rec, &resp)
		assert.Equal(t, w.ID, resp.Warehouse.ID)
		assert.Equal(t, 55.7558, *resp.Warehouse.Latitude)
		require.Len(t, resp.Zones, 1)
		assert.Equal(t, chilled.ID, resp.Zones[0].ID)
		assert.Equal(t, "chilled", resp.Zones[0].TemperatureZone)
		assert.Equal(t, 7.0, resp.Zones[0].TemperatureMax)
		require.NotNil(t, resp.Zones[0].HumidityMin)
		assert.Equal(t, 85.0, *resp.Zones[0].HumidityMin)
		assert.Equal(t, 750.0, resp.Zones[0].FreeCapacity)
		require.Len(t, resp.Acceptances, 1)
		assert.Equal(t, acceptance.CategoryID, resp.Acceptances[0].CategoryID)
		assert.Equal(t, "chilled", resp.Acceptances[0].TemperatureZone)
		assert.Equal(t, "2026-12-20T11:00:00Z", resp.Acceptances[0].CreatedAt)
	})

	t.Run("warehouse without zones renders empty arrays", func(t *testing.T) {
		w := sampleWarehouse()

		mockSvc := mocks.NewWarehouseService(t)
		mockSvc.On("GetWarehouseDetail", mock.Anything, w.ID).
			Return(&warehouseservice.WarehouseDetailOutput{Warehouse: w}, nil).
			Once()

		r := setupRouter(warehousehandler.NewHandler(testDiscardLogger(t), mockSvc))
		rec := doRequest(t, r, http.MethodGet, "/warehouses/"+w.ID.String(), nil)

		require.Equal(t, http.StatusOK, rec.Code)

		var resp map[string]json.RawMessage
		decodeBody(t, rec, &resp)
		assert.JSONEq(t, "[]", string(resp["zones"]))
		assert.JSONEq(t, "[]", string(resp["acceptance"]))
	})

	t.Run("invalid id — 400", func(t *testing.T) {
		mockSvc := mocks.NewWarehouseService(t)
		r := setupRouter(warehousehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodGet, "/warehouses/not-a-uuid", nil)

		requireErrorMessage(t, rec, http.StatusBadRequest, "invalid warehouse id")
	})

	t.Run("not found — 404", func(t *testing.T) {
		mockSvc := mocks.NewWarehouseService(t)
		mockSvc.On("GetWarehouseDetail", mock.Anything, mock.Anything).
			Return(nil, fmt.Errorf("%s: %w", "service.warehouse.GetWarehouseDetail", service.ErrWarehouseNotFound)).
			Once()
		r := setupRouter(warehousehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodGet, "/warehouses/"+uuid.NewString(), nil)

		requireErrorMessage(t, rec, http.StatusNotFound, "warehouse not found")
	})

	t.Run("unexpected error — 500", func(t *testing.T) {
		mockSvc := mocks.NewWarehouseService(t)
		mockSvc.On("GetWarehouseDetail", mock.Anything, mock.Anything).
			Return(nil, errors.New("db connection lost")).
			Once()
		r := setupRouter(warehousehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodGet, "/warehouses/"+uuid.NewString(), nil)

		requireErrorMessage(t, rec, http.StatusInternalServerError, "internal server error")
	})
}

// --- GetWarehouseCapacity ---

func TestWarehouseHandler_GetWarehouseCapacity(t *testing.T) {
	t.Run("success — totals and per-zone capacity", func(t *testing.T) {
		w := sampleWarehouse()
		chilled := sampleZone(w.ID, zonemodel.TemperatureZoneChilled, 1000, 250)
		frozen := sampleZone(w.ID, zonemodel.TemperatureZoneFrozen, 500, 100)

		mockSvc := mocks.NewWarehouseService(t)
		mockSvc.On("GetWarehouseCapacity", mock.Anything, w.ID).
			Return(&warehouseservice.WarehouseCapacityOutput{
				WarehouseID:   w.ID,
				TotalCapacity: 1500,
				UsedCapacity:  350,
				FreeCapacity:  1150,
				Zones: []warehouseservice.ZoneCapacityOutput{
					{ZoneID: chilled.ID, TemperatureZone: zonemodel.TemperatureZoneChilled, Total: 1000, Used: 250, Free: 750},
					{ZoneID: frozen.ID, TemperatureZone: zonemodel.TemperatureZoneFrozen, Total: 500, Used: 100, Free: 400},
				},
			}, nil).
			Once()

		r := setupRouter(warehousehandler.NewHandler(testDiscardLogger(t), mockSvc))
		rec := doRequest(t, r, http.MethodGet, "/warehouses/"+w.ID.String()+"/capacity", nil)

		require.Equal(t, http.StatusOK, rec.Code)

		var resp warehousehandler.WarehouseCapacityResponse
		decodeBody(t, rec, &resp)
		assert.Equal(t, w.ID, resp.WarehouseID)
		assert.Equal(t, 1500.0, resp.TotalCapacity)
		assert.Equal(t, 350.0, resp.UsedCapacity)
		assert.Equal(t, 1150.0, resp.FreeCapacity)
		require.Len(t, resp.Zones, 2)
		assert.Equal(t, chilled.ID, resp.Zones[0].ZoneID)
		assert.Equal(t, "chilled", resp.Zones[0].TemperatureZone)
		assert.Equal(t, 750.0, resp.Zones[0].Free)
		assert.Equal(t, frozen.ID, resp.Zones[1].ZoneID)
		assert.Equal(t, 400.0, resp.Zones[1].Free)
	})

	t.Run("not found — 404", func(t *testing.T) {
		mockSvc := mocks.NewWarehouseService(t)
		mockSvc.On("GetWarehouseCapacity", mock.Anything, mock.Anything).
			Return(nil, service.ErrWarehouseNotFound).
			Once()
		r := setupRouter(warehousehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodGet, "/warehouses/"+uuid.NewString()+"/capacity", nil)

		requireErrorMessage(t, rec, http.StatusNotFound, "warehouse not found")
	})
}

// --- ListWarehouseSlots ---

func TestWarehouseHandler_ListWarehouseSlots(t *testing.T) {
	t.Run("success — window from the query", func(t *testing.T) {
		w := sampleWarehouse()
		zone := sampleZone(w.ID, zonemodel.TemperatureZoneFrozen, 500, 0)
		zoneID := zone.ID
		start := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

		mockSvc := mocks.NewWarehouseService(t)
		mockSvc.On("ListWarehouseSlots", mock.Anything, w.ID, start, 7).
			Return(&warehouseservice.SlotListOutput{Slots: []warehouseservice.SlotOutput{{
				ID:             uuid.New(),
				WarehouseID:    w.ID,
				ZoneID:         &zoneID,
				StartTime:      start,
				EndTime:        start.Add(time.Hour),
				MaxCapacity:    500,
				BookedCapacity: 120,
				IsActive:       true,
			}}}, nil).
			Once()

		r := setupRouter(warehousehandler.NewHandler(testDiscardLogger(t), mockSvc))
		query := url.Values{"from": {start.Format(time.RFC3339)}, "days": {"7"}}
		rec := doRequest(t, r, http.MethodGet, "/warehouses/"+w.ID.String()+"/slots?"+query.Encode(), nil)

		require.Equal(t, http.StatusOK, rec.Code)

		var resp warehousehandler.SlotListResponse
		decodeBody(t, rec, &resp)
		require.Len(t, resp.Slots, 1)
		assert.Equal(t, w.ID, resp.Slots[0].WarehouseID)
		require.NotNil(t, resp.Slots[0].ZoneID)
		assert.Equal(t, zoneID, *resp.Slots[0].ZoneID)
		assert.Equal(t, "2026-12-25T10:00:00Z", resp.Slots[0].StartTime)
		assert.Equal(t, "2026-12-25T11:00:00Z", resp.Slots[0].EndTime)
		assert.Equal(t, 500.0, resp.Slots[0].MaxCapacity)
		assert.Equal(t, 120.0, resp.Slots[0].BookedCapacity)
		assert.True(t, resp.Slots[0].IsActive)
	})

	t.Run("default window — 14 days from now", func(t *testing.T) {
		w := sampleWarehouse()

		mockSvc := mocks.NewWarehouseService(t)
		before := time.Now()
		mockSvc.On("ListWarehouseSlots", mock.Anything, w.ID, mock.MatchedBy(func(from time.Time) bool {
			return !from.Before(before) && !from.After(time.Now())
		}), 14).
			Return(&warehouseservice.SlotListOutput{}, nil).
			Once()

		r := setupRouter(warehousehandler.NewHandler(testDiscardLogger(t), mockSvc))
		rec := doRequest(t, r, http.MethodGet, "/warehouses/"+w.ID.String()+"/slots", nil)

		require.Equal(t, http.StatusOK, rec.Code)

		var resp warehousehandler.SlotListResponse
		decodeBody(t, rec, &resp)
		assert.Empty(t, resp.Slots)
		assert.NotNil(t, resp.Slots)
	})

	t.Run("invalid from — 400", func(t *testing.T) {
		mockSvc := mocks.NewWarehouseService(t)
		r := setupRouter(warehousehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodGet, "/warehouses/"+uuid.NewString()+"/slots?from=25.12.2026", nil)

		requireErrorMessage(t, rec, http.StatusBadRequest, "invalid from, expected RFC3339 date-time")
	})

	t.Run("validation — days above maximum — 422", func(t *testing.T) {
		mockSvc := mocks.NewWarehouseService(t)
		r := setupRouter(warehousehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodGet, "/warehouses/"+uuid.NewString()+"/slots?days=91", nil)

		requireValidationFields(t, rec, map[string]string{"days": "too long or above maximum"})
	})

	t.Run("not found — 404", func(t *testing.T) {
		mockSvc := mocks.NewWarehouseService(t)
		mockSvc.On("ListWarehouseSlots", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
			Return(nil, service.ErrWarehouseNotFound).
			Once()
		r := setupRouter(warehousehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodGet, "/warehouses/"+uuid.NewString()+"/slots", nil)

		requireErrorMessage(t, rec, http.StatusNotFound, "warehouse not found")
	})
}

// --- CreateWarehouse ---

func TestWarehouseHandler_CreateWarehouse(t *testing.T) {
	t.Run("success — 201", func(t *testing.T) {
		w := sampleWarehouse()

		mockSvc := mocks.NewWarehouseService(t)
		mockSvc.On("CreateWarehouse", mock.Anything, mock.MatchedBy(func(in warehouseservice.CreateWarehouseInput) bool {
			return in.Name == "ColdHub Moscow" && in.Address == "Lenina 1" && in.City == "Moscow" &&
				in.Latitude != nil && *in.Latitude == 55.7558 &&
				in.Longitude != nil && *in.Longitude == 37.6173
		})).Return(&w, nil).Once()

		r := setupRouter(warehousehandler.NewHandler(testDiscardLogger(t), mockSvc))
		rec := doRequest(t, r, http.MethodPost, "/admin/warehouses", map[string]any{
			"name":      "ColdHub Moscow",
			"address":   "Lenina 1",
			"city":      "Moscow",
			"latitude":  55.7558,
			"longitude": 37.6173,
		})

		require.Equal(t, http.StatusCreated, rec.Code)

		var resp warehousehandler.WarehouseResponse
		decodeBody(t, rec, &resp)
		assert.Equal(t, w.ID, resp.ID)
		assert.Equal(t, w.CompanyID, resp.CompanyID)
		assert.Equal(t, "Moscow", resp.City)
		assert.Equal(t, "2026-12-20T10:00:00Z", resp.UpdatedAt)
	})

	t.Run("coordinates are optional", func(t *testing.T) {
		w := sampleWarehouse()

		mockSvc := mocks.NewWarehouseService(t)
		mockSvc.On("CreateWarehouse", mock.Anything, mock.MatchedBy(func(in warehouseservice.CreateWarehouseInput) bool {
			return in.Latitude == nil && in.Longitude == nil
		})).Return(&w, nil).Once()

		r := setupRouter(warehousehandler.NewHandler(testDiscardLogger(t), mockSvc))
		rec := doRequest(t, r, http.MethodPost, "/admin/warehouses", map[string]any{
			"name":    "ColdHub Moscow",
			"address": "Lenina 1",
			"city":    "Moscow",
		})

		require.Equal(t, http.StatusCreated, rec.Code)
	})

	t.Run("empty body — 400", func(t *testing.T) {
		mockSvc := mocks.NewWarehouseService(t)
		r := setupRouter(warehousehandler.NewHandler(testDiscardLogger(t), mockSvc))

		req := httptest.NewRequest(http.MethodPost, "/admin/warehouses", nil)
		req.Header.Set("Content-Type", "application/json")

		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		requireErrorMessage(t, rec, http.StatusBadRequest, "request body is empty")
	})

	t.Run("validation — missing name — 422", func(t *testing.T) {
		mockSvc := mocks.NewWarehouseService(t)
		r := setupRouter(warehousehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodPost, "/admin/warehouses", map[string]any{"address": "Lenina 1", "city": "Moscow"})

		requireValidationFields(t, rec, map[string]string{"name": "field is required"})
	})

	t.Run("validation — latitude out of range — 422", func(t *testing.T) {
		mockSvc := mocks.NewWarehouseService(t)
		r := setupRouter(warehousehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodPost, "/admin/warehouses", map[string]any{
			"name":     "ColdHub Moscow",
			"address":  "Lenina 1",
			"city":     "Moscow",
			"latitude": 91,
		})

		requireValidationFields(t, rec, map[string]string{"latitude": "must be less than or equal to 90"})
	})

	t.Run("forbidden — 403", func(t *testing.T) {
		mockSvc := mocks.NewWarehouseService(t)
		mockSvc.On("CreateWarehouse", mock.Anything, mock.Anything).Return(nil, service.ErrForbidden).Once()
		r := setupRouter(warehousehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodPost, "/admin/warehouses", map[string]any{
			"name":    "ColdHub Moscow",
			"address": "Lenina 1",
			"city":    "Moscow",
		})

		requireErrorMessage(t, rec, http.StatusForbidden, "forbidden")
	})

	t.Run("unexpected error — 500", func(t *testing.T) {
		mockSvc := mocks.NewWarehouseService(t)
		mockSvc.On("CreateWarehouse", mock.Anything, mock.Anything).Return(nil, errors.New("db connection lost")).Once()
		r := setupRouter(warehousehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodPost, "/admin/warehouses", map[string]any{
			"name":    "ColdHub Moscow",
			"address": "Lenina 1",
			"city":    "Moscow",
		})

		requireErrorMessage(t, rec, http.StatusInternalServerError, "internal server error")
	})
}

// --- AddZone ---

func TestWarehouseHandler_AddZone(t *testing.T) {
	t.Run("success — 201", func(t *testing.T) {
		w := sampleWarehouse()
		zone := sampleZone(w.ID, zonemodel.TemperatureZoneFrozen, 500, 0)
		zone.TemperatureMin, zone.TemperatureMax, zone.HumidityMin = -25, -18, nil

		mockSvc := mocks.NewWarehouseService(t)
		mockSvc.On("AddZone", mock.Anything, w.ID, mock.MatchedBy(func(in warehouseservice.CreateZoneInput) bool {
			return in.TemperatureZone == zonemodel.TemperatureZoneFrozen &&
				in.TemperatureMin == -25 && in.TemperatureMax == -18 &&
				in.HumidityMin == nil && in.TotalCapacity == 500
		})).Return(&zone, nil).Once()

		r := setupRouter(warehousehandler.NewHandler(testDiscardLogger(t), mockSvc))
		rec := doRequest(t, r, http.MethodPost, "/admin/warehouses/"+w.ID.String()+"/zones", map[string]any{
			"temperature_zone": "frozen",
			"temperature_min":  -25,
			"temperature_max":  -18,
			"total_capacity":   500,
		})

		require.Equal(t, http.StatusCreated, rec.Code)

		var resp warehousehandler.ZoneResponse
		decodeBody(t, rec, &resp)
		assert.Equal(t, zone.ID, resp.ID)
		assert.Equal(t, w.ID, resp.WarehouseID)
		assert.Equal(t, "frozen", resp.TemperatureZone)
		assert.Equal(t, -25.0, resp.TemperatureMin)
		assert.Nil(t, resp.HumidityMin)
		assert.Equal(t, 500.0, resp.TotalCapacity)
		assert.Equal(t, 500.0, resp.FreeCapacity)
	})

	t.Run("zero temperature bounds are not treated as missing", func(t *testing.T) {
		w := sampleWarehouse()
		zone := sampleZone(w.ID, zonemodel.TemperatureZoneAmbient, 300, 0)

		mockSvc := mocks.NewWarehouseService(t)
		mockSvc.On("AddZone", mock.Anything, w.ID, mock.MatchedBy(func(in warehouseservice.CreateZoneInput) bool {
			return in.TemperatureMin == 0 && in.TemperatureMax == 0
		})).Return(&zone, nil).Once()

		r := setupRouter(warehousehandler.NewHandler(testDiscardLogger(t), mockSvc))
		rec := doRequest(t, r, http.MethodPost, "/admin/warehouses/"+w.ID.String()+"/zones", map[string]any{
			"temperature_zone": "ambient",
			"temperature_min":  0,
			"temperature_max":  0,
			"total_capacity":   300,
		})

		require.Equal(t, http.StatusCreated, rec.Code)
	})

	t.Run("invalid warehouse id — 400", func(t *testing.T) {
		mockSvc := mocks.NewWarehouseService(t)
		r := setupRouter(warehousehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodPost, "/admin/warehouses/not-a-uuid/zones", map[string]any{
			"temperature_zone": "frozen",
			"temperature_min":  -25,
			"temperature_max":  -18,
			"total_capacity":   500,
		})

		requireErrorMessage(t, rec, http.StatusBadRequest, "invalid warehouse id")
	})

	t.Run("validation — unknown temperature zone — 422", func(t *testing.T) {
		mockSvc := mocks.NewWarehouseService(t)
		r := setupRouter(warehousehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodPost, "/admin/warehouses/"+uuid.NewString()+"/zones", map[string]any{
			"temperature_zone": "freezing",
			"temperature_min":  -25,
			"temperature_max":  -18,
			"total_capacity":   500,
		})

		requireValidationFields(t, rec, map[string]string{"temperature_zone": "invalid value"})
	})

	t.Run("validation — missing temperature_min — 422", func(t *testing.T) {
		mockSvc := mocks.NewWarehouseService(t)
		r := setupRouter(warehousehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodPost, "/admin/warehouses/"+uuid.NewString()+"/zones", map[string]any{
			"temperature_zone": "frozen",
			"temperature_max":  -18,
			"total_capacity":   500,
		})

		requireValidationFields(t, rec, map[string]string{"temperature_min": "field is required"})
	})

	t.Run("warehouse not found — 404", func(t *testing.T) {
		mockSvc := mocks.NewWarehouseService(t)
		mockSvc.On("AddZone", mock.Anything, mock.Anything, mock.Anything).Return(nil, service.ErrWarehouseNotFound).Once()
		r := setupRouter(warehousehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodPost, "/admin/warehouses/"+uuid.NewString()+"/zones", map[string]any{
			"temperature_zone": "frozen",
			"temperature_min":  -25,
			"temperature_max":  -18,
			"total_capacity":   500,
		})

		requireErrorMessage(t, rec, http.StatusNotFound, "warehouse not found")
	})

	t.Run("zone already exists — 409", func(t *testing.T) {
		mockSvc := mocks.NewWarehouseService(t)
		mockSvc.On("AddZone", mock.Anything, mock.Anything, mock.Anything).Return(nil, service.ErrZoneAlreadyExists).Once()
		r := setupRouter(warehousehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodPost, "/admin/warehouses/"+uuid.NewString()+"/zones", map[string]any{
			"temperature_zone": "frozen",
			"temperature_min":  -25,
			"temperature_max":  -18,
			"total_capacity":   500,
		})

		requireErrorMessage(t, rec, http.StatusConflict, "zone already exists")
	})
}

// --- AddCategoryAcceptance ---

func TestWarehouseHandler_AddCategoryAcceptance(t *testing.T) {
	validBody := func(zoneID string) map[string]any {
		return map[string]any{
			"zone_id":          zoneID,
			"category_id":      uuid.NewString(),
			"temperature_zone": "chilled",
		}
	}

	t.Run("success — 201", func(t *testing.T) {
		w := sampleWarehouse()
		zone := sampleZone(w.ID, zonemodel.TemperatureZoneChilled, 1000, 250)
		categoryID := uuid.New()
		acceptance := warehouseservice.AcceptanceOutput{
			ID:              uuid.New(),
			WarehouseID:     w.ID,
			ZoneID:          zone.ID,
			CategoryID:      categoryID,
			TemperatureZone: zonemodel.TemperatureZoneChilled,
			CreatedAt:       time.Date(2026, 12, 20, 11, 0, 0, 0, time.UTC),
		}

		mockSvc := mocks.NewWarehouseService(t)
		mockSvc.On("AddCategoryAcceptance", mock.Anything, w.ID, warehouseservice.CreateAcceptanceInput{
			ZoneID:          zone.ID,
			CategoryID:      categoryID,
			TemperatureZone: zonemodel.TemperatureZoneChilled,
		}).Return(&acceptance, nil).Once()

		r := setupRouter(warehousehandler.NewHandler(testDiscardLogger(t), mockSvc))
		body := validBody(zone.ID.String())
		body["category_id"] = categoryID.String()
		rec := doRequest(t, r, http.MethodPost, "/admin/warehouses/"+w.ID.String()+"/acceptance", body)

		require.Equal(t, http.StatusCreated, rec.Code)

		var resp warehousehandler.AcceptanceResponse
		decodeBody(t, rec, &resp)
		assert.Equal(t, acceptance.ID, resp.ID)
		assert.Equal(t, zone.ID, resp.ZoneID)
		assert.Equal(t, categoryID, resp.CategoryID)
		assert.Equal(t, "chilled", resp.TemperatureZone)
		assert.Equal(t, "2026-12-20T11:00:00Z", resp.CreatedAt)
	})

	t.Run("invalid warehouse id — 400", func(t *testing.T) {
		mockSvc := mocks.NewWarehouseService(t)
		r := setupRouter(warehousehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodPost, "/admin/warehouses/not-a-uuid/acceptance", validBody(uuid.NewString()))

		requireErrorMessage(t, rec, http.StatusBadRequest, "invalid warehouse id")
	})

	t.Run("validation — invalid category_id — 422", func(t *testing.T) {
		mockSvc := mocks.NewWarehouseService(t)
		r := setupRouter(warehousehandler.NewHandler(testDiscardLogger(t), mockSvc))

		body := validBody(uuid.NewString())
		body["category_id"] = "not-a-uuid"
		rec := doRequest(t, r, http.MethodPost, "/admin/warehouses/"+uuid.NewString()+"/acceptance", body)

		requireValidationFields(t, rec, map[string]string{"category_id": "invalid uuid"})
	})

	t.Run("zone not found — 404", func(t *testing.T) {
		mockSvc := mocks.NewWarehouseService(t)
		mockSvc.On("AddCategoryAcceptance", mock.Anything, mock.Anything, mock.Anything).Return(nil, service.ErrZoneNotFound).Once()
		r := setupRouter(warehousehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodPost, "/admin/warehouses/"+uuid.NewString()+"/acceptance", validBody(uuid.NewString()))

		requireErrorMessage(t, rec, http.StatusNotFound, "zone not found")
	})

	t.Run("acceptance already exists — 409", func(t *testing.T) {
		mockSvc := mocks.NewWarehouseService(t)
		mockSvc.On("AddCategoryAcceptance", mock.Anything, mock.Anything, mock.Anything).Return(nil, service.ErrAcceptanceAlreadyExists).Once()
		r := setupRouter(warehousehandler.NewHandler(testDiscardLogger(t), mockSvc))

		rec := doRequest(t, r, http.MethodPost, "/admin/warehouses/"+uuid.NewString()+"/acceptance", validBody(uuid.NewString()))

		requireErrorMessage(t, rec, http.StatusConflict, "acceptance already exists")
	})
}
