package fulfillment

import (
	"context"

	"github.com/google/uuid"

	zonemodel "github.com/leyl1ne/WarehouseService/internal/model/zone"
)

//go:generate go run github.com/vektra/mockery/v2@latest --name "^(Repository|ProductProvider)$"
type Repository interface {
	ListZoneCandidates(ctx context.Context, filter ZoneCandidateFilter) ([]ZoneCandidate, error)
}

// ProductProvider — карточка товара из ProductService (gRPC GetProduct).
// Нужны только категория и требования к хранению товара.
type ProductProvider interface {
	GetProduct(ctx context.Context, productID uuid.UUID) (*ProductInfo, error)
}

// --- Input types ---

// Location — координата покупателя/продавца для расчёта distance_km.
type Location struct {
	Lat float64
	Lon float64
}

// ItemNeed — позиция, которую нужно разместить на складе.
type ItemNeed struct {
	ProductID uuid.UUID
	Quantity  float64

	// TemperatureZone — заявленная зона хранения. nil — берётся из
	// storage_requirements товара. Если заявлена и расходится с товаром — ошибка.
	TemperatureZone *zonemodel.TemperatureZone
}

type FindWarehousesForProductInput struct {
	ProductID uuid.UUID
	Quantity  float64

	// RequiredZone — nil, если зону нужно взять из карточки товара.
	RequiredZone *zonemodel.TemperatureZone

	Location *Location
}

type FindWarehousesForOrderInput struct {
	Items    []ItemNeed
	Location *Location
}

// --- Repository parameter types ---

// ZoneCandidateFilter — фильтр зон-кандидатов.
type ZoneCandidateFilter struct {
	TemperatureZone zonemodel.TemperatureZone

	// CategoryIDs — категории, которые зона должна принимать (все).
	// Пустой срез — фильтр по acceptance не применяется.
	CategoryIDs []uuid.UUID
}

// ZoneCandidate — зона склада, подходящая под фильтр.
type ZoneCandidate struct {
	WarehouseID        uuid.UUID
	WarehouseCompanyID uuid.UUID

	Name    string
	Address string
	City    string

	Latitude  *float64
	Longitude *float64

	ZoneID          uuid.UUID
	TemperatureZone zonemodel.TemperatureZone
	FreeCapacity    float64
}

// --- Output types ---

// ProductInfo — часть карточки товара, нужная для подбора склада.
type ProductInfo struct {
	ID        uuid.UUID
	CompanyID uuid.UUID

	// CategoryID nil — товар без категории (фильтр по acceptance не применяется).
	CategoryID *uuid.UUID

	// TemperatureZone — из storage_requirements; пустая, если требования не заданы.
	TemperatureZone zonemodel.TemperatureZone
}

type Suggestion struct {
	WarehouseID        uuid.UUID
	WarehouseCompanyID uuid.UUID

	Name    string
	Address string
	City    string

	ZoneID          uuid.UUID
	TemperatureZone zonemodel.TemperatureZone
	FreeCapacity    float64

	// DistanceKm nil — координаты не переданы или у склада нет координат.
	DistanceKm *float64
}

type PlanItem struct {
	ProductID uuid.UUID
	Quantity  float64
}

type PlanEntry struct {
	WarehouseID        uuid.UUID
	WarehouseCompanyID uuid.UUID

	TemperatureZone zonemodel.TemperatureZone

	Items []PlanItem
}

type UnfulfillableItem struct {
	ProductID uuid.UUID

	// RequestedQuantity — сколько всего этого товара было в заказе.
	RequestedQuantity float64

	Reason string
}

// Причины, по которым позицию не удалось разместить.
const (
	ReasonNoCapacity                 = "no_capacity"
	ReasonNoWarehouseAcceptsCategory = "no_warehouse_accepts_category"
)

type OrderPlan struct {
	// Consolidatable — весь заказ комплектуется с одного склада.
	Consolidatable bool

	Entries       []PlanEntry
	Unfulfillable []UnfulfillableItem
}

// --- Converters ---

func toSuggestion(c ZoneCandidate, distanceKm *float64) Suggestion {
	return Suggestion{
		WarehouseID:        c.WarehouseID,
		WarehouseCompanyID: c.WarehouseCompanyID,
		Name:               c.Name,
		Address:            c.Address,
		City:               c.City,
		ZoneID:             c.ZoneID,
		TemperatureZone:    c.TemperatureZone,
		FreeCapacity:       c.FreeCapacity,
		DistanceKm:         distanceKm,
	}
}
