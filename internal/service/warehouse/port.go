package warehouse

import (
	"context"
	"time"

	"github.com/google/uuid"

	acceptancemodel "github.com/leyl1ne/WarehouseService/internal/model/acceptance"
	slotmodel "github.com/leyl1ne/WarehouseService/internal/model/slot"
	warehousemodel "github.com/leyl1ne/WarehouseService/internal/model/warehouse"
	zonemodel "github.com/leyl1ne/WarehouseService/internal/model/zone"
)

//go:generate go run github.com/vektra/mockery/v2@latest --name=Repository
type Repository interface {
	CreateWarehouse(ctx context.Context, w warehousemodel.Warehouse) (*warehousemodel.Warehouse, error)
	GetWarehouseByID(ctx context.Context, id uuid.UUID) (*warehousemodel.Warehouse, error)
	ListWarehouses(ctx context.Context, filter WarehouseFilter, page, limit int) (*WarehouseListResult, error)

	CreateZone(ctx context.Context, z zonemodel.Zone) (*zonemodel.Zone, error)
	GetZoneByID(ctx context.Context, id uuid.UUID) (*zonemodel.Zone, error)
	ListZonesByWarehouse(ctx context.Context, warehouseID uuid.UUID) ([]zonemodel.Zone, error)

	CreateAcceptance(ctx context.Context, a acceptancemodel.Acceptance) (*acceptancemodel.Acceptance, error)
	ListAcceptancesByWarehouse(ctx context.Context, warehouseID uuid.UUID) ([]acceptancemodel.Acceptance, error)

	CreateSlot(ctx context.Context, s slotmodel.Slot) (*slotmodel.Slot, error)
	ListSlots(ctx context.Context, warehouseID uuid.UUID, from, to time.Time) ([]slotmodel.Slot, error)
}

// --- Input types ---

type CreateWarehouseInput struct {
	Name string

	Address string
	City    string

	Latitude  *float64
	Longitude *float64
}

type CreateZoneInput struct {
	TemperatureZone zonemodel.TemperatureZone

	TemperatureMin float64
	TemperatureMax float64
	HumidityMin    *float64
	HumidityMax    *float64

	TotalCapacity float64
}

type CreateAcceptanceInput struct {
	ZoneID     uuid.UUID
	CategoryID uuid.UUID

	TemperatureZone zonemodel.TemperatureZone
}

type CreateSlotInput struct {
	// ZoneID nil — слот на весь склад.
	ZoneID *uuid.UUID

	StartTime   time.Time
	EndTime     time.Time
	MaxCapacity float64
}

// --- Repository parameter types ---

type WarehouseFilter struct {
	CompanyID *uuid.UUID
	City      *string
	IsActive  *bool
}

type WarehouseListResult struct {
	Warehouses []warehousemodel.Warehouse
	Total      int
}

// --- Output types ---

type WarehouseOutput struct {
	ID        uuid.UUID
	CompanyID uuid.UUID

	Name    string
	Address string
	City    string

	Latitude  *float64
	Longitude *float64

	IsActive bool

	CreatedAt time.Time
	UpdatedAt time.Time
}

type WarehouseListOutput struct {
	Warehouses []WarehouseOutput
	Total      int
}

type ZoneOutput struct {
	ID uuid.UUID

	WarehouseID uuid.UUID

	TemperatureZone zonemodel.TemperatureZone

	TemperatureMin float64
	TemperatureMax float64
	HumidityMin    *float64
	HumidityMax    *float64

	TotalCapacity float64
	UsedCapacity  float64
	FreeCapacity  float64

	IsActive bool
}

type AcceptanceOutput struct {
	ID uuid.UUID

	WarehouseID uuid.UUID
	ZoneID      uuid.UUID

	CategoryID uuid.UUID

	TemperatureZone zonemodel.TemperatureZone

	CreatedAt time.Time
}

type WarehouseDetailOutput struct {
	Warehouse   WarehouseOutput
	Zones       []ZoneOutput
	Acceptances []AcceptanceOutput
}

type SlotOutput struct {
	ID uuid.UUID

	WarehouseID uuid.UUID
	ZoneID      *uuid.UUID

	StartTime time.Time
	EndTime   time.Time

	MaxCapacity    float64
	BookedCapacity float64

	IsActive bool
}

type SlotListOutput struct {
	Slots []SlotOutput
}

type ZoneCapacityOutput struct {
	ZoneID          uuid.UUID
	TemperatureZone zonemodel.TemperatureZone

	Total float64
	Used  float64
	Free  float64
}

type WarehouseCapacityOutput struct {
	WarehouseID uuid.UUID

	TotalCapacity float64
	UsedCapacity  float64
	FreeCapacity  float64

	Zones []ZoneCapacityOutput
}

// --- Converters ---

func toWarehouseOutput(w *warehousemodel.Warehouse) *WarehouseOutput {
	return &WarehouseOutput{
		ID:        w.ID,
		CompanyID: w.CompanyID,
		Name:      w.Name,
		Address:   w.Address,
		City:      w.City,
		Latitude:  w.Latitude,
		Longitude: w.Longitude,
		IsActive:  w.IsActive,
		CreatedAt: w.CreatedAt,
		UpdatedAt: w.UpdatedAt,
	}
}

func toWarehouseListOutput(list *WarehouseListResult) *WarehouseListOutput {
	warehouses := make([]WarehouseOutput, 0, len(list.Warehouses))
	for i := range list.Warehouses {
		warehouses = append(warehouses, *toWarehouseOutput(&list.Warehouses[i]))
	}

	return &WarehouseListOutput{
		Warehouses: warehouses,
		Total:      list.Total,
	}
}

func toZoneOutput(z *zonemodel.Zone) *ZoneOutput {
	return &ZoneOutput{
		ID:              z.ID,
		WarehouseID:     z.WarehouseID,
		TemperatureZone: z.TemperatureZone,
		TemperatureMin:  z.TemperatureMin,
		TemperatureMax:  z.TemperatureMax,
		HumidityMin:     z.HumidityMin,
		HumidityMax:     z.HumidityMax,
		TotalCapacity:   z.TotalCapacity,
		UsedCapacity:    z.UsedCapacity,
		FreeCapacity:    z.FreeCapacity,
		IsActive:        z.IsActive,
	}
}

func toZoneListOutput(zones []zonemodel.Zone) []ZoneOutput {
	output := make([]ZoneOutput, 0, len(zones))
	for i := range zones {
		output = append(output, *toZoneOutput(&zones[i]))
	}

	return output
}

func toAcceptanceOutput(a *acceptancemodel.Acceptance) *AcceptanceOutput {
	return &AcceptanceOutput{
		ID:              a.ID,
		WarehouseID:     a.WarehouseID,
		ZoneID:          a.ZoneID,
		CategoryID:      a.CategoryID,
		TemperatureZone: a.TemperatureZone,
		CreatedAt:       a.CreatedAt,
	}
}

func toAcceptanceListOutput(acceptances []acceptancemodel.Acceptance) []AcceptanceOutput {
	output := make([]AcceptanceOutput, 0, len(acceptances))
	for i := range acceptances {
		output = append(output, *toAcceptanceOutput(&acceptances[i]))
	}

	return output
}

func toSlotOutput(s *slotmodel.Slot) *SlotOutput {
	return &SlotOutput{
		ID:             s.ID,
		WarehouseID:    s.WarehouseID,
		ZoneID:         s.ZoneID,
		StartTime:      s.StartTime,
		EndTime:        s.EndTime,
		MaxCapacity:    s.MaxCapacity,
		BookedCapacity: s.BookedCapacity,
		IsActive:       s.IsActive,
	}
}

func toSlotListOutput(slots []slotmodel.Slot) *SlotListOutput {
	output := make([]SlotOutput, 0, len(slots))
	for i := range slots {
		output = append(output, *toSlotOutput(&slots[i]))
	}

	return &SlotListOutput{
		Slots: output,
	}
}

func toZoneCapacityOutput(z *zonemodel.Zone) ZoneCapacityOutput {
	return ZoneCapacityOutput{
		ZoneID:          z.ID,
		TemperatureZone: z.TemperatureZone,
		Total:           z.TotalCapacity,
		Used:            z.UsedCapacity,
		Free:            z.FreeCapacity,
	}
}
