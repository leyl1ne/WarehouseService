package intake_test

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
	intakemodel "github.com/leyl1ne/WarehouseService/internal/model/intake"
	slotmodel "github.com/leyl1ne/WarehouseService/internal/model/slot"
	warehousemodel "github.com/leyl1ne/WarehouseService/internal/model/warehouse"
	zonemodel "github.com/leyl1ne/WarehouseService/internal/model/zone"
	postgresrepo "github.com/leyl1ne/WarehouseService/internal/repository/postgres"
	"github.com/leyl1ne/WarehouseService/internal/service"
	fulfillmentservice "github.com/leyl1ne/WarehouseService/internal/service/fulfillment"
	intakeservice "github.com/leyl1ne/WarehouseService/internal/service/intake"
	"github.com/leyl1ne/WarehouseService/internal/testutils"
	intakehandler "github.com/leyl1ne/WarehouseService/internal/transport/http/handler/intake"
)

// stubProductProvider — карточки товаров вместо ProductService.
type stubProductProvider struct {
	products map[uuid.UUID]*fulfillmentservice.ProductInfo
}

// addProduct регистрирует товар с категорией (nil — без категории) и зоной хранения.
func (p *stubProductProvider) addProduct(categoryID *uuid.UUID, zone zonemodel.TemperatureZone) uuid.UUID {
	productID := uuid.New()
	p.products[productID] = &fulfillmentservice.ProductInfo{
		ID:              productID,
		CompanyID:       uuid.New(),
		CategoryID:      categoryID,
		TemperatureZone: zone,
	}

	return productID
}

func (p *stubProductProvider) GetProduct(_ context.Context, productID uuid.UUID) (*fulfillmentservice.ProductInfo, error) {
	product, ok := p.products[productID]
	if !ok {
		return nil, service.ErrProductNotFound
	}

	return product, nil
}

// stubCertificateVerifier — CertificateService: проверку проходят только сертификаты из valid.
type stubCertificateVerifier struct {
	valid map[uuid.UUID]bool
}

func (v *stubCertificateVerifier) VerifyCertificate(_ context.Context, certificateID uuid.UUID) (*intakeservice.CertificateVerification, error) {
	verification := &intakeservice.CertificateVerification{
		CertificateID: certificateID,
		Reason:        "not_found",
	}
	if v.valid[certificateID] {
		verification.Valid = true
		verification.Reason = "valid"
	}

	return verification, nil
}

// intakeStack — хендлер intake поверх настоящего репозитория и сервисов;
// соседние сервисы заменены заглушками.
type intakeStack struct {
	handler      *intakehandler.Handler
	repo         *postgresrepo.Repository
	products     *stubProductProvider
	certificates *stubCertificateVerifier
	router       *gin.Engine
}

func setupIntakeStack(t *testing.T) *intakeStack {
	t.Helper()

	db := testutils.SetupPostgres(t)
	repo := postgresrepo.NewPostgresRepository(db.Pool())

	stack := &intakeStack{
		repo:         repo,
		products:     &stubProductProvider{products: make(map[uuid.UUID]*fulfillmentservice.ProductInfo)},
		certificates: &stubCertificateVerifier{valid: make(map[uuid.UUID]bool)},
	}

	fulfillmentSvc := fulfillmentservice.NewService(repo, stack.products)
	intakeSvc := intakeservice.NewService(repo, fulfillmentSvc, stack.certificates)
	log := testutils.NewDiscardLogger(t)

	stack.handler = intakehandler.NewHandler(log, intakeSvc)
	stack.router = setupIntegrationRouter(stack.handler)

	return stack
}

func setupIntegrationRouter(h *intakehandler.Handler) *gin.Engine {
	r := testutils.SetupGin()
	r.Use(testutils.AuthMiddleware())

	r.POST("/intake-requests", h.CreateIntakeRequest())
	r.GET("/intake-requests", h.ListIntakeRequests())
	r.GET("/intake-requests/:id", h.GetIntakeRequest())
	r.GET("/intake-requests/:id/find-warehouses", h.FindWarehouses())
	r.POST("/intake-requests/:id/schedule", h.ScheduleIntake())
	r.POST("/intake-requests/:id/confirm", h.ConfirmIntake())
	r.POST("/intake-requests/:id/reject", h.RejectIntake())
	return r
}

// requestAs отправляет запрос от имени пользователя (заголовки шлюза X-User-*; user == nil — без них).
func (s *intakeStack) requestAs(t *testing.T, user *auth.User, method, target string, body any) *httptest.ResponseRecorder {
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
	s.router.ServeHTTP(rec, req)

	return rec
}

func (s *intakeStack) seedWarehouse(
	t *testing.T,
	companyID uuid.UUID,
	lat, lon *float64,
	isActive bool,
) *warehousemodel.Warehouse {
	t.Helper()

	now := time.Now()
	created, err := s.repo.CreateWarehouse(context.Background(), warehousemodel.Warehouse{
		ID:        uuid.New(),
		CompanyID: companyID,
		Name:      "ColdHub",
		Address:   "Lenina 1",
		City:      "Moscow",
		Latitude:  lat,
		Longitude: lon,
		IsActive:  isActive,
		CreatedAt: now,
		UpdatedAt: now,
	})
	require.NoError(t, err)

	return created
}

func (s *intakeStack) seedZone(t *testing.T, warehouseID uuid.UUID, zone zonemodel.TemperatureZone, total float64) *zonemodel.Zone {
	t.Helper()

	model, err := zonemodel.NewZone(warehouseID, zone, 0, 7, nil, nil, total)
	require.NoError(t, err)

	created, err := s.repo.CreateZone(context.Background(), *model)
	require.NoError(t, err)

	return created
}

func (s *intakeStack) seedAcceptance(t *testing.T, zone *zonemodel.Zone, categoryID uuid.UUID) {
	t.Helper()

	model, err := acceptancemodel.NewAcceptance(zone.WarehouseID, zone.ID, categoryID, zone.TemperatureZone)
	require.NoError(t, err)

	_, err = s.repo.CreateAcceptance(context.Background(), *model)
	require.NoError(t, err)
}

// seedSlot создаёт активный слот на 8 часов завтра.
func (s *intakeStack) seedSlot(t *testing.T, warehouseID uuid.UUID, zoneID *uuid.UUID, maxCapacity float64) *slotmodel.Slot {
	t.Helper()

	start := time.Now().UTC().AddDate(0, 0, 1)
	model, err := slotmodel.NewSlot(warehouseID, zoneID, start, start.Add(8*time.Hour), maxCapacity)
	require.NoError(t, err)

	created, err := s.repo.CreateSlot(context.Background(), *model)
	require.NoError(t, err)

	return created
}

func (s *intakeStack) storedRequest(t *testing.T, requestID uuid.UUID) *intakemodel.Request {
	t.Helper()

	stored, err := s.repo.GetIntakeRequestByID(context.Background(), requestID)
	require.NoError(t, err)

	return stored
}

func (s *intakeStack) storedItems(t *testing.T, requestID uuid.UUID) []intakemodel.Item {
	t.Helper()

	items, err := s.repo.ListIntakeItems(context.Background(), requestID)
	require.NoError(t, err)

	return items
}

func (s *intakeStack) storedSlot(t *testing.T, slotID uuid.UUID) *slotmodel.Slot {
	t.Helper()

	stored, err := s.repo.GetSlotByID(context.Background(), slotID)
	require.NoError(t, err)

	return stored
}

func (s *intakeStack) storedZone(t *testing.T, zoneID uuid.UUID) *zonemodel.Zone {
	t.Helper()

	stored, err := s.repo.GetZoneByID(context.Background(), zoneID)
	require.NoError(t, err)

	return stored
}

// itemBody возвращает тело позиции заявки.
func itemBody(productID uuid.UUID, zone string, quantity float64) map[string]any {
	return map[string]any{
		"product_id":        productID.String(),
		"expected_quantity": quantity,
		"temperature_zone":  zone,
	}
}

func withCertificate(item map[string]any, certificateID uuid.UUID) map[string]any {
	item["certificate_id"] = certificateID.String()

	return item
}

// confirmBody подтверждает каждую позицию своим количеством.
func confirmBody(received map[uuid.UUID]float64, items []intakemodel.Item) []map[string]any {
	body := make([]map[string]any, 0, len(items))
	for _, item := range items {
		body = append(body, map[string]any{
			"item_id":           item.ID.String(),
			"received_quantity": received[item.ProductID],
		})
	}

	return body
}

// itemOfProduct находит позицию заявки по товару.
func itemOfProduct(t *testing.T, items []intakemodel.Item, productID uuid.UUID) intakemodel.Item {
	t.Helper()

	for _, item := range items {
		if item.ProductID == productID {
			return item
		}
	}

	t.Fatalf("item of product %s not found", productID)

	return intakemodel.Item{}
}

// createRequest создаёт заявку через API и возвращает её ID.
func (s *intakeStack) createRequest(t *testing.T, seller auth.User, items ...map[string]any) uuid.UUID {
	t.Helper()

	rec := s.requestAs(t, &seller, http.MethodPost, "/intake-requests", map[string]any{"items": items})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())

	var resp intakehandler.IntakeRequestResponse
	decodeBody(t, rec, &resp)

	return resp.ID
}

// schedule выбирает склад и слот через API.
func (s *intakeStack) schedule(t *testing.T, seller auth.User, requestID, warehouseID, slotID uuid.UUID) {
	t.Helper()

	rec := s.requestAs(t, &seller, http.MethodPost, "/intake-requests/"+requestID.String()+"/schedule", map[string]any{
		"warehouse_id": warehouseID.String(),
		"slot_id":      slotID.String(),
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
}

// listRequests возвращает список заявок, видимых пользователю.
func (s *intakeStack) listRequests(t *testing.T, user auth.User, query string) intakehandler.IntakeRequestListResponse {
	t.Helper()

	rec := s.requestAs(t, &user, http.MethodGet, "/intake-requests"+query, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var resp intakehandler.IntakeRequestListResponse
	decodeBody(t, rec, &resp)

	return resp
}

// intakeScenario — склад с охлаждённой и сухой зонами, слот на 200 кг,
// товары двух категорий, валидный сертификат.
type intakeScenario struct {
	*intakeStack

	companyA, companyB     uuid.UUID // компании продавцов
	warehouseCompany       uuid.UUID // компания-владелец склада
	outsiderCompany        uuid.UUID // чужая складская компания
	sellerA, sellerB       auth.User
	owner                  auth.User // WAREHOUSE-пользователь компании-владельца
	operator               auth.User // второй WAREHOUSE-пользователь компании-владельца
	outsider               auth.User // WAREHOUSE-пользователь без доступа к складу
	admin                  auth.User
	warehouse              *warehousemodel.Warehouse
	chilled, ambient       *zonemodel.Zone
	slot                   *slotmodel.Slot // слот на весь склад, 200 кг
	categoryChilled        uuid.UUID
	categoryAmbient        uuid.UUID
	productChilled         uuid.UUID
	productAmbient         uuid.UUID
	productWithoutCategory uuid.UUID
	validCertificate       uuid.UUID
}

func newIntakeScenario(t *testing.T) *intakeScenario {
	t.Helper()

	s := &intakeScenario{intakeStack: setupIntakeStack(t)}

	s.companyA, s.companyB = uuid.New(), uuid.New()
	s.warehouseCompany, s.outsiderCompany = uuid.New(), uuid.New()

	s.sellerA = auth.User{ID: uuid.New(), CompanyID: s.companyA, Role: auth.RoleSeller}
	s.sellerB = auth.User{ID: uuid.New(), CompanyID: s.companyB, Role: auth.RoleSeller}
	s.owner = auth.User{ID: uuid.New(), CompanyID: s.warehouseCompany, Role: auth.RoleWarehouse}
	s.operator = auth.User{ID: uuid.New(), CompanyID: s.warehouseCompany, Role: auth.RoleWarehouse}
	s.outsider = auth.User{ID: uuid.New(), CompanyID: s.outsiderCompany, Role: auth.RoleWarehouse}
	s.admin = auth.User{ID: uuid.New(), Role: auth.RoleAdmin}

	s.warehouse = s.seedWarehouse(t, s.warehouseCompany, float64Ptr(55.7558), float64Ptr(37.6173), true)
	s.chilled = s.seedZone(t, s.warehouse.ID, zonemodel.TemperatureZoneChilled, 1000)
	s.ambient = s.seedZone(t, s.warehouse.ID, zonemodel.TemperatureZoneAmbient, 500)
	s.categoryChilled, s.categoryAmbient = uuid.New(), uuid.New()
	s.seedAcceptance(t, s.chilled, s.categoryChilled)
	s.seedAcceptance(t, s.ambient, s.categoryAmbient)

	s.slot = s.seedSlot(t, s.warehouse.ID, nil, 200)

	s.productChilled = s.products.addProduct(&s.categoryChilled, zonemodel.TemperatureZoneChilled)
	s.productAmbient = s.products.addProduct(&s.categoryAmbient, zonemodel.TemperatureZoneAmbient)
	s.productWithoutCategory = s.products.addProduct(nil, zonemodel.TemperatureZoneChilled)

	s.validCertificate = uuid.New()
	s.certificates.valid[s.validCertificate] = true

	return s
}

// ============================================
// CREATE / GET / LIST
// ============================================

func TestIntakeHandler_CreateAndGet_Integration(t *testing.T) {
	s := newIntakeScenario(t)

	created := s.createRequest(t, s.sellerA,
		withCertificate(itemBody(s.productChilled, "chilled", 100), s.validCertificate),
		itemBody(s.productAmbient, "ambient", 50),
	)

	t.Run("owner sees the request with items", func(t *testing.T) {
		rec := s.requestAs(t, &s.sellerA, http.MethodGet, "/intake-requests/"+created.String(), nil)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

		var resp intakehandler.IntakeRequestDetailResponse
		decodeBody(t, rec, &resp)
		assert.Equal(t, created, resp.ID)
		assert.Equal(t, s.companyA, resp.SellerCompanyID)
		assert.Equal(t, "created", resp.Status)
		assert.Nil(t, resp.WarehouseID)

		items := make(map[uuid.UUID]intakehandler.IntakeItemResponse, len(resp.Items))
		for _, item := range resp.Items {
			items[item.ProductID] = item
		}
		require.Len(t, items, 2)

		chilled := items[s.productChilled]
		assert.Equal(t, 100.0, chilled.ExpectedQuantity)
		require.NotNil(t, chilled.CertificateID)
		assert.Equal(t, s.validCertificate, *chilled.CertificateID)
		assert.Equal(t, "chilled", chilled.TemperatureZone)
		assert.Nil(t, chilled.ReceivedQuantity)

		ambient := items[s.productAmbient]
		assert.Equal(t, 50.0, ambient.ExpectedQuantity)
		assert.Nil(t, ambient.CertificateID)
		assert.Equal(t, "ambient", ambient.TemperatureZone)
	})

	for _, tc := range []struct {
		name    string
		user    *auth.User
		status  int
		message string
	}{
		{name: "another seller - 403", user: &s.sellerB, status: http.StatusForbidden, message: "forbidden"},
		{name: "warehouse cannot see a request without a warehouse - 403", user: &s.owner, status: http.StatusForbidden, message: "forbidden"},
		{name: "no user - 403", user: nil, status: http.StatusForbidden, message: "forbidden"},
		{name: "admin sees any request", user: &s.admin, status: http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := s.requestAs(t, tc.user, http.MethodGet, "/intake-requests/"+created.String(), nil)

			require.Equal(t, tc.status, rec.Code, rec.Body.String())
			if tc.message != "" {
				requireErrorMessage(t, rec, tc.status, tc.message)
			}
		})
	}

	t.Run("unknown id - 404", func(t *testing.T) {
		rec := s.requestAs(t, &s.sellerA, http.MethodGet, "/intake-requests/"+uuid.NewString(), nil)

		requireErrorMessage(t, rec, http.StatusNotFound, "intake request not found")
	})

	t.Run("only sellers create requests", func(t *testing.T) {
		buyer := auth.User{ID: uuid.New(), CompanyID: uuid.New(), Role: auth.RoleBuyer}
		sellerWithoutCompany := auth.User{ID: uuid.New(), Role: auth.RoleSeller}
		body := map[string]any{"items": []map[string]any{itemBody(s.productChilled, "chilled", 10)}}

		for _, tc := range []struct {
			name        string
			user        *auth.User
			status      int
			message     string
			checkFields map[string]string
		}{
			{name: "buyer - 403", user: &buyer, status: http.StatusForbidden, message: "forbidden"},
			{name: "warehouse - 403", user: &s.owner, status: http.StatusForbidden, message: "forbidden"},
			{name: "no user - 403", user: nil, status: http.StatusForbidden, message: "forbidden"},
			{name: "seller without company - 422", user: &sellerWithoutCompany, status: http.StatusUnprocessableEntity, checkFields: map[string]string{"company_id": "field is required"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				rec := s.requestAs(t, tc.user, http.MethodPost, "/intake-requests", body)

				require.Equal(t, tc.status, rec.Code, rec.Body.String())
				if tc.checkFields != nil {
					requireValidationFields(t, rec, tc.checkFields)
				} else {
					requireErrorMessage(t, rec, tc.status, tc.message)
				}
			})
		}
	})

	for _, tc := range []struct {
		name   string
		items  []map[string]any
		fields map[string]string
	}{
		{
			name:   "empty items",
			items:  []map[string]any{},
			fields: map[string]string{"items": "too short or below minimum"},
		},
		{
			name:   "zero quantity",
			items:  []map[string]any{itemBody(s.productChilled, "chilled", 0)},
			fields: map[string]string{"items[0].expected_quantity": "field is required"},
		},
		{
			name:   "unknown temperature zone",
			items:  []map[string]any{itemBody(s.productChilled, "freezing", 10)},
			fields: map[string]string{"items[0].temperature_zone": "invalid value"},
		},
		{
			name: "expiration before production",
			items: []map[string]any{{
				"product_id":        s.productChilled.String(),
				"expected_quantity": 10,
				"temperature_zone":  "chilled",
				"production_date":   "2026-12-10",
				"expiration_date":   "2026-12-01",
			}},
			fields: map[string]string{"items[0].expiration_date": "must not be before production_date"},
		},
	} {
		t.Run("validation — "+tc.name, func(t *testing.T) {
			rec := s.requestAs(t, &s.sellerA, http.MethodPost, "/intake-requests", map[string]any{"items": tc.items})

			requireValidationFields(t, rec, tc.fields)
		})
	}

	t.Run("listing is scoped to the seller company", func(t *testing.T) {
		s.createRequest(t, s.sellerA, itemBody(s.productChilled, "chilled", 10))
		s.createRequest(t, s.sellerB, itemBody(s.productChilled, "chilled", 20))

		own := s.listRequests(t, s.sellerA, "")
		assert.Equal(t, 2, own.Total)
		require.Len(t, own.Requests, 2)
		for _, req := range own.Requests {
			assert.Equal(t, s.companyA, req.SellerCompanyID)
		}

		assert.Equal(t, 1, s.listRequests(t, s.sellerB, "").Total)
		assert.Equal(t, 3, s.listRequests(t, s.admin, "").Total)

		limited := s.listRequests(t, s.sellerA, "?limit=1")
		assert.Equal(t, 2, limited.Total)
		require.Len(t, limited.Requests, 1)
		assert.Equal(t, 1, limited.Page)
		assert.Equal(t, 1, limited.Limit)
	})

	t.Run("buyer cannot list - 403", func(t *testing.T) {
		buyer := auth.User{ID: uuid.New(), CompanyID: uuid.New(), Role: auth.RoleBuyer}

		rec := s.requestAs(t, &buyer, http.MethodGet, "/intake-requests", nil)

		requireErrorMessage(t, rec, http.StatusForbidden, "forbidden")
	})
}

// ============================================
// FIND WAREHOUSES
// ============================================

func TestIntakeHandler_FindWarehouses_Integration(t *testing.T) {
	s := newIntakeScenario(t)

	// Второй склад принимает те же категории с запасом вместимости побольше и стоит в Санкт-Петербурге.
	spbLat, spbLon := 59.9386, 30.3141
	spb := s.seedWarehouse(t, uuid.New(), float64Ptr(spbLat), float64Ptr(spbLon), true)
	spbChilled := s.seedZone(t, spb.ID, zonemodel.TemperatureZoneChilled, 2000)
	spbAmbient := s.seedZone(t, spb.ID, zonemodel.TemperatureZoneAmbient, 2000)
	s.seedAcceptance(t, spbChilled, s.categoryChilled)
	s.seedAcceptance(t, spbAmbient, s.categoryAmbient)

	// В охлаждённой зоне мало места: 110 кг туда не поместятся.
	tiny := s.seedWarehouse(t, uuid.New(), nil, nil, true)
	tinyChilled := s.seedZone(t, tiny.ID, zonemodel.TemperatureZoneChilled, 50)
	tinyAmbient := s.seedZone(t, tiny.ID, zonemodel.TemperatureZoneAmbient, 500)
	s.seedAcceptance(t, tinyChilled, s.categoryChilled)
	s.seedAcceptance(t, tinyAmbient, s.categoryAmbient)

	// Не принимает категорию охлаждённого товара.
	picky := s.seedWarehouse(t, uuid.New(), nil, nil, true)
	s.seedZone(t, picky.ID, zonemodel.TemperatureZoneChilled, 1000)
	pickyAmbient := s.seedZone(t, picky.ID, zonemodel.TemperatureZoneAmbient, 500)
	s.seedAcceptance(t, pickyAmbient, s.categoryAmbient)

	// Неактивный склад в подбор не попадает, каким бы вместительным он ни был.
	disabled := s.seedWarehouse(t, uuid.New(), nil, nil, false)
	disabledChilled := s.seedZone(t, disabled.ID, zonemodel.TemperatureZoneChilled, 5000)
	disabledAmbient := s.seedZone(t, disabled.ID, zonemodel.TemperatureZoneAmbient, 5000)
	s.seedAcceptance(t, disabledChilled, s.categoryChilled)
	s.seedAcceptance(t, disabledAmbient, s.categoryAmbient)

	// Спрос: 110 кг охлаждёнки (товар с категорией и товар без категории) и 50 кг сухого склада.
	requestID := s.createRequest(t, s.sellerA,
		itemBody(s.productChilled, "chilled", 100),
		itemBody(s.productAmbient, "ambient", 50),
		itemBody(s.productWithoutCategory, "chilled", 10),
	)

	find := func(t *testing.T, user *auth.User, id uuid.UUID, query string) intakehandler.WarehouseSuggestionsResponse {
		t.Helper()

		rec := s.requestAs(t, user, http.MethodGet, "/intake-requests/"+id.String()+"/find-warehouses"+query, nil)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

		var resp intakehandler.WarehouseSuggestionsResponse
		decodeBody(t, rec, &resp)

		return resp
	}

	t.Run("without coordinates — sorted by free capacity, one suggestion per zone", func(t *testing.T) {
		resp := find(t, &s.sellerA, requestID, "")

		require.Len(t, resp.Suggestions, 4)

		// У охлаждённой зоны склада в Петербурге свободного места больше — он идёт первым.
		assert.Equal(t, spb.ID, resp.Suggestions[0].WarehouseID)
		assert.Equal(t, "chilled", resp.Suggestions[0].TemperatureZone)
		assert.Equal(t, spbChilled.ID, resp.Suggestions[0].ZoneID)
		assert.Equal(t, 2000.0, resp.Suggestions[0].FreeCapacity)
		assert.Equal(t, spb.ID, resp.Suggestions[1].WarehouseID)
		assert.Equal(t, "ambient", resp.Suggestions[1].TemperatureZone)

		assert.Equal(t, s.warehouse.ID, resp.Suggestions[2].WarehouseID)
		assert.Equal(t, "chilled", resp.Suggestions[2].TemperatureZone)
		assert.Equal(t, 1000.0, resp.Suggestions[2].FreeCapacity)
		assert.Equal(t, s.warehouse.ID, resp.Suggestions[3].WarehouseID)
		assert.Equal(t, "ambient", resp.Suggestions[3].TemperatureZone)

		for _, suggestion := range resp.Suggestions {
			assert.Nil(t, suggestion.DistanceKm)
		}
	})

	t.Run("with coordinates — sorted by distance", func(t *testing.T) {
		resp := find(t, &s.sellerA, requestID, "?buyer_lat=55.75&buyer_lon=37.61")

		require.Len(t, resp.Suggestions, 4)

		// Продавец в Москве — московский склад ближе.
		assert.Equal(t, s.warehouse.ID, resp.Suggestions[0].WarehouseID)
		assert.Equal(t, "chilled", resp.Suggestions[0].TemperatureZone)
		assert.Equal(t, s.warehouse.ID, resp.Suggestions[1].WarehouseID)
		assert.Equal(t, "ambient", resp.Suggestions[1].TemperatureZone)
		assert.Equal(t, spb.ID, resp.Suggestions[2].WarehouseID)
		assert.Equal(t, spb.ID, resp.Suggestions[3].WarehouseID)

		for _, suggestion := range resp.Suggestions {
			require.NotNil(t, suggestion.DistanceKm)
		}
		assert.Less(t, *resp.Suggestions[0].DistanceKm, *resp.Suggestions[2].DistanceKm)
	})

	t.Run("request no warehouse can take — empty list", func(t *testing.T) {
		hotCategory := uuid.New()
		hotProduct := s.products.addProduct(&hotCategory, zonemodel.TemperatureZoneHot)

		hot := s.createRequest(t, s.sellerA, itemBody(hotProduct, "hot", 10))

		resp := find(t, &s.sellerA, hot, "")

		assert.NotNil(t, resp.Suggestions)
		assert.Empty(t, resp.Suggestions)
	})

	t.Run("declared zone does not match the product - 422", func(t *testing.T) {
		mismatch := s.createRequest(t, s.sellerA, itemBody(s.productChilled, "ambient", 10))

		rec := s.requestAs(t, &s.sellerA, http.MethodGet, "/intake-requests/"+mismatch.String()+"/find-warehouses", nil)

		requireValidationFields(t, rec, map[string]string{
			"items[0].temperature_zone": "does not match product storage requirements",
		})
	})

	t.Run("unknown product - 404", func(t *testing.T) {
		unknown := s.createRequest(t, s.sellerA, itemBody(uuid.New(), "chilled", 10))

		rec := s.requestAs(t, &s.sellerA, http.MethodGet, "/intake-requests/"+unknown.String()+"/find-warehouses", nil)

		requireErrorMessage(t, rec, http.StatusNotFound, "product not found")
	})

	for _, tc := range []struct {
		name    string
		user    *auth.User
		query   string
		id      uuid.UUID
		status  int
		message string
	}{
		{name: "another seller - 403", user: &s.sellerB, id: requestID, status: http.StatusForbidden, message: "forbidden"},
		{name: "warehouse user is not the owner - 403", user: &s.owner, id: requestID, status: http.StatusForbidden, message: "forbidden"},
		{name: "no user - 403", user: nil, id: requestID, status: http.StatusForbidden, message: "forbidden"},
		{
			name:    "only one coordinate - 400",
			user:    &s.sellerA,
			query:   "?buyer_lat=55.75",
			id:      requestID,
			status:  http.StatusBadRequest,
			message: "buyer_lat and buyer_lon must be passed together",
		},
		{name: "unknown request - 404", user: &s.sellerA, id: uuid.New(), status: http.StatusNotFound, message: "intake request not found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := s.requestAs(t, tc.user, http.MethodGet, "/intake-requests/"+tc.id.String()+"/find-warehouses"+tc.query, nil)

			requireErrorMessage(t, rec, tc.status, tc.message)
		})
	}
}

// ============================================
// SCHEDULE
// ============================================

func TestIntakeHandler_ScheduleIntake_Integration(t *testing.T) {
	s := newIntakeScenario(t)

	requestID := s.createRequest(t, s.sellerA,
		itemBody(s.productChilled, "chilled", 100),
		itemBody(s.productAmbient, "ambient", 50),
	)

	// Склад, где нет сухой зоны.
	noAmbient := s.seedWarehouse(t, uuid.New(), nil, nil, true)
	noAmbientChilled := s.seedZone(t, noAmbient.ID, zonemodel.TemperatureZoneChilled, 1000)
	s.seedAcceptance(t, noAmbientChilled, s.categoryChilled)
	noAmbientSlot := s.seedSlot(t, noAmbient.ID, nil, 300)

	// Неактивный склад со всем необходимым.
	inactive := s.seedWarehouse(t, uuid.New(), nil, nil, false)
	inactiveChilled := s.seedZone(t, inactive.ID, zonemodel.TemperatureZoneChilled, 1000)
	inactiveAmbient := s.seedZone(t, inactive.ID, zonemodel.TemperatureZoneAmbient, 500)
	s.seedAcceptance(t, inactiveChilled, s.categoryChilled)
	s.seedAcceptance(t, inactiveAmbient, s.categoryAmbient)
	inactiveSlot := s.seedSlot(t, inactive.ID, nil, 300)

	// Слоты основного склада: только для охлаждённой зоны и слишком маленький.
	bound := s.seedSlot(t, s.warehouse.ID, &s.chilled.ID, 500)
	small := s.seedSlot(t, s.warehouse.ID, nil, 100)

	scheduleAs := func(t *testing.T, user *auth.User, id, warehouseID, slotID uuid.UUID) *httptest.ResponseRecorder {
		t.Helper()

		return s.requestAs(t, user, http.MethodPost, "/intake-requests/"+id.String()+"/schedule", map[string]any{
			"warehouse_id": warehouseID.String(),
			"slot_id":      slotID.String(),
		})
	}

	for _, tc := range []struct {
		name        string
		user        *auth.User
		warehouseID uuid.UUID
		slotID      uuid.UUID
		status      int
		message     string
	}{
		{name: "another seller - 403", user: &s.sellerB, warehouseID: s.warehouse.ID, slotID: s.slot.ID, status: http.StatusForbidden, message: "forbidden"},
		{name: "no user - 403", user: nil, warehouseID: s.warehouse.ID, slotID: s.slot.ID, status: http.StatusForbidden, message: "forbidden"},
		{name: "unknown warehouse - 404", user: &s.sellerA, warehouseID: uuid.New(), slotID: s.slot.ID, status: http.StatusNotFound, message: "warehouse not found"},
		{name: "unknown slot - 404", user: &s.sellerA, warehouseID: s.warehouse.ID, slotID: uuid.New(), status: http.StatusNotFound, message: "slot not found"},
		{name: "inactive warehouse - 404", user: &s.sellerA, warehouseID: inactive.ID, slotID: inactiveSlot.ID, status: http.StatusNotFound, message: "warehouse not found"},
		{name: "slot of another warehouse - 404", user: &s.sellerA, warehouseID: s.warehouse.ID, slotID: noAmbientSlot.ID, status: http.StatusNotFound, message: "slot not found"},
		{name: "warehouse without a zone for every item - 409", user: &s.sellerA, warehouseID: noAmbient.ID, slotID: noAmbientSlot.ID, status: http.StatusConflict, message: "warehouse cannot accept intake request"},
		{name: "zone-bound slot cannot take items of other zones - 409", user: &s.sellerA, warehouseID: s.warehouse.ID, slotID: bound.ID, status: http.StatusConflict, message: "warehouse cannot accept intake request"},
		{name: "slot is too small - 409", user: &s.sellerA, warehouseID: s.warehouse.ID, slotID: small.ID, status: http.StatusConflict, message: "slot capacity exceeded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := scheduleAs(t, tc.user, requestID, tc.warehouseID, tc.slotID)

			requireErrorMessage(t, rec, tc.status, tc.message)
		})
	}

	t.Run("unknown request - 404", func(t *testing.T) {
		rec := scheduleAs(t, &s.sellerA, uuid.New(), s.warehouse.ID, s.slot.ID)

		requireErrorMessage(t, rec, http.StatusNotFound, "intake request not found")
	})

	t.Run("failed scheduling leaves the request and the slots untouched", func(t *testing.T) {
		assert.Equal(t, intakemodel.StatusCreated, s.storedRequest(t, requestID).Status)
		assert.Equal(t, 0.0, s.storedSlot(t, s.slot.ID).BookedCapacity)
		assert.Equal(t, 0.0, s.storedSlot(t, small.ID).BookedCapacity)
	})

	t.Run("success — the slot is booked for the expected quantity", func(t *testing.T) {
		rec := scheduleAs(t, &s.sellerA, requestID, s.warehouse.ID, s.slot.ID)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

		var resp intakehandler.IntakeRequestResponse
		decodeBody(t, rec, &resp)
		assert.Equal(t, requestID, resp.ID)
		assert.Equal(t, "scheduled", resp.Status)
		require.NotNil(t, resp.WarehouseID)
		assert.Equal(t, s.warehouse.ID, *resp.WarehouseID)
		require.NotNil(t, resp.SlotID)
		assert.Equal(t, s.slot.ID, *resp.SlotID)
		require.NotNil(t, resp.ScheduledAt)

		stored := s.storedRequest(t, requestID)
		assert.Equal(t, intakemodel.StatusScheduled, stored.Status)
		assert.Nil(t, stored.ZoneID)

		assert.Equal(t, 150.0, s.storedSlot(t, s.slot.ID).BookedCapacity)
	})

	t.Run("second scheduling - 409", func(t *testing.T) {
		rec := scheduleAs(t, &s.sellerA, requestID, s.warehouse.ID, s.slot.ID)

		requireErrorMessage(t, rec, http.StatusConflict, "invalid intake request status transition")
		assert.Equal(t, 150.0, s.storedSlot(t, s.slot.ID).BookedCapacity)
	})

	t.Run("warehouse staff see the requests of their warehouse", func(t *testing.T) {
		// Заявка другого продавца на другом складе.
		other := s.createRequest(t, s.sellerB, itemBody(s.productChilled, "chilled", 10))
		s.schedule(t, s.sellerB, other, noAmbient.ID, noAmbientSlot.ID)

		assert.Equal(t, 1, s.listRequests(t, s.owner, "").Total)
		assert.Equal(t, 1, s.listRequests(t, s.owner, "?warehouse_id="+s.warehouse.ID.String()).Total)

		// Любой WAREHOUSE-пользователь компании-владельца видит заявки её складов.
		assert.Equal(t, 1, s.listRequests(t, s.operator, "").Total)

		outsiderList := s.listRequests(t, s.outsider, "")
		assert.Equal(t, 0, outsiderList.Total)
		assert.NotNil(t, outsiderList.Requests)

		rec := s.requestAs(t, &s.outsider, http.MethodGet, "/intake-requests?warehouse_id="+s.warehouse.ID.String(), nil)
		requireErrorMessage(t, rec, http.StatusForbidden, "forbidden")

		for _, tc := range []struct {
			name    string
			user    *auth.User
			status  int
			message string
		}{
			{name: "seller still sees it", user: &s.sellerA, status: http.StatusOK},
			{name: "another staff user of the owning company sees it", user: &s.operator, status: http.StatusOK},
			{name: "outsider - 403", user: &s.outsider, status: http.StatusForbidden, message: "forbidden"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				rec := s.requestAs(t, tc.user, http.MethodGet, "/intake-requests/"+requestID.String(), nil)

				require.Equal(t, tc.status, rec.Code, rec.Body.String())
				if tc.message != "" {
					requireErrorMessage(t, rec, tc.status, tc.message)
				}
			})
		}
	})
}

// ============================================
// CONFIRM
// ============================================

func TestIntakeHandler_ConfirmIntake_Integration(t *testing.T) {
	s := newIntakeScenario(t)

	requestID := s.createRequest(t, s.sellerA,
		withCertificate(itemBody(s.productChilled, "chilled", 100), s.validCertificate),
		itemBody(s.productAmbient, "ambient", 50),
	)
	items := s.storedItems(t, requestID)
	chilledItem := itemOfProduct(t, items, s.productChilled)
	ambientItem := itemOfProduct(t, items, s.productAmbient)

	confirm := func(t *testing.T, user *auth.User, body map[string]any) *httptest.ResponseRecorder {
		t.Helper()

		return s.requestAs(t, user, http.MethodPost, "/intake-requests/"+requestID.String()+"/confirm", body)
	}
	fullReceipt := map[uuid.UUID]float64{s.productChilled: 98.5, s.productAmbient: 50}

	t.Run("request that is not scheduled yet - 409", func(t *testing.T) {
		rec := confirm(t, &s.operator, map[string]any{"items": confirmBody(fullReceipt, items)})

		requireErrorMessage(t, rec, http.StatusConflict, "invalid intake request status transition")
	})

	s.schedule(t, s.sellerA, requestID, s.warehouse.ID, s.slot.ID)

	for _, tc := range []struct {
		name    string
		user    *auth.User
		message string
	}{
		{name: "seller - 403", user: &s.sellerA, message: "forbidden"},
		{name: "warehouse user without access - 403", user: &s.outsider, message: "forbidden"},
		{name: "no user - 403", user: nil, message: "forbidden"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := confirm(t, tc.user, map[string]any{"items": confirmBody(fullReceipt, items)})

			requireErrorMessage(t, rec, http.StatusForbidden, tc.message)
		})
	}

	t.Run("every item must be confirmed - 422", func(t *testing.T) {
		rec := confirm(t, &s.operator, map[string]any{"items": []map[string]any{{
			"item_id":           chilledItem.ID.String(),
			"received_quantity": 98.5,
		}}})

		requireValidationFields(t, rec, map[string]string{
			"items[" + ambientItem.ID.String() + "].received_quantity": "received quantity is required for every item",
		})
	})

	t.Run("unknown item - 400", func(t *testing.T) {
		rec := confirm(t, &s.operator, map[string]any{"items": []map[string]any{{
			"item_id":           uuid.NewString(),
			"received_quantity": 10,
		}}})

		requireErrorMessage(t, rec, http.StatusBadRequest, "intake item not found")
	})

	t.Run("received quantity must be positive - 422", func(t *testing.T) {
		rec := confirm(t, &s.operator, map[string]any{"items": []map[string]any{{
			"item_id":           chilledItem.ID.String(),
			"received_quantity": 0,
		}}})

		requireValidationFields(t, rec, map[string]string{"items[0].received_quantity": "field is required"})
	})

	t.Run("success — receipt, zone capacity and status are persisted", func(t *testing.T) {
		rec := confirm(t, &s.operator, map[string]any{"items": confirmBody(fullReceipt, items)})
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

		var resp intakehandler.IntakeRequestDetailResponse
		decodeBody(t, rec, &resp)
		assert.Equal(t, "completed", resp.Status)
		require.NotNil(t, resp.ReceivedAt)
		require.NotNil(t, resp.CompletedAt)
		require.Len(t, resp.Items, 2)

		stored := s.storedRequest(t, requestID)
		assert.Equal(t, intakemodel.StatusCompleted, stored.Status)
		require.NotNil(t, stored.ReceivedBy)
		assert.Equal(t, s.operator.ID, *stored.ReceivedBy)

		received := itemOfProduct(t, s.storedItems(t, requestID), s.productChilled)
		require.NotNil(t, received.ReceivedQuantity)
		assert.Equal(t, 98.5, *received.ReceivedQuantity)
		require.NotNil(t, received.CertificateID)
		assert.Equal(t, s.validCertificate, *received.CertificateID)

		assert.Equal(t, 98.5, s.storedZone(t, s.chilled.ID).UsedCapacity)
		assert.Equal(t, 50.0, s.storedZone(t, s.ambient.ID).UsedCapacity)

		// Место в слоте занято до конца слота.
		assert.Equal(t, 150.0, s.storedSlot(t, s.slot.ID).BookedCapacity)
	})

	t.Run("second confirm - 409", func(t *testing.T) {
		rec := confirm(t, &s.operator, map[string]any{"items": confirmBody(fullReceipt, items)})

		requireErrorMessage(t, rec, http.StatusConflict, "invalid intake request status transition")
		assert.Equal(t, 98.5, s.storedZone(t, s.chilled.ID).UsedCapacity)
	})
}

// ============================================
// REJECT
// ============================================

func TestIntakeHandler_RejectIntake_Integration(t *testing.T) {
	s := newIntakeScenario(t)

	requestID := s.createRequest(t, s.sellerA,
		itemBody(s.productChilled, "chilled", 100),
		itemBody(s.productAmbient, "ambient", 50),
	)

	reject := func(t *testing.T, user *auth.User, id uuid.UUID, body map[string]any) *httptest.ResponseRecorder {
		t.Helper()

		return s.requestAs(t, user, http.MethodPost, "/intake-requests/"+id.String()+"/reject", body)
	}
	spoiled := map[string]any{"reason": "product_spoiled", "details": "Visible mold on 30% of apples"}

	t.Run("request that is not scheduled yet - 409", func(t *testing.T) {
		rec := reject(t, &s.owner, requestID, spoiled)

		requireErrorMessage(t, rec, http.StatusConflict, "invalid intake request status transition")
	})

	t.Run("unknown reason - 422", func(t *testing.T) {
		rec := reject(t, &s.owner, requestID, map[string]any{"reason": "changed_my_mind"})

		requireValidationFields(t, rec, map[string]string{"reason": "invalid value"})
	})

	s.schedule(t, s.sellerA, requestID, s.warehouse.ID, s.slot.ID)

	for _, tc := range []struct {
		name string
		user *auth.User
	}{
		{name: "seller - 403", user: &s.sellerA},
		{name: "warehouse user without access - 403", user: &s.outsider},
		{name: "no user - 403", user: nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := reject(t, tc.user, requestID, spoiled)

			requireErrorMessage(t, rec, http.StatusForbidden, "forbidden")
		})
	}

	t.Run("success — the booked slot capacity is released", func(t *testing.T) {
		rec := reject(t, &s.owner, requestID, spoiled)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

		var resp intakehandler.IntakeRequestResponse
		decodeBody(t, rec, &resp)
		assert.Equal(t, "rejected", resp.Status)
		require.NotNil(t, resp.RejectionReason)
		assert.Equal(t, "product_spoiled", *resp.RejectionReason)
		require.NotNil(t, resp.ReceivedAt)

		stored := s.storedRequest(t, requestID)
		assert.Equal(t, intakemodel.StatusRejected, stored.Status)
		require.NotNil(t, stored.RejectionDetails)
		assert.Equal(t, "Visible mold on 30% of apples", *stored.RejectionDetails)
		require.NotNil(t, stored.RejectedBy)
		assert.Equal(t, s.owner.ID, *stored.RejectedBy)

		assert.Equal(t, 0.0, s.storedSlot(t, s.slot.ID).BookedCapacity)
	})

	t.Run("rejected request cannot be confirmed - 409", func(t *testing.T) {
		items := s.storedItems(t, requestID)
		body := map[string]any{"items": confirmBody(map[uuid.UUID]float64{s.productChilled: 100, s.productAmbient: 50}, items)}

		rec := s.requestAs(t, &s.operator, http.MethodPost, "/intake-requests/"+requestID.String()+"/confirm", body)

		requireErrorMessage(t, rec, http.StatusConflict, "invalid intake request status transition")
	})

	t.Run("unknown request - 404", func(t *testing.T) {
		rec := reject(t, &s.owner, uuid.New(), spoiled)

		requireErrorMessage(t, rec, http.StatusNotFound, "intake request not found")
	})

	t.Run("any WAREHOUSE user of the owning company can reject too", func(t *testing.T) {
		second := s.createRequest(t, s.sellerA, itemBody(s.productChilled, "chilled", 10))
		s.schedule(t, s.sellerA, second, s.warehouse.ID, s.slot.ID)

		rec := reject(t, &s.operator, second, map[string]any{"reason": "slot_missed"})

		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		assert.Equal(t, intakemodel.StatusRejected, s.storedRequest(t, second).Status)
		assert.Equal(t, 0.0, s.storedSlot(t, s.slot.ID).BookedCapacity)
	})
}

// ============================================
// CONFIRM: CERTIFICATES
// ============================================

func TestIntakeHandler_ConfirmIntake_InvalidCertificate_Integration(t *testing.T) {
	s := newIntakeScenario(t)

	// Сертификат, о котором CertificateService ничего не знает.
	unknownCertificate := uuid.New()

	requestID := s.createRequest(t, s.sellerA, withCertificate(itemBody(s.productChilled, "chilled", 100), unknownCertificate))
	items := s.storedItems(t, requestID)
	chilledItem := itemOfProduct(t, items, s.productChilled)

	s.schedule(t, s.sellerA, requestID, s.warehouse.ID, s.slot.ID)
	require.Equal(t, 100.0, s.storedSlot(t, s.slot.ID).BookedCapacity)

	rec := s.requestAs(t, &s.operator, http.MethodPost, "/intake-requests/"+requestID.String()+"/confirm", map[string]any{
		"items": confirmBody(map[uuid.UUID]float64{s.productChilled: 100}, items),
	})

	requireValidationFields(t, rec, map[string]string{
		"items[" + chilledItem.ID.String() + "].certificate_id": "certificate is invalid: not_found",
	})

	// Заявка отклонена, место в слоте освобождено, вместимость зон не тронута.
	stored := s.storedRequest(t, requestID)
	assert.Equal(t, intakemodel.StatusRejected, stored.Status)
	require.NotNil(t, stored.RejectionReason)
	assert.Equal(t, intakemodel.RejectionReasonCertificateInvalid, *stored.RejectionReason)
	require.NotNil(t, stored.RejectedBy)
	assert.Equal(t, s.operator.ID, *stored.RejectedBy)

	assert.Nil(t, itemOfProduct(t, s.storedItems(t, requestID), s.productChilled).ReceivedQuantity)
	assert.Equal(t, 0.0, s.storedZone(t, s.chilled.ID).UsedCapacity)
	assert.Equal(t, 0.0, s.storedSlot(t, s.slot.ID).BookedCapacity)
}

func TestIntakeHandler_ConfirmIntake_CertificateAtConfirm_Integration(t *testing.T) {
	s := newIntakeScenario(t)

	// Позиция без сертификата: оператор прикладывает сертификат в момент подтверждения.
	requestID := s.createRequest(t, s.sellerA, itemBody(s.productChilled, "chilled", 100))
	items := s.storedItems(t, requestID)
	chilledItem := itemOfProduct(t, items, s.productChilled)

	s.schedule(t, s.sellerA, requestID, s.warehouse.ID, s.slot.ID)

	rec := s.requestAs(t, &s.operator, http.MethodPost, "/intake-requests/"+requestID.String()+"/confirm", map[string]any{
		"items": []map[string]any{{
			"item_id":           chilledItem.ID.String(),
			"received_quantity": 100,
			"certificate_id":    s.validCertificate.String(),
		}},
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	received := itemOfProduct(t, s.storedItems(t, requestID), s.productChilled)
	require.NotNil(t, received.CertificateID)
	assert.Equal(t, s.validCertificate, *received.CertificateID)
	assert.Equal(t, 100.0, s.storedZone(t, s.chilled.ID).UsedCapacity)

	// Позиция без сертификата принимается без проверки: контракт требует проверять
	// только переданные certificate_id.
	second := s.createRequest(t, s.sellerA, itemBody(s.productChilled, "chilled", 10))
	s.schedule(t, s.sellerA, second, s.warehouse.ID, s.slot.ID)

	secondItems := s.storedItems(t, second)
	rec = s.requestAs(t, &s.operator, http.MethodPost, "/intake-requests/"+second.String()+"/confirm", map[string]any{
		"items": confirmBody(map[uuid.UUID]float64{s.productChilled: 10}, secondItems),
	})

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, intakemodel.StatusCompleted, s.storedRequest(t, second).Status)
}

// ============================================
// CONFIRM: ZONE CAPACITY
// ============================================

func TestIntakeHandler_ConfirmIntake_ZoneCapacity_Integration(t *testing.T) {
	s := newIntakeScenario(t)

	// Склад с маленькой охлаждённой зоной и большим слотом: вместимость зоны
	// резервируется в момент приёмки, а не при планировании.
	small := s.seedWarehouse(t, s.warehouseCompany, nil, nil, true)
	smallChilled := s.seedZone(t, small.ID, zonemodel.TemperatureZoneChilled, 100)
	s.seedAcceptance(t, smallChilled, s.categoryChilled)
	bigSlot := s.seedSlot(t, small.ID, nil, 1000)

	confirm := func(t *testing.T, requestID uuid.UUID) *httptest.ResponseRecorder {
		t.Helper()

		return s.requestAs(t, &s.owner, http.MethodPost, "/intake-requests/"+requestID.String()+"/confirm", map[string]any{
			"items": confirmBody(map[uuid.UUID]float64{s.productChilled: 60}, s.storedItems(t, requestID)),
		})
	}

	first := s.createRequest(t, s.sellerA, itemBody(s.productChilled, "chilled", 60))
	s.schedule(t, s.sellerA, first, small.ID, bigSlot.ID)

	rec := confirm(t, first)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, 60.0, s.storedZone(t, smallChilled.ID).UsedCapacity)

	second := s.createRequest(t, s.sellerA, itemBody(s.productChilled, "chilled", 60))
	s.schedule(t, s.sellerA, second, small.ID, bigSlot.ID)

	rec = confirm(t, second)

	requireErrorMessage(t, rec, http.StatusConflict, "insufficient zone capacity")

	// Ничего не зафиксировано: заявка остаётся scheduled, вместимость зоны прежняя.
	assert.Equal(t, intakemodel.StatusScheduled, s.storedRequest(t, second).Status)
	assert.Nil(t, itemOfProduct(t, s.storedItems(t, second), s.productChilled).ReceivedQuantity)
	assert.Equal(t, 60.0, s.storedZone(t, smallChilled.ID).UsedCapacity)
}
