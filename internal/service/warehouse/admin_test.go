package warehouse_test

import (
	"errors"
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

// testWarehouseStranger — WAREHOUSE-пользователь другой компании: к чужому складу доступа нет.
var testWarehouseStranger = auth.User{
	ID:        uuid.New(),
	CompanyID: uuid.New(),
	Role:      auth.RoleWarehouse,
}

// expectManageAccess регистрирует вызовы authorizeManage и сообщает, пройдёт ли проверка прав.
func expectManageAccess(repo *mocks.Repository, user auth.User, w *warehousemodel.Warehouse) bool {
	repo.On("GetWarehouseByID", mock.Anything, w.ID).Return(w, nil).Once()

	return auth.CanManageWarehouse(user, w.CompanyID)
}

// --- AddZone ---

func Test_Service_AddZone(t *testing.T) {
	w := testWarehouse(testWarehouseOwner)

	validInput := warehouseservice.CreateZoneInput{
		TemperatureZone: zonemodel.TemperatureZoneChilled,
		TemperatureMin:  0,
		TemperatureMax:  7,
		TotalCapacity:   1000,
	}

	type mockSetup struct {
		user      auth.User
		userInCtx bool
		getErr    error
		created   *zonemodel.Zone
		createErr error
	}

	cases := []struct {
		name            string
		input           warehouseservice.CreateZoneInput
		mockSetup       mockSetup
		expectErr       error
		validationField string
	}{
		{
			name:      "success — company owner",
			input:     validInput,
			mockSetup: mockSetup{user: testWarehouseOwner, userInCtx: true, created: testZonePtr(w.ID, zonemodel.TemperatureZoneChilled, 1000, 0)},
		},
		{
			name:      "success — any WAREHOUSE user of the owning company",
			input:     validInput,
			mockSetup: mockSetup{user: auth.User{ID: uuid.New(), CompanyID: w.CompanyID, Role: auth.RoleWarehouse}, userInCtx: true, created: testZonePtr(w.ID, zonemodel.TemperatureZoneChilled, 1000, 0)},
		},
		{
			name:      "success — admin",
			input:     validInput,
			mockSetup: mockSetup{user: testAdmin, userInCtx: true, created: testZonePtr(w.ID, zonemodel.TemperatureZoneChilled, 1000, 0)},
		},
		{
			name:  "forbidden — WAREHOUSE user of another company",
			input: validInput,
			mockSetup: mockSetup{
				user:      testWarehouseStranger,
				userInCtx: true,
			},
			expectErr: service.ErrForbidden,
		},
		{
			name:  "forbidden — WAREHOUSE user without company",
			input: validInput,
			mockSetup: mockSetup{
				user:      auth.User{ID: uuid.New(), Role: auth.RoleWarehouse},
				userInCtx: true,
			},
			expectErr: service.ErrForbidden,
		},
		{
			name:  "forbidden — seller of the owning company",
			input: validInput,
			mockSetup: mockSetup{
				user:      auth.User{ID: uuid.New(), CompanyID: w.CompanyID, Role: auth.RoleSeller},
				userInCtx: true,
			},
			expectErr: service.ErrForbidden,
		},
		{
			name:  "forbidden — no user in context",
			input: validInput,
			mockSetup: mockSetup{
				userInCtx: false,
			},
			expectErr: service.ErrForbidden,
		},
		{
			name:      "warehouse not found",
			input:     validInput,
			mockSetup: mockSetup{user: testWarehouseOwner, userInCtx: true, getErr: warehousemodel.ErrWarehouseNotFound},
			expectErr: service.ErrWarehouseNotFound,
		},
		{
			name:      "zone already exists",
			input:     validInput,
			mockSetup: mockSetup{user: testWarehouseOwner, userInCtx: true, createErr: zonemodel.ErrZoneAlreadyExists},
			expectErr: service.ErrZoneAlreadyExists,
		},
		{
			name: "validation — temperature_min greater than temperature_max",
			input: warehouseservice.CreateZoneInput{
				TemperatureZone: zonemodel.TemperatureZoneChilled,
				TemperatureMin:  7,
				TemperatureMax:  0,
				TotalCapacity:   1000,
			},
			mockSetup:       mockSetup{user: testWarehouseOwner, userInCtx: true},
			validationField: "temperature_min",
		},
		{
			name: "validation — total capacity must be positive",
			input: warehouseservice.CreateZoneInput{
				TemperatureZone: zonemodel.TemperatureZoneChilled,
				TemperatureMin:  0,
				TemperatureMax:  7,
				TotalCapacity:   0,
			},
			mockSetup:       mockSetup{user: testWarehouseOwner, userInCtx: true},
			validationField: "total_capacity",
		},
		{
			name: "validation — humidity_min greater than humidity_max",
			input: warehouseservice.CreateZoneInput{
				TemperatureZone: zonemodel.TemperatureZoneChilled,
				TemperatureMin:  0,
				TemperatureMax:  7,
				HumidityMin:     floatPtr(90),
				HumidityMax:     floatPtr(80),
				TotalCapacity:   1000,
			},
			mockSetup:       mockSetup{user: testWarehouseOwner, userInCtx: true},
			validationField: "humidity_min",
		},
		{
			name: "validation — invalid temperature zone",
			input: warehouseservice.CreateZoneInput{
				TemperatureZone: zonemodel.TemperatureZone("warm"),
				TemperatureMin:  0,
				TemperatureMax:  7,
				TotalCapacity:   1000,
			},
			mockSetup:       mockSetup{user: testWarehouseOwner, userInCtx: true},
			validationField: "temperature_zone",
		},
		{
			name:      "create zone unexpected error",
			input:     validInput,
			mockSetup: mockSetup{user: testWarehouseOwner, userInCtx: true, createErr: errors.New("db connection lost")},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mockRepo := mocks.NewRepository(t)

			authorized := false
			if tc.mockSetup.userInCtx {
				mockRepo.On("GetWarehouseByID", mock.Anything, w.ID).Return(w, tc.mockSetup.getErr).Once()

				if tc.mockSetup.getErr == nil {
					authorized = auth.CanManageWarehouse(tc.mockSetup.user, w.CompanyID)
				}
			}

			// Валидация модели проходит после проверки прав; CreateZone вызывается только при валидном вводе.
			_, inputErr := zonemodel.NewZone(w.ID, tc.input.TemperatureZone, tc.input.TemperatureMin, tc.input.TemperatureMax,
				tc.input.HumidityMin, tc.input.HumidityMax, tc.input.TotalCapacity)
			if authorized && inputErr == nil {
				mockRepo.On("CreateZone", mock.Anything, mock.AnythingOfType("zone.Zone")).
					Return(tc.mockSetup.created, tc.mockSetup.createErr).
					Once()
			}

			svc := warehouseservice.NewService(mockRepo)

			ctx := testNoUserCtx
			if tc.mockSetup.userInCtx {
				ctx = ctxWithUser(tc.mockSetup.user)
			}

			result, err := svc.AddZone(ctx, w.ID, tc.input)

			switch {
			case tc.expectErr != nil:
				require.ErrorIs(t, err, tc.expectErr)
				assert.Nil(t, result)
			case tc.validationField != "":
				requireValidationError(t, err, tc.validationField)
				assert.Nil(t, result)
			case tc.mockSetup.createErr != nil:
				require.Error(t, err)
				assert.Nil(t, result)
			default:
				require.NoError(t, err)
				assert.Equal(t, tc.mockSetup.created.ID, result.ID)
				assert.Equal(t, w.ID, result.WarehouseID)
				assert.Equal(t, zonemodel.TemperatureZoneChilled, result.TemperatureZone)
				assert.True(t, result.IsActive)
			}
		})
	}
}

func floatPtr(v float64) *float64 {
	return &v
}

// --- AddCategoryAcceptance ---

func Test_Service_AddCategoryAcceptance(t *testing.T) {
	w := testWarehouse(testWarehouseOwner)
	chilled := testZone(w.ID, zonemodel.TemperatureZoneChilled, 1000, 0)
	categoryID := uuid.New()

	validInput := warehouseservice.CreateAcceptanceInput{
		ZoneID:          chilled.ID,
		CategoryID:      categoryID,
		TemperatureZone: zonemodel.TemperatureZoneChilled,
	}

	createdAcceptance := func() *acceptancemodel.Acceptance {
		return &acceptancemodel.Acceptance{
			ID:              uuid.New(),
			WarehouseID:     w.ID,
			ZoneID:          chilled.ID,
			CategoryID:      categoryID,
			TemperatureZone: zonemodel.TemperatureZoneChilled,
		}
	}

	type mockSetup struct {
		user       auth.User
		userInCtx  bool
		zone       *zonemodel.Zone
		getZoneErr error
		created    *acceptancemodel.Acceptance
		createErr  error
	}

	cases := []struct {
		name            string
		input           warehouseservice.CreateAcceptanceInput
		mockSetup       mockSetup
		expectErr       error
		validationField string
	}{
		{
			name:      "success — company owner",
			input:     validInput,
			mockSetup: mockSetup{user: testWarehouseOwner, userInCtx: true, zone: &chilled, created: createdAcceptance()},
		},
		{
			name:      "success — admin",
			input:     validInput,
			mockSetup: mockSetup{user: testAdmin, userInCtx: true, zone: &chilled, created: createdAcceptance()},
		},
		{
			name:  "forbidden — WAREHOUSE user of another company",
			input: validInput,
			mockSetup: mockSetup{
				user:      testWarehouseStranger,
				userInCtx: true,
			},
			expectErr: service.ErrForbidden,
		},
		{
			name:  "forbidden — seller of the owning company",
			input: validInput,
			mockSetup: mockSetup{
				user:      auth.User{ID: uuid.New(), CompanyID: w.CompanyID, Role: auth.RoleSeller},
				userInCtx: true,
			},
			expectErr: service.ErrForbidden,
		},
		{
			name:  "forbidden — no user in context",
			input: validInput,
			mockSetup: mockSetup{
				userInCtx: false,
			},
			expectErr: service.ErrForbidden,
		},
		{
			name:      "zone not found",
			input:     validInput,
			mockSetup: mockSetup{user: testWarehouseOwner, userInCtx: true, getZoneErr: zonemodel.ErrZoneNotFound},
			expectErr: service.ErrZoneNotFound,
		},
		{
			name:  "zone of another warehouse is reported as not found",
			input: validInput,
			mockSetup: mockSetup{
				user:      testWarehouseOwner,
				userInCtx: true,
				zone: func() *zonemodel.Zone {
					z := testZone(uuid.New(), zonemodel.TemperatureZoneChilled, 1000, 0)
					return &z
				}(),
			},
			expectErr: service.ErrZoneNotFound,
		},
		{
			name: "validation — temperature_zone does not match the zone",
			input: warehouseservice.CreateAcceptanceInput{
				ZoneID:          chilled.ID,
				CategoryID:      categoryID,
				TemperatureZone: zonemodel.TemperatureZoneFrozen,
			},
			mockSetup:       mockSetup{user: testWarehouseOwner, userInCtx: true, zone: &chilled},
			validationField: "temperature_zone",
		},
		{
			name:      "acceptance already exists",
			input:     validInput,
			mockSetup: mockSetup{user: testWarehouseOwner, userInCtx: true, zone: &chilled, createErr: acceptancemodel.ErrAcceptanceAlreadyExists},
			expectErr: service.ErrAcceptanceAlreadyExists,
		},
		{
			name:      "create acceptance unexpected error",
			input:     validInput,
			mockSetup: mockSetup{user: testWarehouseOwner, userInCtx: true, zone: &chilled, createErr: errors.New("db connection lost")},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mockRepo := mocks.NewRepository(t)

			zoneMatches := tc.mockSetup.zone != nil && tc.mockSetup.zone.WarehouseID == w.ID &&
				tc.mockSetup.zone.TemperatureZone == tc.input.TemperatureZone

			if tc.mockSetup.userInCtx {
				authorized := expectManageAccess(mockRepo, tc.mockSetup.user, w)

				if authorized {
					mockRepo.On("GetZoneByID", mock.Anything, tc.input.ZoneID).Return(tc.mockSetup.zone, tc.mockSetup.getZoneErr).Once()

					if zoneMatches {
						mockRepo.On("CreateAcceptance", mock.Anything, mock.AnythingOfType("acceptance.Acceptance")).
							Return(tc.mockSetup.created, tc.mockSetup.createErr).
							Once()
					}
				}
			}

			svc := warehouseservice.NewService(mockRepo)

			ctx := testNoUserCtx
			if tc.mockSetup.userInCtx {
				ctx = ctxWithUser(tc.mockSetup.user)
			}

			result, err := svc.AddCategoryAcceptance(ctx, w.ID, tc.input)

			switch {
			case tc.expectErr != nil:
				require.ErrorIs(t, err, tc.expectErr)
				assert.Nil(t, result)
			case tc.validationField != "":
				requireValidationError(t, err, tc.validationField)
				assert.Nil(t, result)
			case tc.mockSetup.createErr != nil:
				require.Error(t, err)
				assert.Nil(t, result)
			default:
				require.NoError(t, err)
				assert.Equal(t, tc.mockSetup.created.ID, result.ID)
				assert.Equal(t, w.ID, result.WarehouseID)
				assert.Equal(t, chilled.ID, result.ZoneID)
				assert.Equal(t, categoryID, result.CategoryID)
			}
		})
	}
}

// --- CreateSlot ---

func Test_Service_CreateSlot(t *testing.T) {
	w := testWarehouse(testWarehouseOwner)
	chilled := testZone(w.ID, zonemodel.TemperatureZoneChilled, 1000, 0)

	start := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)

	validInput := warehouseservice.CreateSlotInput{
		StartTime:   start,
		EndTime:     end,
		MaxCapacity: 500,
	}

	type mockSetup struct {
		user       auth.User
		userInCtx  bool
		zone       *zonemodel.Zone
		getZoneErr error
		created    *slotmodel.Slot
		createErr  error
	}

	cases := []struct {
		name            string
		input           warehouseservice.CreateSlotInput
		mockSetup       mockSetup
		expectErr       error
		validationField string
	}{
		{
			name:      "success — slot for the whole warehouse",
			input:     validInput,
			mockSetup: mockSetup{user: testWarehouseOwner, userInCtx: true, created: &slotmodel.Slot{ID: uuid.New(), WarehouseID: w.ID}},
		},
		{
			name: "success — slot bound to a zone of the warehouse",
			input: warehouseservice.CreateSlotInput{
				ZoneID:      &chilled.ID,
				StartTime:   start,
				EndTime:     end,
				MaxCapacity: 500,
			},
			mockSetup: mockSetup{
				user:      testWarehouseOwner,
				userInCtx: true,
				zone:      &chilled,
				created:   &slotmodel.Slot{ID: uuid.New(), WarehouseID: w.ID, ZoneID: &chilled.ID},
			},
		},
		{
			name:  "success — any WAREHOUSE user of the owning company",
			input: validInput,
			mockSetup: mockSetup{
				user:      auth.User{ID: uuid.New(), CompanyID: w.CompanyID, Role: auth.RoleWarehouse},
				userInCtx: true,
				created:   &slotmodel.Slot{ID: uuid.New(), WarehouseID: w.ID},
			},
		},
		{
			name: "zone of another warehouse is reported as not found",
			input: func() warehouseservice.CreateSlotInput {
				otherZoneID := uuid.New()

				return warehouseservice.CreateSlotInput{ZoneID: &otherZoneID, StartTime: start, EndTime: end, MaxCapacity: 500}
			}(),
			mockSetup: mockSetup{
				user:      testWarehouseOwner,
				userInCtx: true,
				zone: func() *zonemodel.Zone {
					z := testZone(uuid.New(), zonemodel.TemperatureZoneChilled, 1000, 0)
					return &z
				}(),
			},
			expectErr: service.ErrZoneNotFound,
		},
		{
			name: "validation — end_time before start_time",
			input: warehouseservice.CreateSlotInput{
				StartTime:   end,
				EndTime:     start,
				MaxCapacity: 500,
			},
			mockSetup:       mockSetup{user: testWarehouseOwner, userInCtx: true},
			validationField: "end_time",
		},
		{
			name: "validation — max_capacity must be positive",
			input: warehouseservice.CreateSlotInput{
				StartTime:   start,
				EndTime:     end,
				MaxCapacity: 0,
			},
			mockSetup:       mockSetup{user: testWarehouseOwner, userInCtx: true},
			validationField: "max_capacity",
		},
		{
			name:  "forbidden — WAREHOUSE user of another company",
			input: validInput,
			mockSetup: mockSetup{
				user:      testWarehouseStranger,
				userInCtx: true,
			},
			expectErr: service.ErrForbidden,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mockRepo := mocks.NewRepository(t)

			if tc.mockSetup.userInCtx {
				authorized := expectManageAccess(mockRepo, tc.mockSetup.user, w)

				if authorized {
					zoneOK := true
					if tc.input.ZoneID != nil {
						mockRepo.On("GetZoneByID", mock.Anything, *tc.input.ZoneID).Return(tc.mockSetup.zone, tc.mockSetup.getZoneErr).Once()
						zoneOK = tc.mockSetup.zone != nil && tc.mockSetup.zone.WarehouseID == w.ID
					}

					_, inputErr := slotmodel.NewSlot(w.ID, tc.input.ZoneID, tc.input.StartTime, tc.input.EndTime, tc.input.MaxCapacity)
					if zoneOK && inputErr == nil {
						mockRepo.On("CreateSlot", mock.Anything, mock.AnythingOfType("slot.Slot")).
							Return(tc.mockSetup.created, tc.mockSetup.createErr).
							Once()
					}
				}
			}

			svc := warehouseservice.NewService(mockRepo)

			ctx := testNoUserCtx
			if tc.mockSetup.userInCtx {
				ctx = ctxWithUser(tc.mockSetup.user)
			}

			result, err := svc.CreateSlot(ctx, w.ID, tc.input)

			switch {
			case tc.expectErr != nil:
				require.ErrorIs(t, err, tc.expectErr)
				assert.Nil(t, result)
			case tc.validationField != "":
				requireValidationError(t, err, tc.validationField)
				assert.Nil(t, result)
			case tc.mockSetup.createErr != nil:
				require.Error(t, err)
				assert.Nil(t, result)
			default:
				require.NoError(t, err)
				assert.Equal(t, tc.mockSetup.created.ID, result.ID)
				assert.Equal(t, w.ID, result.WarehouseID)
			}
		})
	}
}

func testZonePtr(warehouseID uuid.UUID, zone zonemodel.TemperatureZone, total, used float64) *zonemodel.Zone {
	z := testZone(warehouseID, zone, total, used)

	return &z
}
