package router_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	fulfillmentservice "github.com/leyl1ne/WarehouseService/internal/service/fulfillment"
	intakeservice "github.com/leyl1ne/WarehouseService/internal/service/intake"
	warehouseservice "github.com/leyl1ne/WarehouseService/internal/service/warehouse"
	docshandler "github.com/leyl1ne/WarehouseService/internal/transport/http/handler/docs"
	healthhandler "github.com/leyl1ne/WarehouseService/internal/transport/http/handler/health"
	intakehandler "github.com/leyl1ne/WarehouseService/internal/transport/http/handler/intake"
	intakemocks "github.com/leyl1ne/WarehouseService/internal/transport/http/handler/intake/mocks"
	warehousehandler "github.com/leyl1ne/WarehouseService/internal/transport/http/handler/warehouse"
	warehousemocks "github.com/leyl1ne/WarehouseService/internal/transport/http/handler/warehouse/mocks"
	"github.com/leyl1ne/WarehouseService/internal/transport/http/router"
	"github.com/leyl1ne/WarehouseService/pkg/httpserver"
	"github.com/leyl1ne/WarehouseService/pkg/logger"
	"github.com/leyl1ne/WarehouseService/pkg/logger/zl"
)

func testDiscardLogger(t *testing.T) logger.Logger {
	t.Helper()

	l, err := zl.NewZerologLogger(logger.Config{Level: "debug", Format: "", Output: "discard"})
	require.NoError(t, err)
	return l
}

func setupTestRouter(
	t *testing.T,
	cfg httpserver.Config,
	warehouseSvc *warehousemocks.WarehouseService,
	intakeSvc *intakemocks.IntakeService,
) *gin.Engine {
	t.Helper()

	docsH, err := docshandler.NewDocsHandler()
	require.NoError(t, err)

	log := testDiscardLogger(t)

	return router.SetupRouter(log, router.Handlers{
		WarehouseHandler: warehousehandler.NewHandler(log, warehouseSvc),
		IntakeHandler:    intakehandler.NewHandler(log, intakeSvc),
		DocsHandler:      docsH,
		HealthHandler:    healthhandler.NewHealthHandler("Warehouse Service", "1.0.0", "test"),
	}, cfg)
}

// gatewayRequest имитирует запрос, прошедший через API-gateway: заголовки пользователя уже проставлены.
func gatewayRequest(method, target string, body []byte) *http.Request {
	req := httptest.NewRequest(method, target, bytes.NewReader(body))
	req.Header.Set("X-User-ID", uuid.NewString())
	req.Header.Set("X-User-Role", "SELLER")
	req.Header.Set("X-Company-ID", uuid.NewString())

	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	return req
}

func TestRouter_Routing(t *testing.T) {
	gin.SetMode(gin.TestMode)

	for _, tc := range []struct {
		name     string
		method   string
		path     string
		body     map[string]any
		status   int
		register func(mw *warehousemocks.WarehouseService, mi *intakemocks.IntakeService, id uuid.UUID)
	}{
		{
			name:   "GET /warehouses",
			method: http.MethodGet,
			path:   "/warehouses",
			status: http.StatusOK,
			register: func(mw *warehousemocks.WarehouseService, _ *intakemocks.IntakeService, _ uuid.UUID) {
				mw.On("ListWarehouses", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
					Return(&warehouseservice.WarehouseListOutput{}, nil).Once()
			},
		},
		{
			name:   "GET /warehouses/{id}",
			method: http.MethodGet,
			path:   "/warehouses/%s",
			status: http.StatusOK,
			register: func(mw *warehousemocks.WarehouseService, _ *intakemocks.IntakeService, id uuid.UUID) {
				mw.On("GetWarehouseDetail", mock.Anything, id).Return(&warehouseservice.WarehouseDetailOutput{}, nil).Once()
			},
		},
		{
			name:   "GET /warehouses/{id}/capacity",
			method: http.MethodGet,
			path:   "/warehouses/%s/capacity",
			status: http.StatusOK,
			register: func(mw *warehousemocks.WarehouseService, _ *intakemocks.IntakeService, id uuid.UUID) {
				mw.On("GetWarehouseCapacity", mock.Anything, id).Return(&warehouseservice.WarehouseCapacityOutput{}, nil).Once()
			},
		},
		{
			name:   "GET /warehouses/{id}/slots",
			method: http.MethodGet,
			path:   "/warehouses/%s/slots",
			status: http.StatusOK,
			register: func(mw *warehousemocks.WarehouseService, _ *intakemocks.IntakeService, id uuid.UUID) {
				mw.On("ListWarehouseSlots", mock.Anything, id, mock.Anything, mock.Anything).
					Return(&warehouseservice.SlotListOutput{}, nil).Once()
			},
		},
		{
			name:   "POST /admin/warehouses",
			method: http.MethodPost,
			path:   "/admin/warehouses",
			status: http.StatusCreated,
			body:   map[string]any{"name": "ColdHub", "address": "Lenina 1", "city": "Moscow"},
			register: func(mw *warehousemocks.WarehouseService, _ *intakemocks.IntakeService, _ uuid.UUID) {
				mw.On("CreateWarehouse", mock.Anything, mock.Anything).Return(&warehouseservice.WarehouseOutput{}, nil).Once()
			},
		},
		{
			name:   "POST /admin/warehouses/{id}/zones",
			method: http.MethodPost,
			path:   "/admin/warehouses/%s/zones",
			status: http.StatusCreated,
			body:   map[string]any{"temperature_zone": "frozen", "temperature_min": -25, "temperature_max": -18, "total_capacity": 500},
			register: func(mw *warehousemocks.WarehouseService, _ *intakemocks.IntakeService, id uuid.UUID) {
				mw.On("AddZone", mock.Anything, id, mock.Anything).Return(&warehouseservice.ZoneOutput{}, nil).Once()
			},
		},
		{
			name:   "POST /admin/warehouses/{id}/acceptance",
			method: http.MethodPost,
			path:   "/admin/warehouses/%s/acceptance",
			status: http.StatusCreated,
			body:   map[string]any{"zone_id": uuid.NewString(), "category_id": uuid.NewString(), "temperature_zone": "frozen"},
			register: func(mw *warehousemocks.WarehouseService, _ *intakemocks.IntakeService, id uuid.UUID) {
				mw.On("AddCategoryAcceptance", mock.Anything, id, mock.Anything).Return(&warehouseservice.AcceptanceOutput{}, nil).Once()
			},
		},
		{
			name:   "POST /intake-requests",
			method: http.MethodPost,
			path:   "/intake-requests",
			status: http.StatusCreated,
			body: map[string]any{"items": []map[string]any{{
				"product_id": uuid.NewString(), "expected_quantity": 10, "temperature_zone": "ambient",
			}}},
			register: func(_ *warehousemocks.WarehouseService, mi *intakemocks.IntakeService, _ uuid.UUID) {
				mi.On("CreateIntakeRequest", mock.Anything, mock.Anything).Return(&intakeservice.IntakeRequestDetailOutput{}, nil).Once()
			},
		},
		{
			name:   "GET /intake-requests",
			method: http.MethodGet,
			path:   "/intake-requests",
			status: http.StatusOK,
			register: func(_ *warehousemocks.WarehouseService, mi *intakemocks.IntakeService, _ uuid.UUID) {
				mi.On("ListIntakeRequests", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
					Return(&intakeservice.IntakeRequestListOutput{}, nil).Once()
			},
		},
		{
			name:   "GET /intake-requests/{id}",
			method: http.MethodGet,
			path:   "/intake-requests/%s",
			status: http.StatusOK,
			register: func(_ *warehousemocks.WarehouseService, mi *intakemocks.IntakeService, id uuid.UUID) {
				mi.On("GetIntakeRequestByID", mock.Anything, id).Return(&intakeservice.IntakeRequestDetailOutput{}, nil).Once()
			},
		},
		{
			name:   "GET /intake-requests/{id}/find-warehouses",
			method: http.MethodGet,
			path:   "/intake-requests/%s/find-warehouses",
			status: http.StatusOK,
			register: func(_ *warehousemocks.WarehouseService, mi *intakemocks.IntakeService, id uuid.UUID) {
				mi.On("FindWarehouses", mock.Anything, id, intakeservice.FindWarehousesInput{}).
					Return([]fulfillmentservice.Suggestion{}, nil).Once()
			},
		},
		{
			name:   "POST /intake-requests/{id}/schedule",
			method: http.MethodPost,
			path:   "/intake-requests/%s/schedule",
			status: http.StatusOK,
			body:   map[string]any{"warehouse_id": uuid.NewString(), "slot_id": uuid.NewString()},
			register: func(_ *warehousemocks.WarehouseService, mi *intakemocks.IntakeService, id uuid.UUID) {
				mi.On("ScheduleIntake", mock.Anything, id, mock.Anything).Return(&intakeservice.IntakeRequestOutput{}, nil).Once()
			},
		},
		{
			name:   "POST /intake-requests/{id}/confirm",
			method: http.MethodPost,
			path:   "/intake-requests/%s/confirm",
			status: http.StatusOK,
			body:   map[string]any{"items": []map[string]any{{"item_id": uuid.NewString(), "received_quantity": 5}}},
			register: func(_ *warehousemocks.WarehouseService, mi *intakemocks.IntakeService, id uuid.UUID) {
				mi.On("ConfirmIntake", mock.Anything, id, mock.Anything).Return(&intakeservice.IntakeRequestDetailOutput{}, nil).Once()
			},
		},
		{
			name:   "POST /intake-requests/{id}/reject",
			method: http.MethodPost,
			path:   "/intake-requests/%s/reject",
			status: http.StatusOK,
			body:   map[string]any{"reason": "slot_missed"},
			register: func(_ *warehousemocks.WarehouseService, mi *intakemocks.IntakeService, id uuid.UUID) {
				mi.On("RejectIntake", mock.Anything, id, mock.Anything).Return(&intakeservice.IntakeRequestOutput{}, nil).Once()
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			warehouseSvc := warehousemocks.NewWarehouseService(t)
			intakeSvc := intakemocks.NewIntakeService(t)
			id := uuid.New()

			tc.register(warehouseSvc, intakeSvc, id)

			r := setupTestRouter(t, httpserver.Config{}, warehouseSvc, intakeSvc)

			var payload []byte
			if tc.body != nil {
				var err error

				payload, err = json.Marshal(tc.body)
				require.NoError(t, err)
			}

			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, gatewayRequest(tc.method, sprintfPath(tc.path, id), payload))

			assert.Equal(t, tc.status, rec.Code, rec.Body.String())
		})
	}
}

func sprintfPath(path string, id uuid.UUID) string {
	return strings.ReplaceAll(path, "%s", id.String())
}

func TestRouter_Middleware(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("missing X-User-ID — 400, service is not called", func(t *testing.T) {
		warehouseSvc := warehousemocks.NewWarehouseService(t)
		intakeSvc := intakemocks.NewIntakeService(t)
		r := setupTestRouter(t, httpserver.Config{}, warehouseSvc, intakeSvc)

		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/warehouses", nil))

		require.Equal(t, http.StatusBadRequest, rec.Code)
		assert.JSONEq(t, `{"error":{"message":"invalid user id"}}`, rec.Body.String())
	})

	t.Run("health is available without user headers", func(t *testing.T) {
		warehouseSvc := warehousemocks.NewWarehouseService(t)
		intakeSvc := intakemocks.NewIntakeService(t)
		r := setupTestRouter(t, httpserver.Config{}, warehouseSvc, intakeSvc)

		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))

		require.Equal(t, http.StatusOK, rec.Code)

		var resp map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		assert.Equal(t, "ok", resp["status"])
		assert.Equal(t, "Warehouse Service", resp["service"])
	})

	t.Run("OpenAPI spec is served", func(t *testing.T) {
		warehouseSvc := warehousemocks.NewWarehouseService(t)
		intakeSvc := intakemocks.NewIntakeService(t)
		r := setupTestRouter(t, httpserver.Config{}, warehouseSvc, intakeSvc)

		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/swagger/api.yaml", nil))

		require.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, "application/yaml", rec.Header().Get("Content-Type"))
		assert.Contains(t, rec.Body.String(), "/intake-requests/{id}/confirm")
	})

	t.Run("unknown route — 404", func(t *testing.T) {
		warehouseSvc := warehousemocks.NewWarehouseService(t)
		intakeSvc := intakemocks.NewIntakeService(t)
		r := setupTestRouter(t, httpserver.Config{}, warehouseSvc, intakeSvc)

		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, gatewayRequest(http.MethodGet, "/unknown", nil))

		assert.Equal(t, http.StatusNotFound, rec.Code)
	})
}

func TestRouter_BasicAuth(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cfg := httpserver.Config{}
	cfg.HTTP.BasicAuth = httpserver.BasicAuth{Enabled: true, Username: "svc-warehouse", Password: "secret"}

	for _, tc := range []struct {
		name     string
		user     string
		password string
		status   int
	}{
		{name: "without credentials — 403", status: http.StatusForbidden},
		{name: "wrong password — 403", user: "svc-warehouse", password: "guess", status: http.StatusForbidden},
		{name: "correct credentials — 200", user: "svc-warehouse", password: "secret", status: http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			warehouseSvc := warehousemocks.NewWarehouseService(t)
			intakeSvc := intakemocks.NewIntakeService(t)
			r := setupTestRouter(t, cfg, warehouseSvc, intakeSvc)

			req := httptest.NewRequest(http.MethodGet, "/health", nil)
			if tc.user != "" {
				req.SetBasicAuth(tc.user, tc.password)
			}

			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			assert.Equal(t, tc.status, rec.Code)
		})
	}
}
