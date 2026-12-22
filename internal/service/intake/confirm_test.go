package intake_test

import (
	"context"
	"testing"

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

// confirmFixture — заявка scheduled на складе; оператор — сотрудник компании-владельца склада.
// Позиции: 100 кг охлаждёнки с сертификатом и 50 кг сухого склада без сертификата.
type confirmFixture struct {
	svc          *intakeservice.Service
	repo         *mocks.Repository
	certificates *mocks.CertificateVerifier

	operator auth.User
	req      *intakemodel.Request
	w        *warehousemodel.Warehouse
	chilled  zonemodel.Zone
	ambient  zonemodel.Zone
	slot     *slotmodel.Slot
	cert     uuid.UUID
	items    []intakemodel.Item
	input    intakeservice.ConfirmIntakeInput
}

func newConfirmFixture(t *testing.T) *confirmFixture {
	t.Helper()

	f := &confirmFixture{
		repo:         mocks.NewRepository(t),
		certificates: mocks.NewCertificateVerifier(t),
		w:            testWarehouse(uuid.New()),
	}
	f.svc = intakeservice.NewService(f.repo, mocks.NewFinder(t), f.certificates)

	f.operator = warehouseUser()
	f.operator.CompanyID = f.w.CompanyID

	f.req = testRequest(intakemodel.StatusScheduled)
	f.req.WarehouseID = uuidPtr(f.w.ID)

	f.chilled = testZone(f.w.ID, zonemodel.TemperatureZoneChilled)
	f.ambient = testZone(f.w.ID, zonemodel.TemperatureZoneAmbient)
	f.slot = testSlot(f.w.ID, nil, 500, 150)
	f.req.SlotID = uuidPtr(f.slot.ID)

	f.cert = uuid.New()
	f.items = []intakemodel.Item{
		testItem(f.req.ID, zonemodel.TemperatureZoneChilled, 100, uuidPtr(f.cert)),
		testItem(f.req.ID, zonemodel.TemperatureZoneAmbient, 50, nil),
	}

	f.input = intakeservice.ConfirmIntakeInput{
		Items: []intakemodel.ConfirmItem{
			{ItemID: f.items[0].ID, ReceivedQuantity: 98.5},
			{ItemID: f.items[1].ID, ReceivedQuantity: 50},
		},
	}

	return f
}

func (f *confirmFixture) expectRequest() {
	f.repo.On("GetIntakeRequestByID", mock.Anything, f.req.ID).Return(f.req, nil).Once()
}

func (f *confirmFixture) expectAccess() {
	f.repo.On("GetWarehouseByID", mock.Anything, f.w.ID).Return(f.w, nil).Once()
}

func (f *confirmFixture) expectItems() {
	f.repo.On("ListIntakeItems", mock.Anything, f.req.ID).Return(f.items, nil).Once()
}

func (f *confirmFixture) expectVerify(certificateID uuid.UUID, verification *intakeservice.CertificateVerification, err error) {
	f.certificates.On("VerifyCertificate", mock.Anything, certificateID).Return(verification, err).Once()
}

func validCertificate(certificateID uuid.UUID) *intakeservice.CertificateVerification {
	return &intakeservice.CertificateVerification{CertificateID: certificateID, Valid: true, Reason: "valid"}
}

func (f *confirmFixture) expectReceipt(item intakemodel.Item, quantity float64, certificateID *uuid.UUID) {
	f.repo.On("UpdateIntakeItemReceipt", mock.Anything, item.ID, f.req.ID, quantity, certificateID, mock.Anything).
		Return(nil).
		Once()
}

func (f *confirmFixture) expectZoneCapacity(zone zonemodel.Zone, quantity float64, err error) {
	f.repo.On("GetZoneByTemperature", mock.Anything, f.w.ID, zone.TemperatureZone).Return(&zone, nil).Once()
	f.repo.On("IncreaseZoneUsedCapacity", mock.Anything, zone.ID, quantity).Return(err).Once()
}

func (f *confirmFixture) completedResult() *intakemodel.Request {
	completed := testRequest(intakemodel.StatusCompleted)
	completed.ID = f.req.ID
	completed.WarehouseID = uuidPtr(f.w.ID)
	completed.ReceivedBy = uuidPtr(f.operator.ID)

	return completed
}

func (f *confirmFixture) expectComplete(err error) *intakemodel.Request {
	completed := f.completedResult()
	f.repo.On("CompleteIntakeRequest", mock.Anything, f.req.ID, f.operator.ID, mock.Anything).Return(completed, err).Once()

	return completed
}

func (f *confirmFixture) expectReject(reason string) {
	expectTransaction(f.repo)

	// Место в слоте освобождается: продавец не приедет.
	f.repo.On("ListIntakeItems", mock.Anything, f.req.ID).Return(f.items, nil).Once()
	f.repo.On("ReleaseSlotCapacity", mock.Anything, f.slot.ID, 150.0).Return(nil).Once()
	f.repo.On("RejectIntakeRequest", mock.Anything, f.req.ID, mock.MatchedBy(func(p intakeservice.RejectIntakeParams) bool {
		return p.Reason == reason && p.RejectedBy == f.operator.ID
	})).Return(&intakemodel.Request{ID: f.req.ID, Status: intakemodel.StatusRejected}, nil).Once()
}

func (f *confirmFixture) confirm(ctx context.Context) (*intakeservice.IntakeRequestDetailOutput, error) {
	return f.svc.ConfirmIntake(ctx, f.req.ID, f.input)
}

func Test_Service_ConfirmIntake(t *testing.T) {
	t.Run("success — receipts, zone capacity and status are updated in one transaction", func(t *testing.T) {
		f := newConfirmFixture(t)
		f.expectRequest()
		f.expectAccess()
		f.expectItems()
		f.expectVerify(f.cert, validCertificate(f.cert), nil)

		expectTransaction(f.repo)
		f.expectReceipt(f.items[0], 98.5, nil)
		f.expectReceipt(f.items[1], 50, nil)
		f.expectZoneCapacity(f.chilled, 98.5, nil)
		f.expectZoneCapacity(f.ambient, 50, nil)
		f.expectComplete(nil)

		reloaded := []intakemodel.Item{f.items[0], f.items[1]}
		received := 98.5
		reloaded[0].ReceivedQuantity = &received
		f.repo.On("ListIntakeItems", mock.Anything, f.req.ID).Return(reloaded, nil).Once()

		result, err := f.confirm(ctxWithUser(f.operator))

		require.NoError(t, err)
		assert.Equal(t, intakemodel.StatusCompleted, result.Status)
		require.NotNil(t, result.ReceivedBy)
		assert.Equal(t, f.operator.ID, *result.ReceivedBy)
		require.Len(t, result.Items, 2)
		require.NotNil(t, result.Items[0].ReceivedQuantity)
		assert.Equal(t, 98.5, *result.Items[0].ReceivedQuantity)
	})

	t.Run("items without a certificate are not verified", func(t *testing.T) {
		f := newConfirmFixture(t)
		f.items[0].CertificateID = nil
		f.input.Items[0].CertificateID = nil

		f.expectRequest()
		f.expectAccess()
		f.expectItems()

		expectTransaction(f.repo)
		f.expectReceipt(f.items[0], 98.5, nil)
		f.expectReceipt(f.items[1], 50, nil)
		f.expectZoneCapacity(f.chilled, 98.5, nil)
		f.expectZoneCapacity(f.ambient, 50, nil)
		f.expectComplete(nil)
		f.repo.On("ListIntakeItems", mock.Anything, f.req.ID).Return(f.items, nil).Once()

		result, err := f.confirm(ctxWithUser(f.operator))

		require.NoError(t, err)
		assert.Equal(t, intakemodel.StatusCompleted, result.Status)
	})

	t.Run("certificate passed in confirm overrides the stored one", func(t *testing.T) {
		f := newConfirmFixture(t)
		newCert := uuid.New()
		f.input.Items[0].CertificateID = uuidPtr(newCert)

		f.expectRequest()
		f.expectAccess()
		f.expectItems()
		f.expectVerify(newCert, validCertificate(newCert), nil)

		expectTransaction(f.repo)
		f.expectReceipt(f.items[0], 98.5, uuidPtr(newCert))
		f.expectReceipt(f.items[1], 50, nil)
		f.expectZoneCapacity(f.chilled, 98.5, nil)
		f.expectZoneCapacity(f.ambient, 50, nil)
		f.expectComplete(nil)
		f.repo.On("ListIntakeItems", mock.Anything, f.req.ID).Return(f.items, nil).Once()

		result, err := f.confirm(ctxWithUser(f.operator))

		require.NoError(t, err)
		assert.Equal(t, intakemodel.StatusCompleted, result.Status)
	})

	t.Run("the same certificate on several items is verified once", func(t *testing.T) {
		f := newConfirmFixture(t)
		f.items[1].CertificateID = uuidPtr(f.cert)

		f.expectRequest()
		f.expectAccess()
		f.expectItems()
		f.expectVerify(f.cert, validCertificate(f.cert), nil)

		expectTransaction(f.repo)
		f.expectReceipt(f.items[0], 98.5, nil)
		f.expectReceipt(f.items[1], 50, nil)
		f.expectZoneCapacity(f.chilled, 98.5, nil)
		f.expectZoneCapacity(f.ambient, 50, nil)
		f.expectComplete(nil)
		f.repo.On("ListIntakeItems", mock.Anything, f.req.ID).Return(f.items, nil).Once()

		result, err := f.confirm(ctxWithUser(f.operator))

		require.NoError(t, err)
		assert.Equal(t, intakemodel.StatusCompleted, result.Status)
	})

	t.Run("invalid certificate — request is rejected and 422 is returned", func(t *testing.T) {
		f := newConfirmFixture(t)
		f.expectRequest()
		f.expectAccess()
		f.expectItems()
		f.expectVerify(f.cert, &intakeservice.CertificateVerification{
			CertificateID: f.cert,
			Valid:         false,
			Reason:        "expired",
		}, nil)
		f.expectReject(intakemodel.RejectionReasonCertificateInvalid)

		result, err := f.confirm(ctxWithUser(f.operator))

		requireValidationError(t, err, "items["+f.items[0].ID.String()+"].certificate_id")
		assert.Nil(t, result)
	})

	t.Run("certificate service outage does not reject the request", func(t *testing.T) {
		f := newConfirmFixture(t)
		f.expectRequest()
		f.expectAccess()
		f.expectItems()
		f.expectVerify(f.cert, nil, service.ErrCertificateServiceUnavailable)

		result, err := f.confirm(ctxWithUser(f.operator))

		require.ErrorIs(t, err, service.ErrCertificateServiceUnavailable)
		assert.Nil(t, result)
	})

	t.Run("unknown item", func(t *testing.T) {
		f := newConfirmFixture(t)
		f.input.Items[0].ItemID = uuid.New()

		f.expectRequest()
		f.expectAccess()
		f.expectItems()

		result, err := f.confirm(ctxWithUser(f.operator))

		require.ErrorIs(t, err, service.ErrIntakeItemNotFound)
		assert.Nil(t, result)
	})

	t.Run("every item must be confirmed", func(t *testing.T) {
		f := newConfirmFixture(t)
		f.input.Items = f.input.Items[:1]

		f.expectRequest()
		f.expectAccess()
		f.expectItems()

		result, err := f.confirm(ctxWithUser(f.operator))

		requireValidationError(t, err, "items["+f.items[1].ID.String()+"].received_quantity")
		assert.Nil(t, result)
	})

	t.Run("item confirmed twice", func(t *testing.T) {
		f := newConfirmFixture(t)
		f.input.Items = append(f.input.Items, f.input.Items[0])

		f.expectRequest()
		f.expectAccess()
		f.expectItems()

		result, err := f.confirm(ctxWithUser(f.operator))

		requireValidationError(t, err, "items["+f.items[0].ID.String()+"]")
		assert.Nil(t, result)
	})

	t.Run("validation — empty items", func(t *testing.T) {
		f := newConfirmFixture(t)
		f.input.Items = nil

		result, err := f.confirm(ctxWithUser(f.operator))

		requireValidationError(t, err, "items")
		assert.Nil(t, result)
	})

	t.Run("forbidden — operator of another warehouse", func(t *testing.T) {
		f := newConfirmFixture(t)
		f.operator = warehouseUser()
		f.expectRequest()
		f.expectAccess()

		result, err := f.confirm(ctxWithUser(f.operator))

		require.ErrorIs(t, err, service.ErrForbidden)
		assert.Nil(t, result)
	})

	t.Run("forbidden — no user in context", func(t *testing.T) {
		f := newConfirmFixture(t)

		result, err := f.confirm(testNoUserCtx)

		require.ErrorIs(t, err, service.ErrForbidden)
		assert.Nil(t, result)
	})

	t.Run("invalid transition — request is not scheduled yet", func(t *testing.T) {
		f := newConfirmFixture(t)
		f.req.Status = intakemodel.StatusCreated
		f.req.WarehouseID = nil
		f.expectRequest()

		result, err := f.confirm(ctxWithUser(f.operator))

		require.ErrorIs(t, err, service.ErrInvalidStatusTransition)
		assert.Nil(t, result)
	})

	t.Run("insufficient zone capacity — nothing is completed", func(t *testing.T) {
		f := newConfirmFixture(t)
		f.expectRequest()
		f.expectAccess()
		f.expectItems()
		f.expectVerify(f.cert, validCertificate(f.cert), nil)

		expectTransaction(f.repo)
		f.expectReceipt(f.items[0], 98.5, nil)
		f.expectReceipt(f.items[1], 50, nil)
		// Первая же не вместившаяся позиция прерывает приёмку: вторая зона не запрашивается.
		f.expectZoneCapacity(f.chilled, 98.5, zonemodel.ErrInsufficientCapacity)

		result, err := f.confirm(ctxWithUser(f.operator))

		require.ErrorIs(t, err, service.ErrInsufficientCapacity)
		assert.Nil(t, result)
	})

	t.Run("not found", func(t *testing.T) {
		f := newConfirmFixture(t)
		f.repo.On("GetIntakeRequestByID", mock.Anything, f.req.ID).Return(nil, intakemodel.ErrIntakeRequestNotFound).Once()

		result, err := f.confirm(ctxWithUser(f.operator))

		require.ErrorIs(t, err, service.ErrIntakeRequestNotFound)
		assert.Nil(t, result)
	})
}

// --- RejectIntake ---

func Test_Service_RejectIntake(t *testing.T) {
	input := intakeservice.RejectIntakeInput{
		Reason:  intakemodel.RejectionReasonProductSpoiled,
		Details: stringPtr("Visible mold on 30% of apples"),
	}

	reject := func(f *confirmFixture, ctx context.Context) (*intakeservice.IntakeRequestOutput, error) {
		return f.svc.RejectIntake(ctx, f.req.ID, input)
	}

	t.Run("success — slot capacity is released", func(t *testing.T) {
		f := newConfirmFixture(t)
		f.expectRequest()
		f.expectAccess()
		f.expectReject(intakemodel.RejectionReasonProductSpoiled)

		result, err := reject(f, ctxWithUser(f.operator))

		require.NoError(t, err)
		assert.Equal(t, intakemodel.StatusRejected, result.Status)
	})

	t.Run("validation — unknown reason", func(t *testing.T) {
		f := newConfirmFixture(t)
		badInput := intakeservice.RejectIntakeInput{Reason: "changed_my_mind"}

		result, err := f.svc.RejectIntake(ctxWithUser(f.operator), f.req.ID, badInput)

		requireValidationError(t, err, "reason")
		assert.Nil(t, result)
	})

	t.Run("forbidden — operator of another warehouse", func(t *testing.T) {
		f := newConfirmFixture(t)
		f.operator = warehouseUser()
		f.expectRequest()
		f.expectAccess()

		result, err := reject(f, ctxWithUser(f.operator))

		require.ErrorIs(t, err, service.ErrForbidden)
		assert.Nil(t, result)
	})

	t.Run("invalid transition — request is not scheduled yet", func(t *testing.T) {
		f := newConfirmFixture(t)
		f.req.Status = intakemodel.StatusCreated
		f.req.WarehouseID = nil
		f.expectRequest()

		result, err := reject(f, ctxWithUser(f.operator))

		require.ErrorIs(t, err, service.ErrInvalidStatusTransition)
		assert.Nil(t, result)
	})

	t.Run("not found", func(t *testing.T) {
		f := newConfirmFixture(t)
		f.repo.On("GetIntakeRequestByID", mock.Anything, f.req.ID).Return(nil, intakemodel.ErrIntakeRequestNotFound).Once()

		result, err := reject(f, ctxWithUser(f.operator))

		require.ErrorIs(t, err, service.ErrIntakeRequestNotFound)
		assert.Nil(t, result)
	})
}

func stringPtr(s string) *string {
	return &s
}
