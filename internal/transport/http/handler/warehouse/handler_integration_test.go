package warehouse_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	acceptancemodel "github.com/leyl1ne/WarehouseService/internal/model/acceptance"
	"github.com/leyl1ne/WarehouseService/internal/model/auth"
	slotmodel "github.com/leyl1ne/WarehouseService/internal/model/slot"
	warehousemodel "github.com/leyl1ne/WarehouseService/internal/model/warehouse"
	zonemodel "github.com/leyl1ne/WarehouseService/internal/model/zone"
	postgresrepo "github.com/leyl1ne/WarehouseService/internal/repository/postgres"
	warehouseservice "github.com/leyl1ne/WarehouseService/internal/service/warehouse"
	"github.com/leyl1ne/WarehouseService/internal/testutils"
	warehousehandler "github.com/leyl1ne/WarehouseService/internal/transport/http/handler/warehouse"
)

// setupWarehouseHandler поднимает PostgreSQL в контейнере, накатывает миграции и собирает
// хендлер поверх настоящего репозитория и сервиса.
func setupWarehouseHandler(t *testing.T) (*warehousehandler.Handler, *postgresrepo.Repository) {
	t.Helper()

	db := testutils.SetupPostgres(t)
	repo := postgresrepo.NewPostgresRepository(db.Pool())
	log := testutils.NewDiscardLogger(t)

	return warehousehandler.NewHandler(log, warehouseservice.NewService(repo)), repo
}

func setupIntegrationRouter(h *warehousehandler.Handler) *gin.Engine {
	r := testutils.SetupGin()
	r.Use(testutils.AuthMiddleware())

	r.GET("/warehouses", h.ListWarehouses())
	r.GET("/warehouses/:id", h.GetWarehouse())
	r.GET("/warehouses/:id/capacity", h.GetWarehouseCapacity())
	r.GET("/warehouses/:id/slots", h.ListWarehouseSlots())
	r.POST("/admin/warehouses", h.CreateWarehouse())
	r.POST("/admin/warehouses/:id/zones", h.AddZone())
	r.POST("/admin/warehouses/:id/acceptance", h.AddCategoryAcceptance())
	return r
}

// requestAs отправляет запрос от имени пользователя (заголовки шлюза X-User-*; user == nil — без них).
func requestAs(t *testing.T, r *gin.Engine, user *auth.User, method, target string, body any) *httptest.ResponseRecorder {
	t.Helper()

	var payload []byte
	if body != nil {
		var err error

		payload, err = json.Marshal(body)
		require.NoError(t, err)
	}

	req := httptest.NewRequest(method, target, bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	if user != nil {
		testutils.ApplyUserHeaders(req.Header, *user)
	}

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	return rec
}

func seedWarehouse(
	t *testing.T,
	repo *postgresrepo.Repository,
	companyID uuid.UUID,
	name, city string,
	isActive bool,
) *warehousemodel.Warehouse {
	t.Helper()

	now := time.Now()
	created, err := repo.CreateWarehouse(context.Background(), warehousemodel.Warehouse{
		ID:        uuid.New(),
		CompanyID: companyID,
		Name:      name,
		Address:   "Lenina 1",
		City:      city,
		IsActive:  isActive,
		CreatedAt: now,
		UpdatedAt: now,
	})
	require.NoError(t, err)

	return created
}

func seedZone(t *testing.T, repo *postgresrepo.Repository, warehouseID uuid.UUID, zone zonemodel.TemperatureZone, total float64) *zonemodel.Zone {
	t.Helper()

	model, err := zonemodel.NewZone(warehouseID, zone, 0, 7, nil, nil, total)
	require.NoError(t, err)

	created, err := repo.CreateZone(context.Background(), *model)
	require.NoError(t, err)

	return created
}

func seedAcceptance(t *testing.T, repo *postgresrepo.Repository, zone *zonemodel.Zone, categoryID uuid.UUID) *acceptancemodel.Acceptance {
	t.Helper()

	model, err := acceptancemodel.NewAcceptance(zone.WarehouseID, zone.ID, categoryID, zone.TemperatureZone)
	require.NoError(t, err)

	created, err := repo.CreateAcceptance(context.Background(), *model)
	require.NoError(t, err)

	return created
}

func seedSlot(
	t *testing.T,
	repo *postgresrepo.Repository,
	warehouseID uuid.UUID,
	zoneID *uuid.UUID,
	start time.Time,
	maxCapacity float64,
	isActive bool,
) *slotmodel.Slot {
	t.Helper()

	model, err := slotmodel.NewSlot(warehouseID, zoneID, start, start.Add(time.Hour), maxCapacity)
	require.NoError(t, err)
	model.IsActive = isActive

	created, err := repo.CreateSlot(context.Background(), *model)
	require.NoError(t, err)

	return created
}

// ============================================
// LIST WAREHOUSES
// ============================================

func TestWarehouseHandler_ListWarehouses_Integration(t *testing.T) {
	handler, repo := setupWarehouseHandler(t)
	r := setupIntegrationRouter(handler)

	companyA, companyB := uuid.New(), uuid.New()
	seedWarehouse(t, repo, companyA, "ColdHub", "Moscow", true)
	seedWarehouse(t, repo, companyB, "Frozen Point", "Moscow", true)
	kazan := seedWarehouse(t, repo, companyB, "Kazan Hub", "Kazan", false)

	list := func(t *testing.T, query string) warehousehandler.WarehouseListResponse {
		t.Helper()

		rec := doRequest(t, r, http.MethodGet, "/warehouses"+query, nil)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

		var resp warehousehandler.WarehouseListResponse
		decodeBody(t, rec, &resp)

		return resp
	}

	t.Run("default — only active warehouses", func(t *testing.T) {
		resp := list(t, "")

		assert.Equal(t, 2, resp.Total)
		require.Len(t, resp.Warehouses, 2)
		assert.Equal(t, 1, resp.Page)
		assert.Equal(t, 20, resp.Limit)
		for _, w := range resp.Warehouses {
			assert.True(t, w.IsActive)
		}
	})

	t.Run("city filter", func(t *testing.T) {
		resp := list(t, "?city=Moscow")

		assert.Equal(t, 2, resp.Total)
		assert.Len(t, resp.Warehouses, 2)
	})

	t.Run("inactive warehouses are listed only on request", func(t *testing.T) {
		resp := list(t, "?is_active=false")

		require.Len(t, resp.Warehouses, 1)
		assert.Equal(t, kazan.ID, resp.Warehouses[0].ID)
		assert.False(t, resp.Warehouses[0].IsActive)
	})

	t.Run("pagination", func(t *testing.T) {
		resp := list(t, "?limit=1&page=2")

		assert.Equal(t, 2, resp.Total)
		require.Len(t, resp.Warehouses, 1)
		assert.Equal(t, 2, resp.Page)
		assert.Equal(t, 1, resp.Limit)
	})

	t.Run("empty result is rendered as an array", func(t *testing.T) {
		resp := list(t, "?city=Nowhere")

		assert.Equal(t, 0, resp.Total)
		assert.NotNil(t, resp.Warehouses)
		assert.Empty(t, resp.Warehouses)
	})
}

// ============================================
// CREATE WAREHOUSE
// ============================================

func TestWarehouseHandler_CreateWarehouse_Integration(t *testing.T) {
	handler, repo := setupWarehouseHandler(t)
	r := setupIntegrationRouter(handler)

	companyID := uuid.New()
	warehouseUser := auth.User{ID: uuid.New(), CompanyID: companyID, Role: auth.RoleWarehouse}
	validBody := func() map[string]any {
		return map[string]any{"name": "ColdHub", "address": "Lenina 1", "city": "Moscow"}
	}

	for _, tc := range []struct {
		name           string
		user           *auth.User
		body           map[string]any
		expectedStatus int
		message        string
		checkFields    map[string]string
	}{
		{
			name:           "WAREHOUSE company creates its warehouse",
			user:           &warehouseUser,
			body:           validBody(),
			expectedStatus: http.StatusCreated,
		},
		{
			name:           "admin creates a warehouse",
			user:           &auth.User{ID: uuid.New(), CompanyID: companyID, Role: auth.RoleAdmin},
			body:           validBody(),
			expectedStatus: http.StatusCreated,
		},
		{
			name:           "admin without company - 422",
			user:           &auth.User{ID: uuid.New(), Role: auth.RoleAdmin},
			body:           validBody(),
			expectedStatus: http.StatusUnprocessableEntity,
			checkFields:    map[string]string{"company_id": "field is required"},
		},
		{
			name:           "seller - 403",
			user:           &auth.User{ID: uuid.New(), CompanyID: uuid.New(), Role: auth.RoleSeller},
			body:           validBody(),
			expectedStatus: http.StatusForbidden,
			message:        "forbidden",
		},
		{
			name:           "buyer - 403",
			user:           &auth.User{ID: uuid.New(), CompanyID: uuid.New(), Role: auth.RoleBuyer},
			body:           validBody(),
			expectedStatus: http.StatusForbidden,
			message:        "forbidden",
		},
		{
			name:           "no user - 403",
			user:           nil,
			body:           validBody(),
			expectedStatus: http.StatusForbidden,
			message:        "forbidden",
		},
		{
			name:           "missing name - 422",
			user:           &warehouseUser,
			body:           map[string]any{"address": "Lenina 1", "city": "Moscow"},
			expectedStatus: http.StatusUnprocessableEntity,
			checkFields:    map[string]string{"name": "field is required"},
		},
		{
			name: "latitude out of range - 422",
			user: &warehouseUser,
			body: map[string]any{
				"name":     "ColdHub",
				"address":  "Lenina 1",
				"city":     "Moscow",
				"latitude": 91.0,
			},
			expectedStatus: http.StatusUnprocessableEntity,
			checkFields:    map[string]string{"latitude": "must be less than or equal to 90"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := requestAs(t, r, tc.user, http.MethodPost, "/admin/warehouses", tc.body)

			require.Equal(t, tc.expectedStatus, rec.Code, rec.Body.String())

			switch {
			case tc.checkFields != nil:
				requireValidationFields(t, rec, tc.checkFields)
			case tc.message != "":
				requireErrorMessage(t, rec, tc.expectedStatus, tc.message)
			default:
				var resp warehousehandler.WarehouseResponse
				decodeBody(t, rec, &resp)

				assert.Equal(t, companyID, resp.CompanyID)
				assert.True(t, resp.IsActive)

				stored, err := repo.GetWarehouseByID(context.Background(), resp.ID)
				require.NoError(t, err)
				assert.Equal(t, "ColdHub", stored.Name)
				assert.Equal(t, "Moscow", stored.City)
			}
		})
	}
}

// ============================================
// GET WAREHOUSE
// ============================================

func TestWarehouseHandler_GetWarehouse_Integration(t *testing.T) {
	handler, repo := setupWarehouseHandler(t)
	r := setupIntegrationRouter(handler)

	companyID := uuid.New()
	w := seedWarehouse(t, repo, companyID, "ColdHub", "Moscow", true)
	frozen := seedZone(t, repo, w.ID, zonemodel.TemperatureZoneFrozen, 500)
	chilled := seedZone(t, repo, w.ID, zonemodel.TemperatureZoneChilled, 1000)
	categoryID := uuid.New()
	seedAcceptance(t, repo, chilled, categoryID)
	empty := seedWarehouse(t, repo, companyID, "Empty", "Tula", true)

	t.Run("success — zones are sorted by temperature zone, acceptances attached", func(t *testing.T) {
		rec := doRequest(t, r, http.MethodGet, "/warehouses/"+w.ID.String(), nil)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

		var resp warehousehandler.WarehouseDetailResponse
		decodeBody(t, rec, &resp)
		assert.Equal(t, w.ID, resp.Warehouse.ID)
		assert.Equal(t, companyID, resp.Warehouse.CompanyID)
		assert.Equal(t, "ColdHub", resp.Warehouse.Name)

		require.Len(t, resp.Zones, 2)
		assert.Equal(t, chilled.ID, resp.Zones[0].ID)
		assert.Equal(t, "chilled", resp.Zones[0].TemperatureZone)
		assert.Equal(t, 1000.0, resp.Zones[0].TotalCapacity)
		assert.Equal(t, 0.0, resp.Zones[0].UsedCapacity)
		assert.Equal(t, 1000.0, resp.Zones[0].FreeCapacity)
		assert.Equal(t, frozen.ID, resp.Zones[1].ID)
		assert.Equal(t, "frozen", resp.Zones[1].TemperatureZone)

		require.Len(t, resp.Acceptances, 1)
		assert.Equal(t, chilled.ID, resp.Acceptances[0].ZoneID)
		assert.Equal(t, categoryID, resp.Acceptances[0].CategoryID)
	})

	t.Run("warehouse without zones renders empty arrays", func(t *testing.T) {
		rec := doRequest(t, r, http.MethodGet, "/warehouses/"+empty.ID.String(), nil)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

		var resp map[string]json.RawMessage
		decodeBody(t, rec, &resp)
		assert.JSONEq(t, "[]", string(resp["zones"]))
		assert.JSONEq(t, "[]", string(resp["acceptance"]))
	})

	t.Run("unknown id - 404", func(t *testing.T) {
		rec := doRequest(t, r, http.MethodGet, "/warehouses/"+uuid.NewString(), nil)

		requireErrorMessage(t, rec, http.StatusNotFound, "warehouse not found")
	})

	t.Run("invalid id - 400", func(t *testing.T) {
		rec := doRequest(t, r, http.MethodGet, "/warehouses/not-a-uuid", nil)

		requireErrorMessage(t, rec, http.StatusBadRequest, "invalid warehouse id")
	})
}

// ============================================
// WAREHOUSE CAPACITY
// ============================================

func TestWarehouseHandler_GetWarehouseCapacity_Integration(t *testing.T) {
	handler, repo := setupWarehouseHandler(t)
	r := setupIntegrationRouter(handler)

	w := seedWarehouse(t, repo, uuid.New(), "ColdHub", "Moscow", true)
	chilled := seedZone(t, repo, w.ID, zonemodel.TemperatureZoneChilled, 1000)
	seedZone(t, repo, w.ID, zonemodel.TemperatureZoneAmbient, 500)

	// Часть охлаждённой зоны уже занята.
	require.NoError(t, repo.IncreaseZoneUsedCapacity(context.Background(), chilled.ID, 250))

	rec := doRequest(t, r, http.MethodGet, "/warehouses/"+w.ID.String()+"/capacity", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var resp warehousehandler.WarehouseCapacityResponse
	decodeBody(t, rec, &resp)
	assert.Equal(t, w.ID, resp.WarehouseID)
	assert.Equal(t, 1500.0, resp.TotalCapacity)
	assert.Equal(t, 250.0, resp.UsedCapacity)
	assert.Equal(t, 1250.0, resp.FreeCapacity)

	require.Len(t, resp.Zones, 2)
	assert.Equal(t, "ambient", resp.Zones[0].TemperatureZone)
	assert.Equal(t, 500.0, resp.Zones[0].Free)
	assert.Equal(t, "chilled", resp.Zones[1].TemperatureZone)
	assert.Equal(t, 250.0, resp.Zones[1].Used)
	assert.Equal(t, 750.0, resp.Zones[1].Free)

	t.Run("unknown warehouse - 404", func(t *testing.T) {
		rec := doRequest(t, r, http.MethodGet, "/warehouses/"+uuid.NewString()+"/capacity", nil)

		requireErrorMessage(t, rec, http.StatusNotFound, "warehouse not found")
	})
}

// ============================================
// WAREHOUSE SLOTS
// ============================================

func TestWarehouseHandler_ListWarehouseSlots_Integration(t *testing.T) {
	handler, repo := setupWarehouseHandler(t)
	r := setupIntegrationRouter(handler)

	w := seedWarehouse(t, repo, uuid.New(), "ColdHub", "Moscow", true)
	other := seedWarehouse(t, repo, uuid.New(), "Other", "Moscow", true)

	now := time.Now().UTC()
	// day возвращает 10:00 UTC заданного дня относительно сегодняшнего.
	day := func(offset int) time.Time {
		return time.Date(now.Year(), now.Month(), now.Day(), 10, 0, 0, 0, time.UTC).AddDate(0, 0, offset)
	}

	tomorrow := seedSlot(t, repo, w.ID, nil, day(1), 500, true)
	// Неактивный слот в окно не попадает.
	seedSlot(t, repo, w.ID, nil, day(3), 300, false)
	// Дальше 14 дней — за пределами окна по умолчанию.
	later := seedSlot(t, repo, w.ID, nil, day(40), 800, true)
	// Вчерашний слот — вне окна «с сегодняшнего дня».
	past := seedSlot(t, repo, w.ID, nil, day(-1), 200, true)

	slots := func(t *testing.T, warehouseID uuid.UUID, query string) warehousehandler.SlotListResponse {
		t.Helper()

		rec := doRequest(t, r, http.MethodGet, "/warehouses/"+warehouseID.String()+"/slots"+query, nil)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

		var resp warehousehandler.SlotListResponse
		decodeBody(t, rec, &resp)

		return resp
	}

	t.Run("default window — 14 days from now, active only", func(t *testing.T) {
		resp := slots(t, w.ID, "")

		require.Len(t, resp.Slots, 1)
		assert.Equal(t, tomorrow.ID, resp.Slots[0].ID)
		assert.Equal(t, 500.0, resp.Slots[0].MaxCapacity)
		assert.Equal(t, 0.0, resp.Slots[0].BookedCapacity)
		assert.Nil(t, resp.Slots[0].ZoneID)
	})

	t.Run("explicit from and days widen the window", func(t *testing.T) {
		resp := slots(t, w.ID, "?from="+day(-1).Format(time.RFC3339)+"&days=45")

		require.Len(t, resp.Slots, 3)
		assert.Equal(t, past.ID, resp.Slots[0].ID)
		assert.Equal(t, tomorrow.ID, resp.Slots[1].ID)
		assert.Equal(t, later.ID, resp.Slots[2].ID)
	})

	t.Run("slot bound to a zone", func(t *testing.T) {
		zone := seedZone(t, repo, w.ID, zonemodel.TemperatureZoneFrozen, 500)
		bound := seedSlot(t, repo, w.ID, &zone.ID, day(2), 100, true)

		resp := slots(t, w.ID, "?days=3")

		require.Len(t, resp.Slots, 2)
		assert.Equal(t, tomorrow.ID, resp.Slots[0].ID)
		assert.Equal(t, bound.ID, resp.Slots[1].ID)
		require.NotNil(t, resp.Slots[1].ZoneID)
		assert.Equal(t, zone.ID, *resp.Slots[1].ZoneID)
	})

	t.Run("warehouse without slots", func(t *testing.T) {
		resp := slots(t, other.ID, "")

		assert.NotNil(t, resp.Slots)
		assert.Empty(t, resp.Slots)
	})

	t.Run("days out of range - 422", func(t *testing.T) {
		rec := doRequest(t, r, http.MethodGet, "/warehouses/"+w.ID.String()+"/slots?days=91", nil)

		requireValidationFields(t, rec, map[string]string{"days": "too long or above maximum"})
	})

	t.Run("invalid from - 400", func(t *testing.T) {
		rec := doRequest(t, r, http.MethodGet, "/warehouses/"+w.ID.String()+"/slots?from=yesterday", nil)

		requireErrorMessage(t, rec, http.StatusBadRequest, "invalid from, expected RFC3339 date-time")
	})

	t.Run("unknown warehouse - 404", func(t *testing.T) {
		rec := doRequest(t, r, http.MethodGet, "/warehouses/"+uuid.NewString()+"/slots", nil)

		requireErrorMessage(t, rec, http.StatusNotFound, "warehouse not found")
	})
}

// ============================================
// ADD ZONE
// ============================================

func TestWarehouseHandler_AddZone_Integration(t *testing.T) {
	handler, repo := setupWarehouseHandler(t)
	r := setupIntegrationRouter(handler)

	companyA, companyB := uuid.New(), uuid.New()
	w := seedWarehouse(t, repo, companyA, "ColdHub", "Moscow", true)
	seedZone(t, repo, w.ID, zonemodel.TemperatureZoneFrozen, 500)

	owner := auth.User{ID: uuid.New(), CompanyID: companyA, Role: auth.RoleWarehouse}
	// Персонал склада — любой WAREHOUSE-пользователь компании-владельца (создаётся в UserService).
	staff := auth.User{ID: uuid.New(), CompanyID: companyA, Role: auth.RoleWarehouse}
	stranger := auth.User{ID: uuid.New(), CompanyID: companyB, Role: auth.RoleWarehouse}
	admin := auth.User{ID: uuid.New(), CompanyID: companyB, Role: auth.RoleAdmin}
	seller := auth.User{ID: uuid.New(), CompanyID: companyA, Role: auth.RoleSeller}

	zoneBody := func(zone string, min, max float64) map[string]any {
		return map[string]any{
			"temperature_zone": zone,
			"temperature_min":  min,
			"temperature_max":  max,
			"total_capacity":   1000,
		}
	}

	for _, tc := range []struct {
		name           string
		user           *auth.User
		warehouseID    uuid.UUID
		body           map[string]any
		expectedStatus int
		message        string
		checkFields    map[string]string
	}{
		{
			name:           "owner company adds a zone",
			user:           &owner,
			warehouseID:    w.ID,
			body:           zoneBody("chilled", 0, 7),
			expectedStatus: http.StatusCreated,
		},
		{
			name:           "any WAREHOUSE user of the owning company adds a zone",
			user:           &staff,
			warehouseID:    w.ID,
			body:           zoneBody("ambient", 15, 25),
			expectedStatus: http.StatusCreated,
		},
		{
			name:           "admin adds a zone",
			user:           &admin,
			warehouseID:    w.ID,
			body:           zoneBody("hot", 25, 35),
			expectedStatus: http.StatusCreated,
		},
		{
			name:           "duplicate zone - 409",
			user:           &owner,
			warehouseID:    w.ID,
			body:           zoneBody("frozen", -25, -18),
			expectedStatus: http.StatusConflict,
			message:        "zone already exists",
		},
		{
			name:           "WAREHOUSE user of another company - 403",
			user:           &stranger,
			warehouseID:    w.ID,
			body:           zoneBody("frozen", -25, -18),
			expectedStatus: http.StatusForbidden,
			message:        "forbidden",
		},
		{
			name:           "seller of the owning company - 403",
			user:           &seller,
			warehouseID:    w.ID,
			body:           zoneBody("frozen", -25, -18),
			expectedStatus: http.StatusForbidden,
			message:        "forbidden",
		},
		{
			name:           "no user - 403",
			user:           nil,
			warehouseID:    w.ID,
			body:           zoneBody("frozen", -25, -18),
			expectedStatus: http.StatusForbidden,
			message:        "forbidden",
		},
		{
			name:           "unknown warehouse - 404",
			user:           &admin,
			warehouseID:    uuid.New(),
			body:           zoneBody("frozen", -25, -18),
			expectedStatus: http.StatusNotFound,
			message:        "warehouse not found",
		},
		{
			name:           "temperature_min above temperature_max - 422",
			user:           &owner,
			warehouseID:    w.ID,
			body:           zoneBody("frozen", -18, -25),
			expectedStatus: http.StatusUnprocessableEntity,
			checkFields:    map[string]string{"temperature_min": "must be less than or equal to temperature_max"},
		},
		{
			name:           "unknown temperature zone - 422",
			user:           &owner,
			warehouseID:    w.ID,
			body:           zoneBody("freezing", -25, -18),
			expectedStatus: http.StatusUnprocessableEntity,
			checkFields:    map[string]string{"temperature_zone": "invalid value"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := requestAs(t, r, tc.user, http.MethodPost, "/admin/warehouses/"+tc.warehouseID.String()+"/zones", tc.body)

			require.Equal(t, tc.expectedStatus, rec.Code, rec.Body.String())

			switch {
			case tc.checkFields != nil:
				requireValidationFields(t, rec, tc.checkFields)
			case tc.message != "":
				requireErrorMessage(t, rec, tc.expectedStatus, tc.message)
			default:
				var resp warehousehandler.ZoneResponse
				decodeBody(t, rec, &resp)

				assert.Equal(t, w.ID, resp.WarehouseID)
				assert.Equal(t, tc.body["temperature_zone"], resp.TemperatureZone)
				assert.Equal(t, 1000.0, resp.TotalCapacity)
				assert.Equal(t, 1000.0, resp.FreeCapacity)
				assert.True(t, resp.IsActive)
			}
		})
	}

	zones, err := repo.ListZonesByWarehouse(context.Background(), w.ID)
	require.NoError(t, err)

	created := make(map[zonemodel.TemperatureZone]bool, len(zones))
	for _, z := range zones {
		created[z.TemperatureZone] = true
	}
	assert.Equal(t, map[zonemodel.TemperatureZone]bool{
		zonemodel.TemperatureZoneFrozen:  true,
		zonemodel.TemperatureZoneChilled: true,
		zonemodel.TemperatureZoneAmbient: true,
		zonemodel.TemperatureZoneHot:     true,
	}, created)
}

// ============================================
// ADD CATEGORY ACCEPTANCE
// ============================================

func TestWarehouseHandler_AddCategoryAcceptance_Integration(t *testing.T) {
	handler, repo := setupWarehouseHandler(t)
	r := setupIntegrationRouter(handler)

	companyA, companyB := uuid.New(), uuid.New()
	w := seedWarehouse(t, repo, companyA, "ColdHub", "Moscow", true)
	other := seedWarehouse(t, repo, companyB, "Other", "Moscow", true)
	chilled := seedZone(t, repo, w.ID, zonemodel.TemperatureZoneChilled, 1000)
	seedZone(t, repo, w.ID, zonemodel.TemperatureZoneAmbient, 500)
	otherChilled := seedZone(t, repo, other.ID, zonemodel.TemperatureZoneChilled, 1000)

	owner := auth.User{ID: uuid.New(), CompanyID: companyA, Role: auth.RoleWarehouse}
	stranger := auth.User{ID: uuid.New(), CompanyID: companyB, Role: auth.RoleWarehouse}
	seller := auth.User{ID: uuid.New(), CompanyID: companyA, Role: auth.RoleSeller}

	categoryID := uuid.New()

	body := func(zoneID uuid.UUID, zone string) map[string]any {
		return map[string]any{
			"zone_id":          zoneID.String(),
			"category_id":      categoryID.String(),
			"temperature_zone": zone,
		}
	}

	for _, tc := range []struct {
		name           string
		user           *auth.User
		warehouseID    uuid.UUID
		body           map[string]any
		expectedStatus int
		message        string
		checkFields    map[string]string
	}{
		{
			name:           "owner company allows a category",
			user:           &owner,
			warehouseID:    w.ID,
			body:           body(chilled.ID, "chilled"),
			expectedStatus: http.StatusCreated,
		},
		{
			name:           "same category twice - 409",
			user:           &owner,
			warehouseID:    w.ID,
			body:           body(chilled.ID, "chilled"),
			expectedStatus: http.StatusConflict,
			message:        "acceptance already exists",
		},
		{
			name:           "zone of another warehouse - 404",
			user:           &owner,
			warehouseID:    w.ID,
			body:           body(otherChilled.ID, "chilled"),
			expectedStatus: http.StatusNotFound,
			message:        "zone not found",
		},
		{
			name:           "declared zone does not match the zone - 422",
			user:           &owner,
			warehouseID:    w.ID,
			body:           body(chilled.ID, "ambient"),
			expectedStatus: http.StatusUnprocessableEntity,
			checkFields:    map[string]string{"temperature_zone": "does not match zone temperature zone"},
		},
		{
			name:           "WAREHOUSE user of another company - 403",
			user:           &stranger,
			warehouseID:    w.ID,
			body:           body(chilled.ID, "chilled"),
			expectedStatus: http.StatusForbidden,
			message:        "forbidden",
		},
		{
			name:           "seller of the owning company - 403",
			user:           &seller,
			warehouseID:    w.ID,
			body:           body(chilled.ID, "chilled"),
			expectedStatus: http.StatusForbidden,
			message:        "forbidden",
		},
		{
			name:           "no user - 403",
			user:           nil,
			warehouseID:    w.ID,
			body:           body(chilled.ID, "chilled"),
			expectedStatus: http.StatusForbidden,
			message:        "forbidden",
		},
		{
			name:           "unknown warehouse - 404",
			user:           &owner,
			warehouseID:    uuid.New(),
			body:           body(chilled.ID, "chilled"),
			expectedStatus: http.StatusNotFound,
			message:        "warehouse not found",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := requestAs(t, r, tc.user, http.MethodPost, "/admin/warehouses/"+tc.warehouseID.String()+"/acceptance", tc.body)

			require.Equal(t, tc.expectedStatus, rec.Code, rec.Body.String())

			switch {
			case tc.checkFields != nil:
				requireValidationFields(t, rec, tc.checkFields)
			case tc.message != "":
				requireErrorMessage(t, rec, tc.expectedStatus, tc.message)
			default:
				var resp warehousehandler.AcceptanceResponse
				decodeBody(t, rec, &resp)

				assert.Equal(t, w.ID, resp.WarehouseID)
				assert.Equal(t, chilled.ID, resp.ZoneID)
				assert.Equal(t, categoryID, resp.CategoryID)
				assert.Equal(t, "chilled", resp.TemperatureZone)
			}
		})
	}

	acceptances, err := repo.ListAcceptancesByWarehouse(context.Background(), w.ID)
	require.NoError(t, err)
	require.Len(t, acceptances, 1)
	assert.Equal(t, chilled.ID, acceptances[0].ZoneID)
	assert.Equal(t, categoryID, acceptances[0].CategoryID)

	// Чужая зона от отклонённых запросов не пострадала.
	otherAcceptances, err := repo.ListAcceptancesByWarehouse(context.Background(), other.ID)
	require.NoError(t, err)
	assert.Empty(t, otherAcceptances)
}
