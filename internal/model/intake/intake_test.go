package intake_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	intakemodel "github.com/leyl1ne/WarehouseService/internal/model/intake"
	zonemodel "github.com/leyl1ne/WarehouseService/internal/model/zone"
)

func TestStatus_Valid(t *testing.T) {
	cases := []struct {
		name   string
		status intakemodel.Status
		valid  bool
	}{
		{"created", intakemodel.StatusCreated, true},
		{"scheduled", intakemodel.StatusScheduled, true},
		{"received", intakemodel.StatusReceived, true},
		{"completed", intakemodel.StatusCompleted, true},
		{"rejected", intakemodel.StatusRejected, true},
		{"unknown", intakemodel.Status("shipped"), false},
		{"empty", intakemodel.Status(""), false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.valid, tc.status.Valid())
		})
	}
}

// Жизненный цикл: created → scheduled → received → completed | rejected
func TestStatus_CanTransitionTo(t *testing.T) {
	cases := []struct {
		name  string
		from  intakemodel.Status
		to    intakemodel.Status
		allow bool
	}{
		{"created → scheduled", intakemodel.StatusCreated, intakemodel.StatusScheduled, true},
		{"created → completed", intakemodel.StatusCreated, intakemodel.StatusCompleted, false},
		{"created → rejected", intakemodel.StatusCreated, intakemodel.StatusRejected, false},
		{"scheduled → received", intakemodel.StatusScheduled, intakemodel.StatusReceived, true},
		{"scheduled → completed", intakemodel.StatusScheduled, intakemodel.StatusCompleted, true},
		{"scheduled → rejected", intakemodel.StatusScheduled, intakemodel.StatusRejected, true},
		{"scheduled → created", intakemodel.StatusScheduled, intakemodel.StatusCreated, false},
		{"received → completed", intakemodel.StatusReceived, intakemodel.StatusCompleted, true},
		{"received → rejected", intakemodel.StatusReceived, intakemodel.StatusRejected, true},
		{"received → scheduled", intakemodel.StatusReceived, intakemodel.StatusScheduled, false},
		{"completed → rejected", intakemodel.StatusCompleted, intakemodel.StatusRejected, false},
		{"rejected → scheduled", intakemodel.StatusRejected, intakemodel.StatusScheduled, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.allow, tc.from.CanTransitionTo(tc.to))
		})
	}
}

func TestIsValidRejectionReason(t *testing.T) {
	for _, reason := range []string{
		intakemodel.RejectionReasonCertificateInvalid,
		intakemodel.RejectionReasonProductSpoiled,
		intakemodel.RejectionReasonQuantityMismatch,
		intakemodel.RejectionReasonWrongProduct,
		intakemodel.RejectionReasonSlotMissed,
	} {
		assert.True(t, intakemodel.IsValidRejectionReason(reason), reason)
	}

	assert.False(t, intakemodel.IsValidRejectionReason("product_spoiled "))
	assert.False(t, intakemodel.IsValidRejectionReason(""))
}

func TestNewItem(t *testing.T) {
	requestID := uuid.New()
	productID := uuid.New()
	production := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	expiration := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	valid := intakemodel.ItemParams{
		ExpectedQuantity: 100,
		TemperatureZone:  zonemodel.TemperatureZoneChilled,
		ProductionDate:   &production,
		ExpirationDate:   &expiration,
	}

	cases := []struct {
		name      string
		requestID uuid.UUID
		productID uuid.UUID
		params    intakemodel.ItemParams
		expectErr error
	}{
		{"success", requestID, productID, valid, nil},
		{"request id is required", uuid.Nil, productID, valid, intakemodel.ErrIntakeRequestIDIsRequired},
		{"product id is required", requestID, uuid.Nil, valid, intakemodel.ErrProductIDIsRequired},
		{"quantity must be positive", requestID, productID, intakemodel.ItemParams{TemperatureZone: zonemodel.TemperatureZoneChilled, ExpectedQuantity: 0}, intakemodel.ErrInvalidQuantity},
		{"temperature zone is invalid", requestID, productID, intakemodel.ItemParams{ExpectedQuantity: 1, TemperatureZone: "warm"}, intakemodel.ErrInvalidTemperatureZone},
		{
			"expiration before production", requestID, productID,
			intakemodel.ItemParams{ExpectedQuantity: 1, TemperatureZone: zonemodel.TemperatureZoneChilled, ProductionDate: &expiration, ExpirationDate: &production},
			intakemodel.ErrIncorrectDateSequence,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			item, err := intakemodel.NewItem(tc.requestID, tc.productID, tc.params)

			if tc.expectErr != nil {
				require.ErrorIs(t, err, tc.expectErr)
				assert.Nil(t, item)

				return
			}

			require.NoError(t, err)
			require.NotNil(t, item)
			assert.NotEqual(t, uuid.Nil, item.ID)
			assert.Equal(t, tc.requestID, item.IntakeRequestID)
			assert.Equal(t, tc.productID, item.ProductID)
			assert.Equal(t, 100.0, item.ExpectedQuantity)
			assert.Nil(t, item.ReceivedQuantity)
			assert.Equal(t, zonemodel.TemperatureZoneChilled, item.TemperatureZone)
		})
	}
}

func TestNewConfirmItem(t *testing.T) {
	itemID := uuid.New()

	item, err := intakemodel.NewConfirmItem(itemID, 98.5, nil)
	require.NoError(t, err)
	assert.Equal(t, itemID, item.ItemID)
	assert.Equal(t, 98.5, item.ReceivedQuantity)
	assert.Nil(t, item.CertificateID)

	_, err = intakemodel.NewConfirmItem(uuid.Nil, 1, nil)
	require.ErrorIs(t, err, intakemodel.ErrIntakeItemIDIsRequired)

	_, err = intakemodel.NewConfirmItem(itemID, 0, nil)
	require.ErrorIs(t, err, intakemodel.ErrInvalidQuantity)
}
