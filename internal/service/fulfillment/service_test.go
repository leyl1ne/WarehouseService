package fulfillment_test

import (
	"context"
	"math"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	zonemodel "github.com/leyl1ne/WarehouseService/internal/model/zone"
	"github.com/leyl1ne/WarehouseService/internal/service"
	fulfillment "github.com/leyl1ne/WarehouseService/internal/service/fulfillment"
	"github.com/leyl1ne/WarehouseService/internal/service/fulfillment/mocks"
)

const (
	chilled = zonemodel.TemperatureZoneChilled
	ambient = zonemodel.TemperatureZoneAmbient
	frozen  = zonemodel.TemperatureZoneFrozen
)

// testEnv — сервис с замоканными репозиторием и ProductService.
type testEnv struct {
	repo     *mocks.Repository
	products *mocks.ProductProvider
	svc      *fulfillment.Service

	// filters — фильтры, с которыми сервис ходил в репозиторий.
	filters []fulfillment.ZoneCandidateFilter
}

// candidateTable — зоны-кандидаты по ключу "<зона>/<категория>" (категория none — запрос без категорий).
type candidateTable map[string][]fulfillment.ZoneCandidate

func newEnv(t *testing.T, products map[uuid.UUID]*fulfillment.ProductInfo, candidates candidateTable) *testEnv {
	t.Helper()

	env := &testEnv{
		repo:     mocks.NewRepository(t),
		products: mocks.NewProductProvider(t),
	}

	env.repo.On("ListZoneCandidates", mock.Anything, mock.Anything).
		Maybe().
		Return(func(_ context.Context, filter fulfillment.ZoneCandidateFilter) ([]fulfillment.ZoneCandidate, error) {
			env.filters = append(env.filters, filter)

			return candidates[lookupKey(filter)], nil
		})

	env.products.On("GetProduct", mock.Anything, mock.Anything).
		Maybe().
		Return(func(_ context.Context, productID uuid.UUID) (*fulfillment.ProductInfo, error) {
			product, ok := products[productID]
			if !ok {
				return nil, service.ErrProductNotFound
			}

			return product, nil
		})

	env.svc = fulfillment.NewService(env.repo, env.products)

	return env
}

func lookupKey(filter fulfillment.ZoneCandidateFilter) string {
	if len(filter.CategoryIDs) == 0 {
		return string(filter.TemperatureZone) + "/none"
	}

	return string(filter.TemperatureZone) + "/" + filter.CategoryIDs[0].String()
}

func key(zone zonemodel.TemperatureZone, categoryID *uuid.UUID) string {
	if categoryID == nil {
		return string(zone) + "/none"
	}

	return string(zone) + "/" + categoryID.String()
}

func product(categoryID *uuid.UUID, zone zonemodel.TemperatureZone) *fulfillment.ProductInfo {
	return &fulfillment.ProductInfo{
		ID:              uuid.New(),
		CategoryID:      categoryID,
		TemperatureZone: zone,
	}
}

func category() *uuid.UUID {
	id := uuid.New()

	return &id
}

// zoneID детерминированно выводится из склада и зоны — как реальная зона в БД.
func zoneID(warehouseID uuid.UUID, zone zonemodel.TemperatureZone) uuid.UUID {
	return uuid.NewSHA1(warehouseID, []byte(zone))
}

// noCoords — у склада нет координат.
var noCoords = math.NaN()

func candidate(warehouseID uuid.UUID, name string, zone zonemodel.TemperatureZone, free, lat, lon float64) fulfillment.ZoneCandidate {
	c := fulfillment.ZoneCandidate{
		WarehouseID:        warehouseID,
		WarehouseCompanyID: uuid.New(),
		Name:               name,
		Address:            name + " address",
		City:               "Moscow",
		ZoneID:             zoneID(warehouseID, zone),
		TemperatureZone:    zone,
		FreeCapacity:       free,
	}

	if !math.IsNaN(lat) {
		c.Latitude = &lat
		c.Longitude = &lon
	}

	return c
}

func ptrZone(zone zonemodel.TemperatureZone) *zonemodel.TemperatureZone {
	return &zone
}

func warehouseIDs(suggestions []fulfillment.Suggestion) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(suggestions))
	for _, s := range suggestions {
		ids = append(ids, s.WarehouseID)
	}

	return ids
}

func requireValidationError(t *testing.T, err error, field string) {
	t.Helper()

	var ve service.ValidationError

	require.ErrorAs(t, err, &ve)
	assert.Contains(t, ve.Fields, field)
}

// --- FindWarehousesForProduct ---

func Test_Service_FindWarehousesForProduct(t *testing.T) {
	w1, w2, w3 := uuid.New(), uuid.New(), uuid.New()
	productID := uuid.New()

	type mockSetup struct {
		product    *fulfillment.ProductInfo
		candidates candidateTable
	}

	cases := []struct {
		name            string
		input           fulfillment.FindWarehousesForProductInput
		mockSetup       mockSetup
		expectErr       error
		validationField string
		check           func(t *testing.T, env *testEnv, suggestions []fulfillment.Suggestion)
	}{
		{
			name:  "success — sorted by free capacity desc",
			input: fulfillment.FindWarehousesForProductInput{ProductID: productID, Quantity: 100},
			mockSetup: mockSetup{
				product: product(nil, chilled),
				candidates: candidateTable{
					key(chilled, nil): {
						candidate(w1, "ColdHub", chilled, 300, noCoords, noCoords),
						candidate(w2, "North", chilled, 500, noCoords, noCoords),
						candidate(w3, "Small", chilled, 100, noCoords, noCoords),
					},
				},
			},
			check: func(t *testing.T, env *testEnv, suggestions []fulfillment.Suggestion) {
				require.Len(t, suggestions, 3)

				// Порядок задаёт сервис, а не БД: свободная вместимость по убыванию.
				assert.Equal(t, []uuid.UUID{w2, w1, w3}, warehouseIDs(suggestions))

				first := suggestions[0]
				assert.Equal(t, "North", first.Name)
				assert.Equal(t, "North address", first.Address)
				assert.Equal(t, zoneID(w2, chilled), first.ZoneID)
				assert.Equal(t, chilled, first.TemperatureZone)
				assert.Equal(t, 500.0, first.FreeCapacity)
				assert.Nil(t, first.DistanceKm)

				// Зона взята из карточки товара; у товара нет категории — фильтр по acceptance не нужен.
				require.Len(t, env.filters, 1)
				assert.Equal(t, chilled, env.filters[0].TemperatureZone)
				assert.Nil(t, env.filters[0].CategoryIDs)
			},
		},
		{
			name: "success — sorted by distance when coordinates are passed",
			input: fulfillment.FindWarehousesForProductInput{
				ProductID: productID,
				Quantity:  1,
				Location:  &fulfillment.Location{Lat: 55.7558, Lon: 37.6173},
			},
			mockSetup: mockSetup{
				product: product(nil, chilled),
				candidates: candidateTable{
					key(chilled, nil): {
						// Больше свободного места, но нет координат — идёт последним.
						candidate(w3, "NoCoords", chilled, 900, noCoords, noCoords),
						candidate(w2, "SPb", chilled, 500, 59.9343, 30.3351),
						candidate(w1, "Moscow", chilled, 100, 55.7558, 37.6173),
					},
				},
			},
			check: func(t *testing.T, env *testEnv, suggestions []fulfillment.Suggestion) {
				require.Len(t, suggestions, 3)
				assert.Equal(t, []uuid.UUID{w1, w2, w3}, warehouseIDs(suggestions))

				require.NotNil(t, suggestions[0].DistanceKm)
				assert.InDelta(t, 0, *suggestions[0].DistanceKm, 0.01)

				require.NotNil(t, suggestions[1].DistanceKm)
				assert.InDelta(t, 634, *suggestions[1].DistanceKm, 2)

				// Без координат у склада расстояние неизвестно.
				assert.Nil(t, suggestions[2].DistanceKm)
			},
		},
		{
			name: "success — required zone is used when product has no storage requirements",
			input: fulfillment.FindWarehousesForProductInput{
				ProductID:    productID,
				Quantity:     10,
				RequiredZone: ptrZone(ambient),
			},
			mockSetup: mockSetup{
				product: product(nil, ""),
				candidates: candidateTable{
					key(ambient, nil): {candidate(w1, "Dry", ambient, 50, noCoords, noCoords)},
				},
			},
			check: func(t *testing.T, env *testEnv, suggestions []fulfillment.Suggestion) {
				require.Len(t, suggestions, 1)
				assert.Equal(t, w1, suggestions[0].WarehouseID)
				assert.Equal(t, ambient, suggestions[0].TemperatureZone)
			},
		},
		{
			name:  "success — no matching warehouse",
			input: fulfillment.FindWarehousesForProductInput{ProductID: productID, Quantity: 100},
			mockSetup: mockSetup{
				product:    product(nil, chilled),
				candidates: candidateTable{},
			},
			check: func(t *testing.T, env *testEnv, suggestions []fulfillment.Suggestion) {
				assert.NotNil(t, suggestions)
				assert.Empty(t, suggestions)
			},
		},
		{
			name: "required zone does not match product storage requirements",
			input: fulfillment.FindWarehousesForProductInput{
				ProductID:    productID,
				Quantity:     10,
				RequiredZone: ptrZone(ambient),
			},
			mockSetup:       mockSetup{product: product(nil, chilled)},
			validationField: "temperature_zone",
		},
		{
			name:            "product has no storage requirements and zone is not passed",
			input:           fulfillment.FindWarehousesForProductInput{ProductID: productID, Quantity: 10},
			mockSetup:       mockSetup{product: product(nil, "")},
			validationField: "temperature_zone",
		},
		{
			name:      "product not found",
			input:     fulfillment.FindWarehousesForProductInput{ProductID: productID, Quantity: 10},
			mockSetup: mockSetup{product: nil},
			expectErr: service.ErrProductNotFound,
		},
		{
			name:            "validation — product id is required",
			input:           fulfillment.FindWarehousesForProductInput{Quantity: 10},
			mockSetup:       mockSetup{product: product(nil, chilled)},
			validationField: "product_id",
		},
		{
			name:            "validation — quantity must be positive",
			input:           fulfillment.FindWarehousesForProductInput{ProductID: productID, Quantity: 0},
			mockSetup:       mockSetup{product: product(nil, chilled)},
			validationField: "quantity",
		},
		{
			name: "validation — invalid required zone",
			input: fulfillment.FindWarehousesForProductInput{
				ProductID:    productID,
				Quantity:     10,
				RequiredZone: ptrZone(zonemodel.TemperatureZone("warm")),
			},
			mockSetup:       mockSetup{product: product(nil, chilled)},
			validationField: "temperature_zone",
		},
		{
			name: "validation — location out of range",
			input: fulfillment.FindWarehousesForProductInput{
				ProductID: productID,
				Quantity:  10,
				Location:  &fulfillment.Location{Lat: 91, Lon: 0},
			},
			mockSetup:       mockSetup{product: product(nil, chilled)},
			validationField: "buyer_lat",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			products := map[uuid.UUID]*fulfillment.ProductInfo{}
			if tc.mockSetup.product != nil {
				products[productID] = tc.mockSetup.product
			}

			env := newEnv(t, products, tc.mockSetup.candidates)

			suggestions, err := env.svc.FindWarehousesForProduct(context.Background(), tc.input)

			switch {
			case tc.expectErr != nil:
				require.ErrorIs(t, err, tc.expectErr)
				assert.Nil(t, suggestions)
			case tc.validationField != "":
				requireValidationError(t, err, tc.validationField)
				assert.Nil(t, suggestions)
			default:
				require.NoError(t, err)
				tc.check(t, env, suggestions)
			}
		})
	}
}

// --- FindWarehousesForItems ---

func Test_Service_FindWarehousesForItems(t *testing.T) {
	w1, w2 := uuid.New(), uuid.New()
	p1, pAmb, pNoCat := uuid.New(), uuid.New(), uuid.New()
	c1, c2 := category(), category()

	// p1 — охлаждёнка, pAmb — сухой склад, pNoCat — товар без категории.
	products := map[uuid.UUID]*fulfillment.ProductInfo{
		p1:     product(c1, chilled),
		pAmb:   product(c2, ambient),
		pNoCat: product(nil, chilled),
	}

	chilledItem := fulfillment.ItemNeed{ProductID: p1, Quantity: 100, TemperatureZone: ptrZone(chilled)}
	ambientItem := fulfillment.ItemNeed{ProductID: pAmb, Quantity: 50, TemperatureZone: ptrZone(ambient)}

	cases := []struct {
		name       string
		items      []fulfillment.ItemNeed
		location   *fulfillment.Location
		candidates candidateTable
		check      func(t *testing.T, env *testEnv, suggestions []fulfillment.Suggestion)
	}{
		{
			name:  "only a warehouse with a zone for every item is returned",
			items: []fulfillment.ItemNeed{chilledItem, ambientItem},
			candidates: candidateTable{
				key(chilled, c1): {
					candidate(w1, "ColdHub", chilled, 500, noCoords, noCoords),
					candidate(w2, "North", chilled, 800, noCoords, noCoords),
				},
				key(ambient, c2): {
					candidate(w1, "ColdHub", ambient, 200, noCoords, noCoords),
				},
			},
			check: func(t *testing.T, env *testEnv, suggestions []fulfillment.Suggestion) {
				require.Len(t, suggestions, 2)

				// По одной записи на каждую нужную зону, сгруппированы по складу.
				assert.Equal(t, w1, suggestions[0].WarehouseID)
				assert.Equal(t, chilled, suggestions[0].TemperatureZone)
				assert.Equal(t, zoneID(w1, chilled), suggestions[0].ZoneID)
				assert.Equal(t, 500.0, suggestions[0].FreeCapacity)

				assert.Equal(t, w1, suggestions[1].WarehouseID)
				assert.Equal(t, ambient, suggestions[1].TemperatureZone)
				assert.Equal(t, 200.0, suggestions[1].FreeCapacity)
			},
		},
		{
			name:  "free capacity must cover the whole demand of the zone",
			items: []fulfillment.ItemNeed{chilledItem},
			candidates: candidateTable{
				key(chilled, c1): {candidate(w1, "ColdHub", chilled, 99.99, noCoords, noCoords)},
			},
			check: func(t *testing.T, env *testEnv, suggestions []fulfillment.Suggestion) {
				assert.Empty(t, suggestions)
			},
		},
		{
			name: "demand of the zone is summed over items",
			items: []fulfillment.ItemNeed{
				chilledItem,
				// float64: 100 + 0.2 = 100.20000000000002 — сравнение идёт с точностью до копеек.
				{ProductID: p1, Quantity: 0.2, TemperatureZone: ptrZone(chilled)},
			},
			candidates: candidateTable{
				key(chilled, c1): {candidate(w1, "ColdHub", chilled, 100.20, noCoords, noCoords)},
			},
			check: func(t *testing.T, env *testEnv, suggestions []fulfillment.Suggestion) {
				require.Len(t, suggestions, 1)
				assert.Equal(t, w1, suggestions[0].WarehouseID)
			},
		},
		{
			name: "zone must accept every category of the zone",
			items: []fulfillment.ItemNeed{
				chilledItem,
				{ProductID: p2(t, products, c2), Quantity: 40, TemperatureZone: ptrZone(chilled)},
			},
			candidates: candidateTable{
				key(chilled, c1): {
					candidate(w1, "Partial", chilled, 500, noCoords, noCoords),
					candidate(w2, "Full", chilled, 300, noCoords, noCoords),
				},
				key(chilled, c2): {
					candidate(w2, "Full", chilled, 300, noCoords, noCoords),
				},
			},
			check: func(t *testing.T, env *testEnv, suggestions []fulfillment.Suggestion) {
				require.Len(t, suggestions, 1)
				assert.Equal(t, w2, suggestions[0].WarehouseID)
			},
		},
		{
			name:  "warehouses are ranked by their best position among zones",
			items: []fulfillment.ItemNeed{chilledItem, ambientItem},
			candidates: candidateTable{
				key(chilled, c1): {
					candidate(w2, "North", chilled, 600, noCoords, noCoords),
					candidate(w1, "ColdHub", chilled, 500, noCoords, noCoords),
				},
				key(ambient, c2): {
					candidate(w1, "ColdHub", ambient, 900, noCoords, noCoords),
					candidate(w2, "North", ambient, 100, noCoords, noCoords),
				},
			},
			check: func(t *testing.T, env *testEnv, suggestions []fulfillment.Suggestion) {
				// Лучшая позиция у обоих складов — 0; тай-брейк по id склада.
				require.Len(t, suggestions, 4)

				first := suggestions[0].WarehouseID
				assert.Equal(t, first, suggestions[1].WarehouseID, "rows of one warehouse are contiguous")
				assert.Equal(t, []zonemodel.TemperatureZone{chilled, ambient},
					[]zonemodel.TemperatureZone{suggestions[0].TemperatureZone, suggestions[1].TemperatureZone})

				second := suggestions[2].WarehouseID
				assert.Equal(t, second, suggestions[3].WarehouseID)
				assert.NotEqual(t, first, second)
			},
		},
		{
			name:     "nearest warehouse goes first when coordinates are passed",
			items:    []fulfillment.ItemNeed{chilledItem},
			location: &fulfillment.Location{Lat: 55.7558, Lon: 37.6173},
			candidates: candidateTable{
				key(chilled, c1): {
					candidate(w2, "SPb", chilled, 500, 59.9343, 30.3351),
					candidate(w1, "Moscow", chilled, 100, 55.7558, 37.6173),
				},
			},
			check: func(t *testing.T, env *testEnv, suggestions []fulfillment.Suggestion) {
				// Оба склада подходят; ближе тот, что в той же точке.
				require.Len(t, suggestions, 2)
				assert.Equal(t, w1, suggestions[0].WarehouseID)
				require.NotNil(t, suggestions[0].DistanceKm)
				assert.InDelta(t, 0, *suggestions[0].DistanceKm, 0.01)

				assert.Equal(t, w2, suggestions[1].WarehouseID)
				require.NotNil(t, suggestions[1].DistanceKm)
				assert.InDelta(t, 634, *suggestions[1].DistanceKm, 2)
			},
		},
		{
			name:  "uncategorized products skip the acceptance filter",
			items: []fulfillment.ItemNeed{{ProductID: pNoCat, Quantity: 50, TemperatureZone: ptrZone(chilled)}},
			candidates: candidateTable{
				key(chilled, nil): {candidate(w1, "AnyGoods", chilled, 200, noCoords, noCoords)},
			},
			check: func(t *testing.T, env *testEnv, suggestions []fulfillment.Suggestion) {
				require.Len(t, suggestions, 1)
				assert.Equal(t, w1, suggestions[0].WarehouseID)

				require.Len(t, env.filters, 1)
				assert.Nil(t, env.filters[0].CategoryIDs)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newEnv(t, products, tc.candidates)

			suggestions, err := env.svc.FindWarehousesForItems(context.Background(), tc.items, tc.location)

			require.NoError(t, err)
			tc.check(t, env, suggestions)
		})
	}
}

// p2 регистрирует в карточках товар с категорией categoryID в зоне chilled и возвращает его id.
func p2(t *testing.T, products map[uuid.UUID]*fulfillment.ProductInfo, categoryID *uuid.UUID) uuid.UUID {
	t.Helper()

	productID := uuid.New()
	products[productID] = product(categoryID, chilled)

	return productID
}

func Test_Service_FindWarehousesForItems_Errors(t *testing.T) {
	p1, p2, pNoZone := uuid.New(), uuid.New(), uuid.New()
	c1, c2 := category(), category()

	// pNoZone — товар без требований к хранению.
	products := map[uuid.UUID]*fulfillment.ProductInfo{
		p1:      product(c1, chilled),
		p2:      product(c2, chilled),
		pNoZone: product(c1, ""),
	}

	cases := []struct {
		name            string
		items           []fulfillment.ItemNeed
		expectErr       error
		validationField string
	}{
		{
			name: "declared zone does not match product",
			items: []fulfillment.ItemNeed{
				{ProductID: p1, Quantity: 1, TemperatureZone: ptrZone(chilled)},
				{ProductID: p2, Quantity: 1, TemperatureZone: ptrZone(frozen)},
			},
			validationField: "items[1].temperature_zone",
		},
		{
			name:            "product has no storage requirements",
			items:           []fulfillment.ItemNeed{{ProductID: pNoZone, Quantity: 1}},
			validationField: "items[0].temperature_zone",
		},
		{
			name:      "item without quantity",
			items:     []fulfillment.ItemNeed{{ProductID: p1, Quantity: 0, TemperatureZone: ptrZone(chilled)}},
			expectErr: service.ErrBadRequest,
		},
		{
			name:      "product not found",
			items:     []fulfillment.ItemNeed{{ProductID: uuid.New(), Quantity: 1, TemperatureZone: ptrZone(chilled)}},
			expectErr: service.ErrProductNotFound,
		},
		{
			name:      "empty items",
			items:     nil,
			expectErr: service.ErrBadRequest,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newEnv(t, products, candidateTable{})

			suggestions, err := env.svc.FindWarehousesForItems(context.Background(), tc.items, nil)

			require.Error(t, err)
			assert.Nil(t, suggestions)

			if tc.expectErr != nil {
				require.ErrorIs(t, err, tc.expectErr)
			}

			if tc.validationField != "" {
				requireValidationError(t, err, tc.validationField)
			}
		})
	}

	t.Run("product service outage", func(t *testing.T) {
		env := newEnv(t, products, candidateTable{})

		env.products.ExpectedCalls = nil
		env.products.On("GetProduct", mock.Anything, mock.Anything).
			Return(nil, service.ErrProductServiceUnavailable).
			Once()

		_, err := env.svc.FindWarehousesForItems(context.Background(), []fulfillment.ItemNeed{
			{ProductID: p1, Quantity: 1, TemperatureZone: ptrZone(chilled)},
		}, nil)

		require.ErrorIs(t, err, service.ErrProductServiceUnavailable)
	})
}

// --- FindWarehousesForOrder ---

func Test_Service_FindWarehousesForOrder(t *testing.T) {
	w1, w2, w3 := uuid.New(), uuid.New(), uuid.New()
	p1, p2, p3, pAmb := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	c1, c2, c3 := category(), category(), category()

	products := map[uuid.UUID]*fulfillment.ProductInfo{
		p1:   product(c1, chilled),
		p2:   product(c2, chilled),
		p3:   product(c3, chilled),
		pAmb: product(c2, ambient),
	}

	item := func(productID uuid.UUID, quantity float64) fulfillment.ItemNeed {
		return fulfillment.ItemNeed{ProductID: productID, Quantity: quantity}
	}

	cases := []struct {
		name       string
		items      []fulfillment.ItemNeed
		location   *fulfillment.Location
		candidates candidateTable
		check      func(t *testing.T, plan *fulfillment.OrderPlan)
	}{
		{
			name:  "consolidated on the warehouse that covers the most groups",
			items: []fulfillment.ItemNeed{item(p1, 100), item(p2, 50)},
			candidates: candidateTable{
				key(chilled, c1): {
					candidate(w1, "Full", chilled, 500, noCoords, noCoords),
					candidate(w2, "Partial", chilled, 1000, noCoords, noCoords),
				},
				key(chilled, c2): {candidate(w1, "Full", chilled, 500, noCoords, noCoords)},
			},
			check: func(t *testing.T, plan *fulfillment.OrderPlan) {
				assert.True(t, plan.Consolidatable)
				assert.Empty(t, plan.Unfulfillable)

				require.Len(t, plan.Entries, 1)
				assert.Equal(t, w1, plan.Entries[0].WarehouseID)
				assert.Equal(t, chilled, plan.Entries[0].TemperatureZone)
				assert.Equal(t, []fulfillment.PlanItem{{ProductID: p1, Quantity: 100}, {ProductID: p2, Quantity: 50}}, plan.Entries[0].Items)
			},
		},
		{
			name:  "one warehouse with two zones is still consolidatable",
			items: []fulfillment.ItemNeed{item(p1, 100), item(pAmb, 50)},
			candidates: candidateTable{
				key(chilled, c1): {candidate(w1, "Both", chilled, 500, noCoords, noCoords)},
				key(ambient, c2): {candidate(w1, "Both", ambient, 500, noCoords, noCoords)},
			},
			check: func(t *testing.T, plan *fulfillment.OrderPlan) {
				assert.True(t, plan.Consolidatable)
				assert.Empty(t, plan.Unfulfillable)

				require.Len(t, plan.Entries, 2)
				assert.Equal(t, w1, plan.Entries[0].WarehouseID)
				assert.Equal(t, chilled, plan.Entries[0].TemperatureZone)
				assert.Equal(t, w1, plan.Entries[1].WarehouseID)
				assert.Equal(t, ambient, plan.Entries[1].TemperatureZone)
				assert.Equal(t, []fulfillment.PlanItem{{ProductID: pAmb, Quantity: 50}}, plan.Entries[1].Items)
			},
		},
		{
			name:  "split when a single warehouse lacks capacity",
			items: []fulfillment.ItemNeed{item(p1, 100)},
			candidates: candidateTable{
				key(chilled, c1): {
					candidate(w1, "A", chilled, 60, noCoords, noCoords),
					candidate(w2, "B", chilled, 50, noCoords, noCoords),
				},
			},
			check: func(t *testing.T, plan *fulfillment.OrderPlan) {
				assert.False(t, plan.Consolidatable)
				assert.Empty(t, plan.Unfulfillable)

				require.Len(t, plan.Entries, 2)
				// Первым берётся склад с большей свободной вместимостью.
				assert.Equal(t, w1, plan.Entries[0].WarehouseID)
				assert.Equal(t, []fulfillment.PlanItem{{ProductID: p1, Quantity: 60}}, plan.Entries[0].Items)
				// Второму достаётся только остаток.
				assert.Equal(t, w2, plan.Entries[1].WarehouseID)
				assert.Equal(t, []fulfillment.PlanItem{{ProductID: p1, Quantity: 40}}, plan.Entries[1].Items)
			},
		},
		{
			name:  "remainder that cannot be placed is reported as unfulfillable",
			items: []fulfillment.ItemNeed{item(p1, 100)},
			candidates: candidateTable{
				key(chilled, c1): {candidate(w1, "A", chilled, 60, noCoords, noCoords)},
			},
			check: func(t *testing.T, plan *fulfillment.OrderPlan) {
				assert.False(t, plan.Consolidatable)

				require.Len(t, plan.Entries, 1)
				assert.Equal(t, []fulfillment.PlanItem{{ProductID: p1, Quantity: 60}}, plan.Entries[0].Items)

				require.Len(t, plan.Unfulfillable, 1)
				assert.Equal(t, fulfillment.UnfulfillableItem{
					ProductID:         p1,
					RequestedQuantity: 100,
					Reason:            fulfillment.ReasonNoCapacity,
				}, plan.Unfulfillable[0])
			},
		},
		{
			name:       "no zone with capacity at all",
			items:      []fulfillment.ItemNeed{item(p1, 10)},
			candidates: candidateTable{},
			check: func(t *testing.T, plan *fulfillment.OrderPlan) {
				assert.False(t, plan.Consolidatable)
				assert.Empty(t, plan.Entries)

				require.Len(t, plan.Unfulfillable, 1)
				assert.Equal(t, p1, plan.Unfulfillable[0].ProductID)
				assert.Equal(t, 10.0, plan.Unfulfillable[0].RequestedQuantity)
				assert.Equal(t, fulfillment.ReasonNoCapacity, plan.Unfulfillable[0].Reason)
			},
		},
		{
			name:  "category nobody accepts",
			items: []fulfillment.ItemNeed{item(p1, 10), item(p2, 10)},
			candidates: candidateTable{
				// Зона есть, но только для другой категории.
				key(chilled, c1): {candidate(w1, "A", chilled, 500, noCoords, noCoords)},
			},
			check: func(t *testing.T, plan *fulfillment.OrderPlan) {
				assert.False(t, plan.Consolidatable)

				require.Len(t, plan.Entries, 1)
				assert.Equal(t, []fulfillment.PlanItem{{ProductID: p1, Quantity: 10}}, plan.Entries[0].Items)

				require.Len(t, plan.Unfulfillable, 1)
				assert.Equal(t, p2, plan.Unfulfillable[0].ProductID)
				assert.Equal(t, fulfillment.ReasonNoWarehouseAcceptsCategory, plan.Unfulfillable[0].Reason)
			},
		},
		{
			name:  "duplicate products are merged",
			items: []fulfillment.ItemNeed{item(p1, 30), item(p1, 20)},
			candidates: candidateTable{
				key(chilled, c1): {candidate(w1, "A", chilled, 100, noCoords, noCoords)},
			},
			check: func(t *testing.T, plan *fulfillment.OrderPlan) {
				assert.True(t, plan.Consolidatable)

				require.Len(t, plan.Entries, 1)
				assert.Equal(t, []fulfillment.PlanItem{{ProductID: p1, Quantity: 50}}, plan.Entries[0].Items)
			},
		},
		{
			name:     "nearest warehouse is preferred when coverage ties",
			items:    []fulfillment.ItemNeed{item(p1, 10)},
			location: &fulfillment.Location{Lat: 55.7558, Lon: 37.6173},
			candidates: candidateTable{
				key(chilled, c1): {
					candidate(w2, "SPb", chilled, 500, 59.9343, 30.3351),
					candidate(w1, "Moscow", chilled, 100, 55.7558, 37.6173),
				},
			},
			check: func(t *testing.T, plan *fulfillment.OrderPlan) {
				require.Len(t, plan.Entries, 1)
				assert.Equal(t, w1, plan.Entries[0].WarehouseID)
			},
		},
		{
			name:  "greedy picks the warehouse covering the most groups",
			items: []fulfillment.ItemNeed{item(p1, 1), item(p2, 1), item(p3, 1)},
			candidates: candidateTable{
				key(chilled, c1): {candidate(w1, "AB", chilled, 1000, noCoords, noCoords), candidate(w2, "ABC", chilled, 1000, noCoords, noCoords)},
				key(chilled, c2): {candidate(w1, "AB", chilled, 1000, noCoords, noCoords), candidate(w2, "ABC", chilled, 1000, noCoords, noCoords)},
				key(chilled, c3): {candidate(w2, "ABC", chilled, 1000, noCoords, noCoords), candidate(w3, "C", chilled, 1000, noCoords, noCoords)},
			},
			check: func(t *testing.T, plan *fulfillment.OrderPlan) {
				assert.True(t, plan.Consolidatable)

				require.Len(t, plan.Entries, 1)
				assert.Equal(t, w2, plan.Entries[0].WarehouseID)
				require.Len(t, plan.Entries[0].Items, 3)
			},
		},
		{
			name:  "second warehouse is added for a category the first one lacks",
			items: []fulfillment.ItemNeed{item(p1, 10), item(p3, 10)},
			candidates: candidateTable{
				key(chilled, c1): {candidate(w1, "A", chilled, 100, noCoords, noCoords)},
				key(chilled, c3): {candidate(w2, "C", chilled, 100, noCoords, noCoords)},
			},
			check: func(t *testing.T, plan *fulfillment.OrderPlan) {
				assert.False(t, plan.Consolidatable)
				assert.Empty(t, plan.Unfulfillable)

				require.Len(t, plan.Entries, 2)
				assert.Equal(t, w1, plan.Entries[0].WarehouseID)
				assert.Equal(t, []fulfillment.PlanItem{{ProductID: p1, Quantity: 10}}, plan.Entries[0].Items)
				assert.Equal(t, w2, plan.Entries[1].WarehouseID)
				assert.Equal(t, []fulfillment.PlanItem{{ProductID: p3, Quantity: 10}}, plan.Entries[1].Items)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newEnv(t, products, tc.candidates)

			plan, err := env.svc.FindWarehousesForOrder(context.Background(), fulfillment.FindWarehousesForOrderInput{
				Items:    tc.items,
				Location: tc.location,
			})

			require.NoError(t, err)
			require.NotNil(t, plan)
			tc.check(t, plan)
		})
	}
}

func Test_Service_FindWarehousesForOrder_Errors(t *testing.T) {
	p1, p2 := uuid.New(), uuid.New()
	c1, c2 := category(), category()

	products := map[uuid.UUID]*fulfillment.ProductInfo{
		p1: product(c1, chilled),
		p2: product(c2, ambient),
	}

	cases := []struct {
		name            string
		input           fulfillment.FindWarehousesForOrderInput
		expectErr       error
		validationField string
	}{
		{
			name:      "empty items",
			input:     fulfillment.FindWarehousesForOrderInput{},
			expectErr: service.ErrBadRequest,
		},
		{
			name: "product id is required",
			input: fulfillment.FindWarehousesForOrderInput{
				Items: []fulfillment.ItemNeed{{Quantity: 1}, {ProductID: p1, Quantity: 1}},
			},
			validationField: "items[0].product_id",
		},
		{
			name: "quantity must be positive",
			input: fulfillment.FindWarehousesForOrderInput{
				Items: []fulfillment.ItemNeed{{ProductID: p1, Quantity: 1}, {ProductID: p1, Quantity: -5}},
			},
			validationField: "items[1].quantity",
		},
		{
			name: "invalid required zone",
			input: fulfillment.FindWarehousesForOrderInput{
				Items: []fulfillment.ItemNeed{{ProductID: p1, Quantity: 1, TemperatureZone: ptrZone(zonemodel.TemperatureZone("warm"))}},
			},
			validationField: "items[0].required_zone",
		},
		{
			name: "required zone does not match product",
			input: fulfillment.FindWarehousesForOrderInput{
				Items: []fulfillment.ItemNeed{{ProductID: p2, Quantity: 1, TemperatureZone: ptrZone(frozen)}},
			},
			validationField: "items[0].required_zone",
		},
		{
			name: "location out of range",
			input: fulfillment.FindWarehousesForOrderInput{
				Items:    []fulfillment.ItemNeed{{ProductID: p1, Quantity: 1}},
				Location: &fulfillment.Location{Lat: 0, Lon: 200},
			},
			validationField: "buyer_lat",
		},
		{
			name: "product not found",
			input: fulfillment.FindWarehousesForOrderInput{
				Items: []fulfillment.ItemNeed{{ProductID: uuid.New(), Quantity: 1}},
			},
			expectErr: service.ErrProductNotFound,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newEnv(t, products, candidateTable{})

			plan, err := env.svc.FindWarehousesForOrder(context.Background(), tc.input)

			require.Error(t, err)
			assert.Nil(t, plan)

			if tc.expectErr != nil {
				require.ErrorIs(t, err, tc.expectErr)
			}

			if tc.validationField != "" {
				requireValidationError(t, err, tc.validationField)
			}
		})
	}
}
