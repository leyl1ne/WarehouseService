package warehouse_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	acceptancemodel "github.com/leyl1ne/WarehouseService/internal/model/acceptance"
	"github.com/leyl1ne/WarehouseService/internal/model/auth"
	slotmodel "github.com/leyl1ne/WarehouseService/internal/model/slot"
	warehousemodel "github.com/leyl1ne/WarehouseService/internal/model/warehouse"
	zonemodel "github.com/leyl1ne/WarehouseService/internal/model/zone"
	"github.com/leyl1ne/WarehouseService/internal/service"
	warehouseservice "github.com/leyl1ne/WarehouseService/internal/service/warehouse"
	"github.com/leyl1ne/WarehouseService/internal/service/warehouse/mocks"
)

var (
	testAdmin = auth.User{
		ID:        uuid.New(),
		CompanyID: uuid.New(),
		Role:      auth.RoleAdmin,
	}
	testWarehouseOwner = auth.User{
		ID:        uuid.New(),
		CompanyID: uuid.New(),
		Role:      auth.RoleWarehouse,
	}
	testSeller = auth.User{
		ID:        uuid.New(),
		CompanyID: uuid.New(),
		Role:      auth.RoleSeller,
	}
	testNoUserCtx = context.Background()
)

func ctxWithUser(u auth.User) context.Context {
	return auth.ContextWithUser(context.Background(), u)
}

func testWarehouse(owner auth.User) *warehousemodel.Warehouse {
	now := time.Now()

	return &warehousemodel.Warehouse{
		ID:        uuid.New(),
		CompanyID: owner.CompanyID,
		Name:      "ColdHub Moscow",
		Address:   "Lenina 1",
		City:      "Moscow",
		IsActive:  true,
		CreatedAt: now,
		UpdatedAt: now,
	}
}

func testZone(warehouseID uuid.UUID, zone zonemodel.TemperatureZone, total, used float64) zonemodel.Zone {
	now := time.Now()
	humidity := 85.0

	return zonemodel.Zone{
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
		CreatedAt:       now,
		UpdatedAt:       now,
	}
}

func testSlot(warehouseID uuid.UUID, max, booked float64) slotmodel.Slot {
	return slotmodel.Slot{
		ID:             uuid.New(),
		WarehouseID:    warehouseID,
		StartTime:      time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC),
		EndTime:        time.Date(2026, 12, 25, 11, 0, 0, 0, time.UTC),
		MaxCapacity:    max,
		BookedCapacity: booked,
		IsActive:       true,
	}
}

func requireValidationError(t *testing.T, err error, field string) {
	t.Helper()

	var ve service.ValidationError

	require.ErrorAs(t, err, &ve)
	require.Contains(t, ve.Fields, field)
}

// --- CreateWarehouse ---

func Test_Service_CreateWarehouse(t *testing.T) {
	type mockSetup struct {
		user               auth.User
		userInCtx          bool
		createWarehouse    *warehousemodel.Warehouse
		createWarehouseErr error
	}

	cases := []struct {
		name            string
		mockSetup       mockSetup
		expectErr       error
		validationField string
	}{
		{
			name: "success — WAREHOUSE user of the company",
			mockSetup: mockSetup{
				user:      testWarehouseOwner,
				userInCtx: true,
				createWarehouse: &warehousemodel.Warehouse{
					ID:        uuid.New(),
					CompanyID: testWarehouseOwner.CompanyID,
					Name:      "ColdHub",
					IsActive:  true,
				},
			},
		},
		{
			name: "success — admin",
			mockSetup: mockSetup{
				user:      testAdmin,
				userInCtx: true,
				createWarehouse: &warehousemodel.Warehouse{
					ID:        uuid.New(),
					CompanyID: testAdmin.CompanyID,
					Name:      "ColdHub",
					IsActive:  true,
				},
			},
		},
		{
			name: "forbidden — seller",
			mockSetup: mockSetup{
				user:      testSeller,
				userInCtx: true,
			},
			expectErr: service.ErrForbidden,
		},
		{
			name: "forbidden — no user in context",
			mockSetup: mockSetup{
				userInCtx: false,
			},
			expectErr: service.ErrForbidden,
		},
		{
			name: "validation — admin without company",
			mockSetup: mockSetup{
				user:      auth.User{ID: uuid.New(), Role: auth.RoleAdmin},
				userInCtx: true,
			},
			validationField: "company_id",
		},
		{
			name: "create warehouse unexpected error",
			mockSetup: mockSetup{
				user:               testWarehouseOwner,
				userInCtx:          true,
				createWarehouseErr: errors.New("db connection lost"),
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mockRepo := mocks.NewRepository(t)

			if tc.mockSetup.userInCtx && auth.CanCreateWarehouse(tc.mockSetup.user) && tc.mockSetup.user.CompanyID != uuid.Nil {
				mockRepo.On("CreateWarehouse", mock.Anything, mock.Anything).
					Return(tc.mockSetup.createWarehouse, tc.mockSetup.createWarehouseErr).
					Once()
			}

			svc := warehouseservice.NewService(mockRepo)

			ctx := testNoUserCtx
			if tc.mockSetup.userInCtx {
				ctx = ctxWithUser(tc.mockSetup.user)
			}

			result, err := svc.CreateWarehouse(ctx, warehouseservice.CreateWarehouseInput{
				Name:    "ColdHub",
				Address: "Lenina 1",
				City:    "Moscow",
			})

			switch {
			case tc.expectErr != nil:
				require.ErrorIs(t, err, tc.expectErr)
				assert.Nil(t, result)
			case tc.validationField != "":
				requireValidationError(t, err, tc.validationField)
				assert.Nil(t, result)
			case tc.mockSetup.createWarehouseErr != nil:
				require.Error(t, err)
				assert.Nil(t, result)
			default:
				require.NoError(t, err)
				assert.Equal(t, tc.mockSetup.createWarehouse.ID, result.ID)
				assert.Equal(t, tc.mockSetup.user.CompanyID, result.CompanyID)
				assert.True(t, result.IsActive)
			}
		})
	}
}

// --- GetWarehouseByID ---

func Test_Service_GetWarehouseByID(t *testing.T) {
	w := testWarehouse(testWarehouseOwner)

	cases := []struct {
		name      string
		warehouse *warehousemodel.Warehouse
		getErr    error
		expectErr error
	}{
		{name: "success", warehouse: w},
		{name: "not found", getErr: warehousemodel.ErrWarehouseNotFound, expectErr: service.ErrWarehouseNotFound},
		{name: "unexpected error", getErr: errors.New("db connection lost")},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mockRepo := mocks.NewRepository(t)
			mockRepo.On("GetWarehouseByID", mock.Anything, w.ID).Return(tc.warehouse, tc.getErr).Once()

			result, err := warehouseservice.NewService(mockRepo).GetWarehouseByID(context.Background(), w.ID)

			switch {
			case tc.expectErr != nil:
				require.ErrorIs(t, err, tc.expectErr)
				assert.Nil(t, result)
			case tc.getErr != nil:
				require.Error(t, err)
				assert.Nil(t, result)
			default:
				require.NoError(t, err)
				assert.Equal(t, w.ID, result.ID)
				assert.Equal(t, w.CompanyID, result.CompanyID)
				assert.Equal(t, "ColdHub Moscow", result.Name)
				assert.Equal(t, "Moscow", result.City)
			}
		})
	}
}

// --- GetWarehouseDetail ---

func Test_Service_GetWarehouseDetail(t *testing.T) {
	w := testWarehouse(testWarehouseOwner)
	chilled := testZone(w.ID, zonemodel.TemperatureZoneChilled, 1000, 250)
	frozen := testZone(w.ID, zonemodel.TemperatureZoneFrozen, 500, 100)
	categoryID := uuid.New()

	acceptance := acceptancemodel.Acceptance{
		ID:              uuid.New(),
		WarehouseID:     w.ID,
		ZoneID:          chilled.ID,
		CategoryID:      categoryID,
		TemperatureZone: zonemodel.TemperatureZoneChilled,
		CreatedAt:       time.Now(),
	}

	t.Run("success", func(t *testing.T) {
		mockRepo := mocks.NewRepository(t)
		mockRepo.On("GetWarehouseByID", mock.Anything, w.ID).Return(w, nil).Once()
		mockRepo.On("ListZonesByWarehouse", mock.Anything, w.ID).Return([]zonemodel.Zone{chilled, frozen}, nil).Once()
		mockRepo.On("ListAcceptancesByWarehouse", mock.Anything, w.ID).Return([]acceptancemodel.Acceptance{acceptance}, nil).Once()

		detail, err := warehouseservice.NewService(mockRepo).GetWarehouseDetail(context.Background(), w.ID)

		require.NoError(t, err)
		assert.Equal(t, w.ID, detail.Warehouse.ID)

		require.Len(t, detail.Zones, 2)
		assert.Equal(t, chilled.ID, detail.Zones[0].ID)
		assert.Equal(t, zonemodel.TemperatureZoneChilled, detail.Zones[0].TemperatureZone)
		assert.Equal(t, 1000.0, detail.Zones[0].TotalCapacity)
		assert.Equal(t, 250.0, detail.Zones[0].UsedCapacity)
		assert.Equal(t, 750.0, detail.Zones[0].FreeCapacity)
		require.NotNil(t, detail.Zones[0].HumidityMin)
		assert.Equal(t, 85.0, *detail.Zones[0].HumidityMin)

		require.Len(t, detail.Acceptances, 1)
		assert.Equal(t, categoryID, detail.Acceptances[0].CategoryID)
		assert.Equal(t, chilled.ID, detail.Acceptances[0].ZoneID)
	})

	t.Run("not found", func(t *testing.T) {
		mockRepo := mocks.NewRepository(t)
		mockRepo.On("GetWarehouseByID", mock.Anything, w.ID).Return(nil, warehousemodel.ErrWarehouseNotFound).Once()

		detail, err := warehouseservice.NewService(mockRepo).GetWarehouseDetail(context.Background(), w.ID)

		require.ErrorIs(t, err, service.ErrWarehouseNotFound)
		assert.Nil(t, detail)
	})

	t.Run("list zones fails", func(t *testing.T) {
		mockRepo := mocks.NewRepository(t)
		mockRepo.On("GetWarehouseByID", mock.Anything, w.ID).Return(w, nil).Once()
		mockRepo.On("ListZonesByWarehouse", mock.Anything, w.ID).Return(nil, errors.New("db connection lost")).Once()

		detail, err := warehouseservice.NewService(mockRepo).GetWarehouseDetail(context.Background(), w.ID)

		require.Error(t, err)
		assert.Nil(t, detail)
	})
}

// --- GetWarehouseCapacity ---

func Test_Service_GetWarehouseCapacity(t *testing.T) {
	w := testWarehouse(testWarehouseOwner)

	t.Run("success — totals are summed over zones", func(t *testing.T) {
		mockRepo := mocks.NewRepository(t)
		mockRepo.On("GetWarehouseByID", mock.Anything, w.ID).Return(w, nil).Once()
		mockRepo.On("ListZonesByWarehouse", mock.Anything, w.ID).
			Return([]zonemodel.Zone{
				testZone(w.ID, zonemodel.TemperatureZoneChilled, 1000, 250),
				testZone(w.ID, zonemodel.TemperatureZoneFrozen, 500, 100),
			}, nil).
			Once()

		capacity, err := warehouseservice.NewService(mockRepo).GetWarehouseCapacity(context.Background(), w.ID)

		require.NoError(t, err)
		assert.Equal(t, w.ID, capacity.WarehouseID)
		assert.Equal(t, 1500.0, capacity.TotalCapacity)
		assert.Equal(t, 350.0, capacity.UsedCapacity)
		assert.Equal(t, 1150.0, capacity.FreeCapacity)

		require.Len(t, capacity.Zones, 2)
		assert.Equal(t, zonemodel.TemperatureZoneChilled, capacity.Zones[0].TemperatureZone)
		assert.Equal(t, 750.0, capacity.Zones[0].Free)
		assert.Equal(t, zonemodel.TemperatureZoneFrozen, capacity.Zones[1].TemperatureZone)
		assert.Equal(t, 400.0, capacity.Zones[1].Free)
	})

	t.Run("success — warehouse without zones", func(t *testing.T) {
		mockRepo := mocks.NewRepository(t)
		mockRepo.On("GetWarehouseByID", mock.Anything, w.ID).Return(w, nil).Once()
		mockRepo.On("ListZonesByWarehouse", mock.Anything, w.ID).Return([]zonemodel.Zone{}, nil).Once()

		capacity, err := warehouseservice.NewService(mockRepo).GetWarehouseCapacity(context.Background(), w.ID)

		require.NoError(t, err)
		assert.Equal(t, 0.0, capacity.TotalCapacity)
		assert.Empty(t, capacity.Zones)
	})

	t.Run("not found", func(t *testing.T) {
		mockRepo := mocks.NewRepository(t)
		mockRepo.On("GetWarehouseByID", mock.Anything, w.ID).Return(nil, warehousemodel.ErrWarehouseNotFound).Once()

		capacity, err := warehouseservice.NewService(mockRepo).GetWarehouseCapacity(context.Background(), w.ID)

		require.ErrorIs(t, err, service.ErrWarehouseNotFound)
		assert.Nil(t, capacity)
	})
}

// --- ListWarehouseSlots ---

func Test_Service_ListWarehouseSlots(t *testing.T) {
	w := testWarehouse(testWarehouseOwner)
	from := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

	t.Run("success", func(t *testing.T) {
		mockRepo := mocks.NewRepository(t)
		mockRepo.On("GetWarehouseByID", mock.Anything, w.ID).Return(w, nil).Once()
		// Окно — [from; from + days).
		mockRepo.On("ListSlots", mock.Anything, w.ID, from, from.AddDate(0, 0, 14)).
			Return([]slotmodel.Slot{testSlot(w.ID, 500, 120)}, nil).
			Once()

		result, err := warehouseservice.NewService(mockRepo).ListWarehouseSlots(context.Background(), w.ID, from, 14)

		require.NoError(t, err)
		require.Len(t, result.Slots, 1)
		assert.Equal(t, w.ID, result.Slots[0].WarehouseID)
		assert.Equal(t, 500.0, result.Slots[0].MaxCapacity)
		assert.Equal(t, 120.0, result.Slots[0].BookedCapacity)
		assert.Nil(t, result.Slots[0].ZoneID)
	})

	t.Run("not found", func(t *testing.T) {
		mockRepo := mocks.NewRepository(t)
		mockRepo.On("GetWarehouseByID", mock.Anything, w.ID).Return(nil, warehousemodel.ErrWarehouseNotFound).Once()

		result, err := warehouseservice.NewService(mockRepo).ListWarehouseSlots(context.Background(), w.ID, from, 14)

		require.ErrorIs(t, err, service.ErrWarehouseNotFound)
		assert.Nil(t, result)
	})

	for _, days := range []int{0, 91} {
		t.Run(fmt.Sprintf("validation — days=%d is out of range", days), func(t *testing.T) {
			mockRepo := mocks.NewRepository(t)

			result, err := warehouseservice.NewService(mockRepo).ListWarehouseSlots(context.Background(), w.ID, from, days)

			requireValidationError(t, err, "days")
			assert.Nil(t, result)
		})
	}
}
