package intake_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/leyl1ne/WarehouseService/internal/model/auth"
	intakemodel "github.com/leyl1ne/WarehouseService/internal/model/intake"
	warehousemodel "github.com/leyl1ne/WarehouseService/internal/model/warehouse"
	zonemodel "github.com/leyl1ne/WarehouseService/internal/model/zone"
	"github.com/leyl1ne/WarehouseService/internal/service"
	fulfillmentservice "github.com/leyl1ne/WarehouseService/internal/service/fulfillment"
	intakeservice "github.com/leyl1ne/WarehouseService/internal/service/intake"
	"github.com/leyl1ne/WarehouseService/internal/service/intake/mocks"
)

var (
	sellerCompanyID = uuid.New()

	testAdmin = auth.User{
		ID:   uuid.New(),
		Role: auth.RoleAdmin,
	}
	testSeller = auth.User{
		ID:        uuid.New(),
		CompanyID: sellerCompanyID,
		Role:      auth.RoleSeller,
	}
	testOtherSeller = auth.User{
		ID:        uuid.New(),
		CompanyID: uuid.New(),
		Role:      auth.RoleSeller,
	}
	testBuyer = auth.User{
		ID:        uuid.New(),
		CompanyID: uuid.New(),
		Role:      auth.RoleBuyer,
	}
	testNoUserCtx = context.Background()
)

func ctxWithUser(u auth.User) context.Context {
	return auth.ContextWithUser(context.Background(), u)
}

func requireValidationError(t *testing.T, err error, field string) {
	t.Helper()

	var ve service.ValidationError

	require.ErrorAs(t, err, &ve)
	require.Contains(t, ve.Fields, field)
}

func uuidPtr(id uuid.UUID) *uuid.UUID {
	return &id
}

func timePtr(t time.Time) *time.Time {
	return &t
}

func testRequest(status intakemodel.Status) *intakemodel.Request {
	now := time.Now()

	return &intakemodel.Request{
		ID:              uuid.New(),
		SellerCompanyID: sellerCompanyID,
		Status:          status,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
}

func testItem(requestID uuid.UUID, zone zonemodel.TemperatureZone, quantity float64, certificateID *uuid.UUID) intakemodel.Item {
	now := time.Now()

	return intakemodel.Item{
		ID:               uuid.New(),
		IntakeRequestID:  requestID,
		ProductID:        uuid.New(),
		CertificateID:    certificateID,
		ExpectedQuantity: quantity,
		TemperatureZone:  zone,
		CreatedAt:        now,
		UpdatedAt:        now,
	}
}

func testWarehouse(companyID uuid.UUID) *warehousemodel.Warehouse {
	now := time.Now()

	return &warehousemodel.Warehouse{
		ID:        uuid.New(),
		CompanyID: companyID,
		Name:      "ColdHub Moscow",
		Address:   "Lenina 1",
		City:      "Moscow",
		IsActive:  true,
		CreatedAt: now,
		UpdatedAt: now,
	}
}

// expectTransaction выполняет переданную сервисом функцию сразу, как настоящий коммит.
func expectTransaction(repo *mocks.Repository) {
	repo.On("WithTransaction", mock.Anything, mock.Anything).
		Return(func(_ context.Context, fn func(txCtx context.Context) error) error {
			return fn(context.Background())
		}).
		Once()
}

// expectWarehouseAccess — загрузка склада: доступ определяется компанией пользователя.
func expectWarehouseAccess(repo *mocks.Repository, w *warehousemodel.Warehouse) {
	repo.On("GetWarehouseByID", mock.Anything, w.ID).Return(w, nil).Once()
}

// --- CreateIntakeRequest ---

func Test_Service_CreateIntakeRequest(t *testing.T) {
	type mockSetup struct {
		user           auth.User
		userInCtx      bool
		created        *intakemodel.Request
		createErr      error
		createItemsErr error
	}

	validItem := intakeservice.CreateIntakeItemInput{
		ProductID:        uuid.New(),
		ExpectedQuantity: 100,
		TemperatureZone:  zonemodel.TemperatureZoneChilled,
	}

	cases := []struct {
		name            string
		items           []intakeservice.CreateIntakeItemInput
		mockSetup       mockSetup
		expectErr       error
		validationField string
	}{
		{
			name:  "success — seller",
			items: []intakeservice.CreateIntakeItemInput{validItem},
			mockSetup: mockSetup{
				user:      testSeller,
				userInCtx: true,
				created:   testRequest(intakemodel.StatusCreated),
			},
		},
		{
			name:  "success — admin of a company",
			items: []intakeservice.CreateIntakeItemInput{validItem},
			mockSetup: mockSetup{
				user:      auth.User{ID: uuid.New(), CompanyID: uuid.New(), Role: auth.RoleAdmin},
				userInCtx: true,
				created:   testRequest(intakemodel.StatusCreated),
			},
		},
		{
			name:  "forbidden — buyer",
			items: []intakeservice.CreateIntakeItemInput{validItem},
			mockSetup: mockSetup{
				user:      testBuyer,
				userInCtx: true,
			},
			expectErr: service.ErrForbidden,
		},
		{
			name:  "forbidden — no user in context",
			items: []intakeservice.CreateIntakeItemInput{validItem},
			mockSetup: mockSetup{
				userInCtx: false,
			},
			expectErr: service.ErrForbidden,
		},
		{
			name: "validation — empty items",
			mockSetup: mockSetup{
				user:      testSeller,
				userInCtx: true,
			},
			validationField: "items",
		},
		{
			name: "validation — quantity must be positive",
			items: []intakeservice.CreateIntakeItemInput{
				{ProductID: uuid.New(), ExpectedQuantity: 0, TemperatureZone: zonemodel.TemperatureZoneChilled},
			},
			mockSetup: mockSetup{
				user:      testSeller,
				userInCtx: true,
			},
			validationField: "items[0].expected_quantity",
		},
		{
			name: "validation — invalid temperature zone",
			items: []intakeservice.CreateIntakeItemInput{
				{ProductID: uuid.New(), ExpectedQuantity: 1, TemperatureZone: zonemodel.TemperatureZone("warm")},
			},
			mockSetup: mockSetup{
				user:      testSeller,
				userInCtx: true,
			},
			validationField: "items[0].temperature_zone",
		},
		{
			name: "validation — expiration before production",
			items: []intakeservice.CreateIntakeItemInput{
				{
					ProductID:        uuid.New(),
					ExpectedQuantity: 1,
					TemperatureZone:  zonemodel.TemperatureZoneChilled,
					ProductionDate:   timePtr(time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)),
					ExpirationDate:   timePtr(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)),
				},
			},
			mockSetup: mockSetup{
				user:      testSeller,
				userInCtx: true,
			},
			validationField: "items[0].expiration_date",
		},
		{
			name:  "validation — admin without company",
			items: []intakeservice.CreateIntakeItemInput{validItem},
			mockSetup: mockSetup{
				user:      testAdmin,
				userInCtx: true,
			},
			validationField: "company_id",
		},
		{
			name:  "create request unexpected error",
			items: []intakeservice.CreateIntakeItemInput{validItem},
			mockSetup: mockSetup{
				user:      testSeller,
				userInCtx: true,
				createErr: errors.New("db connection lost"),
			},
		},
		{
			name:  "create items unexpected error",
			items: []intakeservice.CreateIntakeItemInput{validItem},
			mockSetup: mockSetup{
				user:           testSeller,
				userInCtx:      true,
				created:        testRequest(intakemodel.StatusCreated),
				createItemsErr: errors.New("db connection lost"),
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mockRepo := mocks.NewRepository(t)
			mockFinder := mocks.NewFinder(t)
			mockCertificates := mocks.NewCertificateVerifier(t)

			// Репозиторий вызывается, только когда пройдены права и валидация ввода.
			itemsValid := true
			for _, in := range tc.items {
				_, err := intakemodel.NewItem(uuid.New(), in.ProductID, intakemodel.ItemParams{
					ExpectedQuantity: in.ExpectedQuantity,
					ProductionDate:   in.ProductionDate,
					ExpirationDate:   in.ExpirationDate,
					TemperatureZone:  in.TemperatureZone,
				})
				if err != nil {
					itemsValid = false
				}
			}

			reachesRepo := tc.mockSetup.userInCtx && auth.CanCreateIntakeRequest(tc.mockSetup.user) &&
				tc.mockSetup.user.CompanyID != uuid.Nil && len(tc.items) > 0 && itemsValid

			if reachesRepo {
				expectTransaction(mockRepo)

				mockRepo.On("CreateIntakeRequest", mock.Anything, mock.AnythingOfType("intake.Request")).
					Return(tc.mockSetup.created, tc.mockSetup.createErr).
					Once()

				if tc.mockSetup.createErr == nil {
					mockRepo.On("CreateIntakeItems", mock.Anything, mock.AnythingOfType("[]intake.Item")).
						Return(tc.mockSetup.createItemsErr).
						Once()
				}
			}

			svc := intakeservice.NewService(mockRepo, mockFinder, mockCertificates)

			ctx := testNoUserCtx
			if tc.mockSetup.userInCtx {
				ctx = ctxWithUser(tc.mockSetup.user)
			}

			result, err := svc.CreateIntakeRequest(ctx, intakeservice.CreateIntakeRequestInput{
				Items: tc.items,
			})

			switch {
			case tc.expectErr != nil:
				require.ErrorIs(t, err, tc.expectErr)
				assert.Nil(t, result)
			case tc.validationField != "":
				requireValidationError(t, err, tc.validationField)
				assert.Nil(t, result)
			case tc.mockSetup.createErr != nil || tc.mockSetup.createItemsErr != nil:
				require.Error(t, err)
				assert.Nil(t, result)
			default:
				require.NoError(t, err)
				assert.Equal(t, tc.mockSetup.created.ID, result.ID)
				assert.Equal(t, intakemodel.StatusCreated, result.Status)
				assert.Equal(t, tc.mockSetup.created.SellerCompanyID, result.SellerCompanyID)
				assert.Len(t, result.Items, len(tc.items))
			}
		})
	}
}

// --- ListIntakeRequests ---

func Test_Service_ListIntakeRequests(t *testing.T) {
	input := intakeservice.IntakeRequestFilter{}

	t.Run("seller sees only own requests", func(t *testing.T) {
		mockRepo := mocks.NewRepository(t)

		var gotFilter intakeservice.IntakeRequestFilter

		mockRepo.On("ListIntakeRequests", mock.Anything, mock.Anything, 1, 20).
			Run(func(args mock.Arguments) { gotFilter = args.Get(1).(intakeservice.IntakeRequestFilter) }).
			Return(&intakeservice.IntakeRequestListResult{Requests: []intakemodel.Request{*testRequest(intakemodel.StatusCreated)}, Total: 1}, nil).
			Once()

		result, err := newService(t, mockRepo).ListIntakeRequests(ctxWithUser(testSeller), input, 1, 20)

		require.NoError(t, err)
		require.NotNil(t, gotFilter.SellerCompanyID)
		assert.Equal(t, sellerCompanyID, *gotFilter.SellerCompanyID)
		assert.Nil(t, gotFilter.WarehouseIDs)
		assert.Equal(t, 1, result.Total)
	})

	t.Run("warehouse user sees requests of own warehouses", func(t *testing.T) {
		mockRepo := mocks.NewRepository(t)
		operator := warehouseUser()

		warehouseIDs := []uuid.UUID{uuid.New(), uuid.New()}
		mockRepo.On("ListWarehouseIDsByCompany", mock.Anything, operator.CompanyID).Return(warehouseIDs, nil).Once()

		var gotFilter intakeservice.IntakeRequestFilter

		mockRepo.On("ListIntakeRequests", mock.Anything, mock.Anything, 1, 20).
			Run(func(args mock.Arguments) { gotFilter = args.Get(1).(intakeservice.IntakeRequestFilter) }).
			Return(&intakeservice.IntakeRequestListResult{}, nil).
			Once()

		result, err := newService(t, mockRepo).ListIntakeRequests(ctxWithUser(operator), input, 1, 20)

		require.NoError(t, err)
		assert.Equal(t, warehouseIDs, gotFilter.WarehouseIDs)
		assert.Empty(t, result.Requests)
	})

	t.Run("warehouse user without warehouses gets an empty list without a query", func(t *testing.T) {
		mockRepo := mocks.NewRepository(t)
		operator := warehouseUser()

		mockRepo.On("ListWarehouseIDsByCompany", mock.Anything, operator.CompanyID).Return([]uuid.UUID{}, nil).Once()

		result, err := newService(t, mockRepo).ListIntakeRequests(ctxWithUser(operator), input, 1, 20)

		require.NoError(t, err)
		assert.NotNil(t, result.Requests)
		assert.Empty(t, result.Requests)
		assert.Equal(t, 0, result.Total)
	})

	t.Run("admin sees everything", func(t *testing.T) {
		mockRepo := mocks.NewRepository(t)
		mockRepo.On("ListIntakeRequests", mock.Anything, input, 1, 20).
			Return(&intakeservice.IntakeRequestListResult{}, nil).
			Once()

		result, err := newService(t, mockRepo).ListIntakeRequests(ctxWithUser(testAdmin), input, 1, 20)

		require.NoError(t, err)
		assert.Empty(t, result.Requests)
	})

	t.Run("warehouse user is forbidden for a warehouse without access", func(t *testing.T) {
		mockRepo := mocks.NewRepository(t)
		operator := warehouseUser()
		w := testWarehouse(uuid.New()) // чужой склад

		expectWarehouseAccess(mockRepo, w)

		result, err := newService(t, mockRepo).ListIntakeRequests(ctxWithUser(operator), intakeservice.IntakeRequestFilter{
			WarehouseID: uuidPtr(w.ID),
		}, 1, 20)

		require.ErrorIs(t, err, service.ErrForbidden)
		assert.Nil(t, result)
	})

	t.Run("forbidden — buyer", func(t *testing.T) {
		mockRepo := mocks.NewRepository(t)

		result, err := newService(t, mockRepo).ListIntakeRequests(ctxWithUser(testBuyer), input, 1, 20)

		require.ErrorIs(t, err, service.ErrForbidden)
		assert.Nil(t, result)
	})

	t.Run("forbidden — no user in context", func(t *testing.T) {
		mockRepo := mocks.NewRepository(t)

		result, err := newService(t, mockRepo).ListIntakeRequests(testNoUserCtx, input, 1, 20)

		require.ErrorIs(t, err, service.ErrForbidden)
		assert.Nil(t, result)
	})
}

// warehouseUser — WAREHOUSE-пользователь со своей компанией.
func warehouseUser() auth.User {
	return auth.User{
		ID:        uuid.New(),
		CompanyID: uuid.New(),
		Role:      auth.RoleWarehouse,
	}
}

func newService(t *testing.T, repo *mocks.Repository) *intakeservice.Service {
	t.Helper()

	return intakeservice.NewService(repo, mocks.NewFinder(t), mocks.NewCertificateVerifier(t))
}

// --- GetIntakeRequestByID ---

func Test_Service_GetIntakeRequestByID(t *testing.T) {
	setup := func(t *testing.T) (*mocks.Repository, *intakemodel.Request, *auth.User) {
		t.Helper()

		req := testRequest(intakemodel.StatusScheduled)
		w := testWarehouse(uuid.New())
		req.WarehouseID = uuidPtr(w.ID)

		operator := warehouseUser()
		operator.CompanyID = w.CompanyID

		mockRepo := mocks.NewRepository(t)
		mockRepo.On("GetIntakeRequestByID", mock.Anything, req.ID).Return(req, nil).Once()

		return mockRepo, req, &operator
	}

	t.Run("seller owner", func(t *testing.T) {
		mockRepo, req, _ := setup(t)
		mockRepo.On("ListIntakeItems", mock.Anything, req.ID).Return([]intakemodel.Item{testItem(req.ID, zonemodel.TemperatureZoneChilled, 100, nil)}, nil).Once()

		result, err := newService(t, mockRepo).GetIntakeRequestByID(ctxWithUser(testSeller), req.ID)

		require.NoError(t, err)
		assert.Equal(t, req.ID, result.ID)
		assert.Len(t, result.Items, 1)
	})

	t.Run("seller of another company is forbidden", func(t *testing.T) {
		mockRepo, req, _ := setup(t)

		result, err := newService(t, mockRepo).GetIntakeRequestByID(ctxWithUser(testOtherSeller), req.ID)

		require.ErrorIs(t, err, service.ErrForbidden)
		assert.Nil(t, result)
	})

	t.Run("warehouse user of the owning company", func(t *testing.T) {
		mockRepo, req, operator := setup(t)

		w := testWarehouse(operator.CompanyID)
		w.ID = *req.WarehouseID

		expectWarehouseAccess(mockRepo, w)
		mockRepo.On("ListIntakeItems", mock.Anything, req.ID).Return([]intakemodel.Item{}, nil).Once()

		result, err := newService(t, mockRepo).GetIntakeRequestByID(ctxWithUser(*operator), req.ID)

		require.NoError(t, err)
		assert.Equal(t, req.ID, result.ID)
	})

	t.Run("admin sees any request without loading the warehouse", func(t *testing.T) {
		mockRepo, req, _ := setup(t)

		mockRepo.On("ListIntakeItems", mock.Anything, req.ID).Return([]intakemodel.Item{}, nil).Once()

		result, err := newService(t, mockRepo).GetIntakeRequestByID(ctxWithUser(testAdmin), req.ID)

		require.NoError(t, err)
		assert.Equal(t, req.ID, result.ID)
	})

	t.Run("warehouse user of another company is forbidden", func(t *testing.T) {
		mockRepo, req, _ := setup(t)
		stranger := warehouseUser()

		w := testWarehouse(uuid.New())
		w.ID = *req.WarehouseID

		expectWarehouseAccess(mockRepo, w)

		result, err := newService(t, mockRepo).GetIntakeRequestByID(ctxWithUser(stranger), req.ID)

		require.ErrorIs(t, err, service.ErrForbidden)
		assert.Nil(t, result)
	})
}

// --- FindWarehouses ---

func Test_Service_FindWarehouses(t *testing.T) {
	req := testRequest(intakemodel.StatusCreated)
	item := testItem(req.ID, zonemodel.TemperatureZoneChilled, 100, nil)

	newFinderSvc := func(repo *mocks.Repository, finder *mocks.Finder) *intakeservice.Service {
		return intakeservice.NewService(repo, finder, mocks.NewCertificateVerifier(t))
	}

	t.Run("success — needs are built from request items", func(t *testing.T) {
		mockRepo := mocks.NewRepository(t)
		mockFinder := mocks.NewFinder(t)

		mockRepo.On("GetIntakeRequestByID", mock.Anything, req.ID).Return(req, nil).Once()
		mockRepo.On("ListIntakeItems", mock.Anything, req.ID).Return([]intakemodel.Item{item}, nil).Once()

		expected := []fulfillmentservice.Suggestion{{
			WarehouseID: uuid.New(),
		}}
		mockFinder.On("FindWarehousesForItems", mock.Anything, mock.Anything, mock.Anything).
			Run(func(args mock.Arguments) {
				needs := args.Get(1).([]fulfillmentservice.ItemNeed)

				require.Len(t, needs, 1)
				assert.Equal(t, item.ProductID, needs[0].ProductID)
				assert.Equal(t, 100.0, needs[0].Quantity)
				require.NotNil(t, needs[0].TemperatureZone)
				assert.Equal(t, zonemodel.TemperatureZoneChilled, *needs[0].TemperatureZone)
			}).
			Return(expected, nil).
			Once()

		result, err := newFinderSvc(mockRepo, mockFinder).FindWarehouses(ctxWithUser(testSeller), req.ID, intakeservice.FindWarehousesInput{})

		require.NoError(t, err)
		assert.Equal(t, expected, result)
	})

	t.Run("location is passed through to the finder", func(t *testing.T) {
		mockRepo := mocks.NewRepository(t)
		mockFinder := mocks.NewFinder(t)

		location := &fulfillmentservice.Location{Lat: 55.75, Lon: 37.62}

		mockRepo.On("GetIntakeRequestByID", mock.Anything, req.ID).Return(req, nil).Once()
		mockRepo.On("ListIntakeItems", mock.Anything, req.ID).Return([]intakemodel.Item{item}, nil).Once()
		mockFinder.On("FindWarehousesForItems", mock.Anything, mock.Anything, location).Return(nil, nil).Once()

		_, err := newFinderSvc(mockRepo, mockFinder).FindWarehouses(ctxWithUser(testSeller), req.ID, intakeservice.FindWarehousesInput{
			Location: location,
		})

		require.NoError(t, err)
	})

	t.Run("forbidden — seller of another company", func(t *testing.T) {
		mockRepo := mocks.NewRepository(t)

		mockRepo.On("GetIntakeRequestByID", mock.Anything, req.ID).Return(req, nil).Once()

		result, err := newFinderSvc(mockRepo, mocks.NewFinder(t)).FindWarehouses(ctxWithUser(testOtherSeller), req.ID, intakeservice.FindWarehousesInput{})

		require.ErrorIs(t, err, service.ErrForbidden)
		assert.Nil(t, result)
	})

	t.Run("forbidden — warehouse user", func(t *testing.T) {
		mockRepo := mocks.NewRepository(t)

		mockRepo.On("GetIntakeRequestByID", mock.Anything, req.ID).Return(req, nil).Once()

		result, err := newFinderSvc(mockRepo, mocks.NewFinder(t)).FindWarehouses(ctxWithUser(warehouseUser()), req.ID, intakeservice.FindWarehousesInput{})

		require.ErrorIs(t, err, service.ErrForbidden)
		assert.Nil(t, result)
	})

	t.Run("not found", func(t *testing.T) {
		mockRepo := mocks.NewRepository(t)

		mockRepo.On("GetIntakeRequestByID", mock.Anything, req.ID).Return(nil, intakemodel.ErrIntakeRequestNotFound).Once()

		result, err := newFinderSvc(mockRepo, mocks.NewFinder(t)).FindWarehouses(ctxWithUser(testSeller), req.ID, intakeservice.FindWarehousesInput{})

		require.ErrorIs(t, err, service.ErrIntakeRequestNotFound)
		assert.Nil(t, result)
	})
}
