package intake_test

import (
	"errors"
	"testing"
	"time"

	"context"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/leyl1ne/WarehouseService/internal/model/auth"
	intakemodel "github.com/leyl1ne/WarehouseService/internal/model/intake"
	slotmodel "github.com/leyl1ne/WarehouseService/internal/model/slot"
	warehousemodel "github.com/leyl1ne/WarehouseService/internal/model/warehouse"
	zonemodel "github.com/leyl1ne/WarehouseService/internal/model/zone"
	"github.com/leyl1ne/WarehouseService/internal/service"
	intakeservice "github.com/leyl1ne/WarehouseService/internal/service/intake"
	"github.com/leyl1ne/WarehouseService/internal/service/intake/mocks"
)

func testZone(warehouseID uuid.UUID, zone zonemodel.TemperatureZone) zonemodel.Zone {
	now := time.Now()

	return zonemodel.Zone{
		ID:              uuid.New(),
		WarehouseID:     warehouseID,
		TemperatureZone: zone,
		TemperatureMin:  0,
		TemperatureMax:  7,
		TotalCapacity:   1000,
		IsActive:        true,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
}

func testSlot(warehouseID uuid.UUID, zoneID *uuid.UUID, max, booked float64) *slotmodel.Slot {
	start := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

	return &slotmodel.Slot{
		ID:             uuid.New(),
		WarehouseID:    warehouseID,
		ZoneID:         zoneID,
		StartTime:      start,
		EndTime:        start.Add(time.Hour),
		MaxCapacity:    max,
		BookedCapacity: booked,
		IsActive:       true,
	}
}

func sameID(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}

	return *a == *b
}

// scheduleFixture — заявка created с позициями в двух зонах, активный склад, слот на весь склад.
type scheduleFixture struct {
	svc  *intakeservice.Service
	repo *mocks.Repository

	seller  auth.User
	req     *intakemodel.Request
	w       *warehousemodel.Warehouse
	chilled zonemodel.Zone
	ambient zonemodel.Zone
	slot    *slotmodel.Slot
	items   []intakemodel.Item
	input   intakeservice.ScheduleIntakeInput
}

func newScheduleFixture(t *testing.T) *scheduleFixture {
	t.Helper()

	f := &scheduleFixture{
		repo:   mocks.NewRepository(t),
		seller: testSeller,
	}
	f.svc = intakeservice.NewService(f.repo, mocks.NewFinder(t), mocks.NewCertificateVerifier(t))

	f.req = testRequest(intakemodel.StatusCreated)
	f.w = testWarehouse(uuid.New())
	f.chilled = testZone(f.w.ID, zonemodel.TemperatureZoneChilled)
	f.ambient = testZone(f.w.ID, zonemodel.TemperatureZoneAmbient)
	f.slot = testSlot(f.w.ID, nil, 500, 100)
	f.items = []intakemodel.Item{
		testItem(f.req.ID, zonemodel.TemperatureZoneChilled, 100, nil),
		testItem(f.req.ID, zonemodel.TemperatureZoneAmbient, 50, nil),
	}
	f.input = intakeservice.ScheduleIntakeInput{
		WarehouseID: f.w.ID,
		SlotID:      f.slot.ID,
	}

	return f
}

func (f *scheduleFixture) expectRequest() {
	f.repo.On("GetIntakeRequestByID", mock.Anything, f.req.ID).Return(f.req, nil).Once()
}

func (f *scheduleFixture) expectWarehouse(w *warehousemodel.Warehouse, err error) {
	f.repo.On("GetWarehouseByID", mock.Anything, f.input.WarehouseID).Return(w, err).Once()
}

func (f *scheduleFixture) expectZone(zone *zonemodel.Zone, err error) {
	f.repo.On("GetZoneByID", mock.Anything, *f.input.ZoneID).Return(zone, err).Once()
}

func (f *scheduleFixture) expectSlot(slot *slotmodel.Slot, err error) {
	f.repo.On("GetSlotByID", mock.Anything, f.input.SlotID).Return(slot, err).Once()
}

func (f *scheduleFixture) expectItems() {
	f.repo.On("ListIntakeItems", mock.Anything, f.req.ID).Return(f.items, nil).Once()
}

func (f *scheduleFixture) expectZones(zones ...zonemodel.Zone) {
	f.repo.On("ListZonesByWarehouse", mock.Anything, f.w.ID).Return(zones, nil).Once()
}

// expectBooking — в слоте бронируется сумма ожидаемых количеств (100 + 50).
func (f *scheduleFixture) expectBooking(err error) {
	f.repo.On("BookSlotCapacity", mock.Anything, f.slot.ID, 150.0).Return(err).Once()
}

func (f *scheduleFixture) expectTransition(result *intakemodel.Request, err error) {
	f.repo.On("ScheduleIntakeRequest", mock.Anything, f.req.ID, mock.MatchedBy(func(p intakeservice.ScheduleIntakeParams) bool {
		return p.WarehouseID == f.input.WarehouseID && p.SlotID == f.input.SlotID && sameID(p.ZoneID, f.input.ZoneID)
	})).Return(result, err).Once()
}

func (f *scheduleFixture) scheduledResult() *intakemodel.Request {
	scheduled := testRequest(intakemodel.StatusScheduled)
	scheduled.ID = f.req.ID
	scheduled.WarehouseID = uuidPtr(f.w.ID)
	scheduled.SlotID = uuidPtr(f.slot.ID)
	scheduled.ZoneID = f.input.ZoneID
	scheduled.ScheduledAt = timePtr(time.Now())

	return scheduled
}

func (f *scheduleFixture) run(ctx context.Context) (*intakeservice.IntakeRequestOutput, error) {
	return f.svc.ScheduleIntake(ctx, f.req.ID, f.input)
}

func Test_Service_ScheduleIntake(t *testing.T) {
	t.Run("success — slot for the whole warehouse", func(t *testing.T) {
		f := newScheduleFixture(t)
		scheduled := f.scheduledResult()

		f.expectRequest()
		f.expectWarehouse(f.w, nil)
		f.expectSlot(f.slot, nil)
		f.expectItems()
		f.expectZones(f.chilled, f.ambient)
		expectTransaction(f.repo)
		f.expectBooking(nil)
		f.expectTransition(scheduled, nil)

		result, err := f.run(ctxWithUser(f.seller))

		require.NoError(t, err)
		assert.Equal(t, intakemodel.StatusScheduled, result.Status)
		assert.Equal(t, f.w.ID, *result.WarehouseID)
		assert.Equal(t, f.slot.ID, *result.SlotID)
		assert.Nil(t, result.ZoneID)
	})

	t.Run("success — with an explicit zone", func(t *testing.T) {
		f := newScheduleFixture(t)
		f.input.ZoneID = uuidPtr(f.chilled.ID)
		scheduled := f.scheduledResult()

		f.expectRequest()
		f.expectWarehouse(f.w, nil)
		f.expectZone(&f.chilled, nil)
		f.expectSlot(f.slot, nil)
		f.expectItems()
		f.expectZones(f.chilled, f.ambient)
		expectTransaction(f.repo)
		f.expectBooking(nil)
		f.expectTransition(scheduled, nil)

		result, err := f.run(ctxWithUser(f.seller))

		require.NoError(t, err)
		require.NotNil(t, result.ZoneID)
		assert.Equal(t, f.chilled.ID, *result.ZoneID)
	})

	t.Run("forbidden — seller of another company", func(t *testing.T) {
		f := newScheduleFixture(t)
		f.expectRequest()

		result, err := f.run(ctxWithUser(testOtherSeller))

		require.ErrorIs(t, err, service.ErrForbidden)
		assert.Nil(t, result)
	})

	t.Run("forbidden — no user in context", func(t *testing.T) {
		f := newScheduleFixture(t)

		result, err := f.run(testNoUserCtx)

		require.ErrorIs(t, err, service.ErrForbidden)
		assert.Nil(t, result)
	})

	t.Run("not found", func(t *testing.T) {
		f := newScheduleFixture(t)
		f.repo.On("GetIntakeRequestByID", mock.Anything, f.req.ID).Return(nil, intakemodel.ErrIntakeRequestNotFound).Once()

		result, err := f.run(ctxWithUser(f.seller))

		require.ErrorIs(t, err, service.ErrIntakeRequestNotFound)
		assert.Nil(t, result)
	})

	t.Run("invalid transition — request is already scheduled", func(t *testing.T) {
		f := newScheduleFixture(t)
		f.req.Status = intakemodel.StatusScheduled
		f.expectRequest()

		result, err := f.run(ctxWithUser(f.seller))

		require.ErrorIs(t, err, service.ErrInvalidStatusTransition)
		assert.Nil(t, result)
	})

	t.Run("bad request — warehouse is not passed", func(t *testing.T) {
		f := newScheduleFixture(t)
		f.input.WarehouseID = uuid.Nil

		result, err := f.run(ctxWithUser(f.seller))

		require.ErrorIs(t, err, service.ErrBadRequest)
		assert.Nil(t, result)
	})

	t.Run("warehouse not found", func(t *testing.T) {
		f := newScheduleFixture(t)
		f.expectRequest()
		f.expectWarehouse(nil, warehousemodel.ErrWarehouseNotFound)

		result, err := f.run(ctxWithUser(f.seller))

		require.ErrorIs(t, err, service.ErrWarehouseNotFound)
		assert.Nil(t, result)
	})

	t.Run("inactive warehouse is reported as not found", func(t *testing.T) {
		f := newScheduleFixture(t)
		inactive := *f.w
		inactive.IsActive = false

		f.expectRequest()
		f.expectWarehouse(&inactive, nil)

		result, err := f.run(ctxWithUser(f.seller))

		require.ErrorIs(t, err, service.ErrWarehouseNotFound)
		assert.Nil(t, result)
	})

	t.Run("zone of another warehouse is reported as not found", func(t *testing.T) {
		f := newScheduleFixture(t)
		f.input.ZoneID = uuidPtr(f.chilled.ID)
		other := testZone(uuid.New(), zonemodel.TemperatureZoneChilled)
		other.ID = f.chilled.ID

		f.expectRequest()
		f.expectWarehouse(f.w, nil)
		f.expectZone(&other, nil)

		result, err := f.run(ctxWithUser(f.seller))

		require.ErrorIs(t, err, service.ErrZoneNotFound)
		assert.Nil(t, result)
	})

	t.Run("slot of another warehouse is reported as not found", func(t *testing.T) {
		f := newScheduleFixture(t)
		other := testSlot(uuid.New(), nil, 500, 0)
		other.ID = f.slot.ID

		f.expectRequest()
		f.expectWarehouse(f.w, nil)
		f.expectSlot(other, nil)

		result, err := f.run(ctxWithUser(f.seller))

		require.ErrorIs(t, err, service.ErrSlotNotFound)
		assert.Nil(t, result)
	})

	t.Run("inactive slot is reported as not found", func(t *testing.T) {
		f := newScheduleFixture(t)
		inactive := *f.slot
		inactive.IsActive = false

		f.expectRequest()
		f.expectWarehouse(f.w, nil)
		f.expectSlot(&inactive, nil)

		result, err := f.run(ctxWithUser(f.seller))

		require.ErrorIs(t, err, service.ErrSlotNotFound)
		assert.Nil(t, result)
	})

	t.Run("warehouse without a zone for every item cannot accept the request", func(t *testing.T) {
		f := newScheduleFixture(t)

		f.expectRequest()
		f.expectWarehouse(f.w, nil)
		f.expectSlot(f.slot, nil)
		f.expectItems()
		f.expectZones(f.chilled)

		result, err := f.run(ctxWithUser(f.seller))

		require.ErrorIs(t, err, service.ErrIntakeNotAcceptedByWarehouse)
		assert.Nil(t, result)
	})

	t.Run("slot bound to a zone cannot take items of another zone", func(t *testing.T) {
		f := newScheduleFixture(t)
		f.slot.ZoneID = uuidPtr(f.chilled.ID)

		f.expectRequest()
		f.expectWarehouse(f.w, nil)
		f.expectSlot(f.slot, nil)
		f.expectItems()
		f.expectZones(f.chilled, f.ambient)

		result, err := f.run(ctxWithUser(f.seller))

		require.ErrorIs(t, err, service.ErrIntakeNotAcceptedByWarehouse)
		assert.Nil(t, result)
	})

	t.Run("slot capacity exceeded — transition is not attempted", func(t *testing.T) {
		f := newScheduleFixture(t)

		f.expectRequest()
		f.expectWarehouse(f.w, nil)
		f.expectSlot(f.slot, nil)
		f.expectItems()
		f.expectZones(f.chilled, f.ambient)
		expectTransaction(f.repo)
		f.expectBooking(slotmodel.ErrSlotCapacityExceeded)

		result, err := f.run(ctxWithUser(f.seller))

		require.ErrorIs(t, err, service.ErrSlotCapacityExceeded)
		assert.Nil(t, result)
	})

	t.Run("concurrent call has already scheduled the request", func(t *testing.T) {
		f := newScheduleFixture(t)

		f.expectRequest()
		f.expectWarehouse(f.w, nil)
		f.expectSlot(f.slot, nil)
		f.expectItems()
		f.expectZones(f.chilled, f.ambient)
		expectTransaction(f.repo)
		f.expectBooking(nil)
		f.expectTransition(nil, intakemodel.ErrInvalidStatusTransition)

		result, err := f.run(ctxWithUser(f.seller))

		require.ErrorIs(t, err, service.ErrInvalidStatusTransition)
		assert.Nil(t, result)
	})

	t.Run("list zones fails", func(t *testing.T) {
		f := newScheduleFixture(t)

		f.expectRequest()
		f.expectWarehouse(f.w, nil)
		f.expectSlot(f.slot, nil)
		f.expectItems()
		f.repo.On("ListZonesByWarehouse", mock.Anything, f.w.ID).Return(nil, errors.New("db connection lost")).Once()

		result, err := f.run(ctxWithUser(f.seller))

		require.Error(t, err)
		assert.Nil(t, result)
	})
}
