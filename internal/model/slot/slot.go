package slot

import (
	"time"

	"github.com/google/uuid"
)

// Slot — слот приёмки FBO. Склад публикует расписание, продавец выбирает слот.
type Slot struct {
	ID          uuid.UUID
	WarehouseID uuid.UUID

	// ZoneID nil — слот на весь склад.
	ZoneID *uuid.UUID

	StartTime time.Time
	EndTime   time.Time

	MaxCapacity    float64
	BookedCapacity float64

	IsActive bool

	CreatedAt time.Time
}

func NewSlot(
	warehouseID uuid.UUID,
	zoneID *uuid.UUID,
	startTime time.Time,
	endTime time.Time,
	maxCapacity float64,
) (*Slot, error) {
	if warehouseID == uuid.Nil {
		return nil, ErrWarehouseIDIsRequired
	}

	if !endTime.After(startTime) {
		return nil, ErrInvalidTimeRange
	}

	if maxCapacity <= 0 {
		return nil, ErrInvalidCapacity
	}

	return &Slot{
		ID:             uuid.New(),
		WarehouseID:    warehouseID,
		ZoneID:         zoneID,
		StartTime:      startTime,
		EndTime:        endTime,
		MaxCapacity:    maxCapacity,
		BookedCapacity: 0,
		IsActive:       true,
		CreatedAt:      time.Now(),
	}, nil
}

func (s *Slot) FreeCapacity() float64 {
	return s.MaxCapacity - s.BookedCapacity
}
