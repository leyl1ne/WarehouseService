package warehouse

import (
	"time"

	"github.com/google/uuid"
)

type Warehouse struct {
	ID        uuid.UUID
	CompanyID uuid.UUID

	Name    string
	Address string
	City    string

	// Координаты для расчёта distance_km в FindWarehousesForProduct.
	Latitude  *float64
	Longitude *float64

	IsActive bool

	CreatedAt time.Time
	UpdatedAt time.Time
}
