package fulfillment_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	fulfillment "github.com/leyl1ne/WarehouseService/internal/service/fulfillment"
)

func TestDistanceKm(t *testing.T) {
	t.Run("same point", func(t *testing.T) {
		assert.InDelta(t, 0, fulfillment.DistanceKm(55.75, 37.62, 55.75, 37.62), 0.0001)
	})

	t.Run("one degree of longitude on the equator ≈ 111.2 km", func(t *testing.T) {
		assert.InDelta(t, 111.19, fulfillment.DistanceKm(0, 0, 0, 1), 0.05)
	})

	t.Run("Moscow — Saint Petersburg ≈ 634 km", func(t *testing.T) {
		assert.InDelta(t, 634, fulfillment.DistanceKm(55.7558, 37.6173, 59.9343, 30.3351), 3)
	})

	t.Run("symmetric", func(t *testing.T) {
		assert.InDelta(t,
			fulfillment.DistanceKm(55.7558, 37.6173, 59.9343, 30.3351),
			fulfillment.DistanceKm(59.9343, 30.3351, 55.7558, 37.6173),
			0.0001,
		)
	})
}
