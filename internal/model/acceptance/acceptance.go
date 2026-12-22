package acceptance

import (
	"time"

	"github.com/google/uuid"

	zonemodel "github.com/leyl1ne/WarehouseService/internal/model/zone"
)

// Acceptance — какая категория товаров (из ProductService) принимается складом в какой зоне.
type Acceptance struct {
	ID          uuid.UUID
	WarehouseID uuid.UUID
	ZoneID      uuid.UUID

	CategoryID uuid.UUID

	TemperatureZone zonemodel.TemperatureZone

	CreatedAt time.Time
}

func NewAcceptance(
	warehouseID uuid.UUID,
	zoneID uuid.UUID,
	categoryID uuid.UUID,
	temperatureZone zonemodel.TemperatureZone,
) (*Acceptance, error) {
	if warehouseID == uuid.Nil {
		return nil, ErrWarehouseIDIsRequired
	}

	if zoneID == uuid.Nil {
		return nil, ErrZoneIDIsRequired
	}

	if categoryID == uuid.Nil {
		return nil, ErrCategoryIDIsRequired
	}

	if !temperatureZone.Valid() {
		return nil, ErrInvalidTemperatureZone
	}

	return &Acceptance{
		ID:              uuid.New(),
		WarehouseID:     warehouseID,
		ZoneID:          zoneID,
		CategoryID:      categoryID,
		TemperatureZone: temperatureZone,
		CreatedAt:       time.Now(),
	}, nil
}
