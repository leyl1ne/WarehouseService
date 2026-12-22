package zone

import (
	"time"

	"github.com/google/uuid"
)

// TemperatureZone — температурная зона хранения. Значения фиксированы
// CHECK-ограничениями во всех таблицах, чтобы не было расхождения
// с ProductService.storage_requirements.
type TemperatureZone string

const (
	TemperatureZoneFrozen  TemperatureZone = "frozen"  // ниже -18°C (заморозка)
	TemperatureZoneChilled TemperatureZone = "chilled" // 0..+7°C (охлаждёнка — молоко, мясо, сыр)
	TemperatureZoneAmbient TemperatureZone = "ambient" // +15..+25°C (сухой склад — крупы, консервы)
	TemperatureZoneHot     TemperatureZone = "hot"     // выше +25°C (специфично, редко используется)
)

func (z TemperatureZone) Valid() bool {
	switch z {
	case TemperatureZoneFrozen, TemperatureZoneChilled, TemperatureZoneAmbient, TemperatureZoneHot:
		return true
	}

	return false
}

type Zone struct {
	ID          uuid.UUID
	WarehouseID uuid.UUID

	TemperatureZone TemperatureZone

	TemperatureMin float64
	TemperatureMax float64
	HumidityMin    *float64
	HumidityMax    *float64

	TotalCapacity float64
	UsedCapacity  float64
	FreeCapacity  float64

	IsActive bool

	CreatedAt time.Time
	UpdatedAt time.Time
}

func NewZone(
	warehouseID uuid.UUID,
	temperatureZone TemperatureZone,
	temperatureMin float64,
	temperatureMax float64,
	humidityMin *float64,
	humidityMax *float64,
	totalCapacity float64,
) (*Zone, error) {
	if warehouseID == uuid.Nil {
		return nil, ErrWarehouseIDIsRequired
	}

	if !temperatureZone.Valid() {
		return nil, ErrInvalidTemperatureZone
	}

	if temperatureMin > temperatureMax {
		return nil, ErrInvalidTemperatureRange
	}

	if humidityMin != nil && humidityMax != nil && *humidityMin > *humidityMax {
		return nil, ErrInvalidHumidityRange
	}

	if totalCapacity <= 0 {
		return nil, ErrInvalidCapacity
	}

	now := time.Now()

	return &Zone{
		ID:              uuid.New(),
		WarehouseID:     warehouseID,
		TemperatureZone: temperatureZone,
		TemperatureMin:  temperatureMin,
		TemperatureMax:  temperatureMax,
		HumidityMin:     humidityMin,
		HumidityMax:     humidityMax,
		TotalCapacity:   totalCapacity,
		UsedCapacity:    0,
		FreeCapacity:    totalCapacity,
		IsActive:        true,
		CreatedAt:       now,
		UpdatedAt:       now,
	}, nil
}
