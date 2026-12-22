package warehouse

import (
	"time"

	"github.com/google/uuid"

	zonemodel "github.com/leyl1ne/WarehouseService/internal/model/zone"
	warehouseservice "github.com/leyl1ne/WarehouseService/internal/service/warehouse"
)

type CreateWarehouseRequest struct {
	Name      string   `json:"name" binding:"required,min=1,max=255"`
	Address   string   `json:"address" binding:"required,min=1,max=500"`
	City      string   `json:"city" binding:"required,min=1,max=100"`
	Latitude  *float64 `json:"latitude" binding:"omitempty,gte=-90,lte=90"`
	Longitude *float64 `json:"longitude" binding:"omitempty,gte=-180,lte=180"`
}

type ListWarehousesQuery struct {
	City *string `form:"city" binding:"omitempty,min=1,max=100"`
	// IsActive nil — параметр не передан, по умолчанию true (см. OpenAPI).
	IsActive *bool `form:"is_active"`
	Page     int   `form:"page" binding:"omitempty,min=1"`
	Limit    int   `form:"limit" binding:"omitempty,min=1,max=100"`
}

type CreateZoneRequest struct {
	TemperatureZone string `json:"temperature_zone" binding:"required,oneof=frozen chilled ambient hot"`

	// Указатели, чтобы отличить пропущенное поле от допустимого нуля (0°C).
	TemperatureMin *float64 `json:"temperature_min" binding:"required,gte=-999.9,lte=999.9"`
	TemperatureMax *float64 `json:"temperature_max" binding:"required,gte=-999.9,lte=999.9"`
	HumidityMin    *float64 `json:"humidity_min" binding:"omitempty,gte=-999.9,lte=999.9"`
	HumidityMax    *float64 `json:"humidity_max" binding:"omitempty,gte=-999.9,lte=999.9"`

	TotalCapacity float64 `json:"total_capacity" binding:"required,gt=0"`
}

type CreateAcceptanceRequest struct {
	ZoneID          string `json:"zone_id" binding:"required,uuid"`
	CategoryID      string `json:"category_id" binding:"required,uuid"`
	TemperatureZone string `json:"temperature_zone" binding:"required,oneof=frozen chilled ambient hot"`
}

type ListWarehouseSlotsQuery struct {
	// From — начало окна слотов (date-time); по умолчанию текущий момент.
	From *string `form:"from"`
	// Days nil — параметр не передан, по умолчанию 14.
	Days *int `form:"days" binding:"omitempty,min=1,max=90"`
}

type WarehouseResponse struct {
	ID        uuid.UUID `json:"id"`
	CompanyID uuid.UUID `json:"company_id"`

	Name    string `json:"name"`
	Address string `json:"address"`
	City    string `json:"city"`

	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`

	IsActive bool `json:"is_active"`

	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

type WarehouseListResponse struct {
	Warehouses []WarehouseResponse `json:"warehouses"`
	Total      int                 `json:"total"`
	Page       int                 `json:"page"`
	Limit      int                 `json:"limit"`
}

type ZoneResponse struct {
	ID          uuid.UUID `json:"id"`
	WarehouseID uuid.UUID `json:"warehouse_id"`

	TemperatureZone string `json:"temperature_zone"`

	TemperatureMin float64  `json:"temperature_min"`
	TemperatureMax float64  `json:"temperature_max"`
	HumidityMin    *float64 `json:"humidity_min"`
	HumidityMax    *float64 `json:"humidity_max"`

	TotalCapacity float64 `json:"total_capacity"`
	UsedCapacity  float64 `json:"used_capacity"`
	FreeCapacity  float64 `json:"free_capacity"`

	IsActive bool `json:"is_active"`
}

type AcceptanceResponse struct {
	ID          uuid.UUID `json:"id"`
	WarehouseID uuid.UUID `json:"warehouse_id"`
	ZoneID      uuid.UUID `json:"zone_id"`
	CategoryID  uuid.UUID `json:"category_id"`

	TemperatureZone string `json:"temperature_zone"`

	CreatedAt string `json:"created_at"`
}

type WarehouseDetailResponse struct {
	Warehouse   WarehouseResponse    `json:"warehouse"`
	Zones       []ZoneResponse       `json:"zones"`
	Acceptances []AcceptanceResponse `json:"acceptance"`
}

type ZoneCapacityResponse struct {
	ZoneID          uuid.UUID `json:"zone_id"`
	TemperatureZone string    `json:"temperature_zone"`

	Total float64 `json:"total"`
	Used  float64 `json:"used"`
	Free  float64 `json:"free"`
}

type WarehouseCapacityResponse struct {
	WarehouseID uuid.UUID `json:"warehouse_id"`

	TotalCapacity float64 `json:"total_capacity"`
	UsedCapacity  float64 `json:"used_capacity"`
	FreeCapacity  float64 `json:"free_capacity"`

	Zones []ZoneCapacityResponse `json:"zones"`
}

type SlotResponse struct {
	ID          uuid.UUID  `json:"id"`
	WarehouseID uuid.UUID  `json:"warehouse_id"`
	ZoneID      *uuid.UUID `json:"zone_id"`

	StartTime string `json:"start_time"`
	EndTime   string `json:"end_time"`

	MaxCapacity    float64 `json:"max_capacity"`
	BookedCapacity float64 `json:"booked_capacity"`

	IsActive bool `json:"is_active"`
}

type SlotListResponse struct {
	Slots []SlotResponse `json:"slots"`
}

// --- Request → service input ---

func (r *CreateWarehouseRequest) ToInput() warehouseservice.CreateWarehouseInput {
	return warehouseservice.CreateWarehouseInput{
		Name:      r.Name,
		Address:   r.Address,
		City:      r.City,
		Latitude:  r.Latitude,
		Longitude: r.Longitude,
	}
}

// ToFilter нормализует пагинацию и применяет дефолт is_active=true.
func (q *ListWarehousesQuery) ToFilter() (warehouseservice.WarehouseFilter, int, int) {
	if q.Page == 0 {
		q.Page = 1
	}
	if q.Limit == 0 {
		q.Limit = 20
	}

	isActive := true
	if q.IsActive != nil {
		isActive = *q.IsActive
	}

	return warehouseservice.WarehouseFilter{
		City:     q.City,
		IsActive: &isActive,
	}, q.Page, q.Limit
}

func (r *CreateZoneRequest) ToInput() warehouseservice.CreateZoneInput {
	return warehouseservice.CreateZoneInput{
		TemperatureZone: zonemodel.TemperatureZone(r.TemperatureZone),
		TemperatureMin:  *r.TemperatureMin,
		TemperatureMax:  *r.TemperatureMax,
		HumidityMin:     r.HumidityMin,
		HumidityMax:     r.HumidityMax,
		TotalCapacity:   r.TotalCapacity,
	}
}

func (r *CreateAcceptanceRequest) ToInput() (warehouseservice.CreateAcceptanceInput, error) {
	zoneID, err := uuid.Parse(r.ZoneID)
	if err != nil {
		return warehouseservice.CreateAcceptanceInput{}, err
	}

	categoryID, err := uuid.Parse(r.CategoryID)
	if err != nil {
		return warehouseservice.CreateAcceptanceInput{}, err
	}

	return warehouseservice.CreateAcceptanceInput{
		ZoneID:          zoneID,
		CategoryID:      categoryID,
		TemperatureZone: zonemodel.TemperatureZone(r.TemperatureZone),
	}, nil
}

// ToWindow возвращает начало окна слотов и его длину в днях (по умолчанию 14).
func (q *ListWarehouseSlotsQuery) ToWindow() (time.Time, int, error) {
	from := time.Now()
	if q.From != nil {
		parsed, err := time.Parse(time.RFC3339, *q.From)
		if err != nil {
			return time.Time{}, 0, err
		}
		from = parsed
	}

	days := 14
	if q.Days != nil {
		days = *q.Days
	}

	return from, days, nil
}

// --- service output → response ---

func toWarehouseResponse(w *warehouseservice.WarehouseOutput) WarehouseResponse {
	return WarehouseResponse{
		ID:        w.ID,
		CompanyID: w.CompanyID,
		Name:      w.Name,
		Address:   w.Address,
		City:      w.City,
		Latitude:  w.Latitude,
		Longitude: w.Longitude,
		IsActive:  w.IsActive,
		CreatedAt: w.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt: w.UpdatedAt.UTC().Format(time.RFC3339),
	}
}

func toWarehouseListResponse(list *warehouseservice.WarehouseListOutput, page, limit int) WarehouseListResponse {
	warehouses := make([]WarehouseResponse, 0, len(list.Warehouses))
	for i := range list.Warehouses {
		warehouses = append(warehouses, toWarehouseResponse(&list.Warehouses[i]))
	}

	return WarehouseListResponse{
		Warehouses: warehouses,
		Total:      list.Total,
		Page:       page,
		Limit:      limit,
	}
}

func toZoneResponse(z *warehouseservice.ZoneOutput) ZoneResponse {
	return ZoneResponse{
		ID:              z.ID,
		WarehouseID:     z.WarehouseID,
		TemperatureZone: string(z.TemperatureZone),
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

func toZoneListResponse(zones []warehouseservice.ZoneOutput) []ZoneResponse {
	response := make([]ZoneResponse, 0, len(zones))
	for i := range zones {
		response = append(response, toZoneResponse(&zones[i]))
	}

	return response
}

func toAcceptanceResponse(a *warehouseservice.AcceptanceOutput) AcceptanceResponse {
	return AcceptanceResponse{
		ID:              a.ID,
		WarehouseID:     a.WarehouseID,
		ZoneID:          a.ZoneID,
		CategoryID:      a.CategoryID,
		TemperatureZone: string(a.TemperatureZone),
		CreatedAt:       a.CreatedAt.UTC().Format(time.RFC3339),
	}
}

func toAcceptanceListResponse(acceptances []warehouseservice.AcceptanceOutput) []AcceptanceResponse {
	response := make([]AcceptanceResponse, 0, len(acceptances))
	for i := range acceptances {
		response = append(response, toAcceptanceResponse(&acceptances[i]))
	}

	return response
}

func toWarehouseDetailResponse(d *warehouseservice.WarehouseDetailOutput) WarehouseDetailResponse {
	return WarehouseDetailResponse{
		Warehouse:   toWarehouseResponse(&d.Warehouse),
		Zones:       toZoneListResponse(d.Zones),
		Acceptances: toAcceptanceListResponse(d.Acceptances),
	}
}

func toWarehouseCapacityResponse(c *warehouseservice.WarehouseCapacityOutput) WarehouseCapacityResponse {
	zones := make([]ZoneCapacityResponse, 0, len(c.Zones))
	for _, z := range c.Zones {
		zones = append(zones, ZoneCapacityResponse{
			ZoneID:          z.ZoneID,
			TemperatureZone: string(z.TemperatureZone),
			Total:           z.Total,
			Used:            z.Used,
			Free:            z.Free,
		})
	}

	return WarehouseCapacityResponse{
		WarehouseID:   c.WarehouseID,
		TotalCapacity: c.TotalCapacity,
		UsedCapacity:  c.UsedCapacity,
		FreeCapacity:  c.FreeCapacity,
		Zones:         zones,
	}
}

func toSlotResponse(s *warehouseservice.SlotOutput) SlotResponse {
	return SlotResponse{
		ID:             s.ID,
		WarehouseID:    s.WarehouseID,
		ZoneID:         s.ZoneID,
		StartTime:      s.StartTime.UTC().Format(time.RFC3339),
		EndTime:        s.EndTime.UTC().Format(time.RFC3339),
		MaxCapacity:    s.MaxCapacity,
		BookedCapacity: s.BookedCapacity,
		IsActive:       s.IsActive,
	}
}

func toSlotListResponse(list *warehouseservice.SlotListOutput) SlotListResponse {
	slots := make([]SlotResponse, 0, len(list.Slots))
	for i := range list.Slots {
		slots = append(slots, toSlotResponse(&list.Slots[i]))
	}

	return SlotListResponse{
		Slots: slots,
	}
}
