package intake

import (
	"fmt"
	"time"

	"github.com/google/uuid"

	intakemodel "github.com/leyl1ne/WarehouseService/internal/model/intake"
	zonemodel "github.com/leyl1ne/WarehouseService/internal/model/zone"
	fulfillmentservice "github.com/leyl1ne/WarehouseService/internal/service/fulfillment"
	intakeservice "github.com/leyl1ne/WarehouseService/internal/service/intake"
)

const dateLayout = "2006-01-02"

type CreateIntakeItemRequest struct {
	ProductID        string  `json:"product_id" binding:"required,uuid"`
	CertificateID    *string `json:"certificate_id" binding:"omitempty,uuid"`
	ExpectedQuantity float64 `json:"expected_quantity" binding:"required,gt=0"`
	BatchNumber      *string `json:"batch_number" binding:"omitempty,max=100"`
	ProductionDate   *string `json:"production_date" binding:"omitempty,datetime=2006-01-02"`
	ExpirationDate   *string `json:"expiration_date" binding:"omitempty,datetime=2006-01-02"`
	TemperatureZone  string  `json:"temperature_zone" binding:"required,oneof=frozen chilled ambient hot"`
}

type CreateIntakeRequestRequest struct {
	Items []CreateIntakeItemRequest `json:"items" binding:"required,min=1,dive"`
}

type ListIntakeRequestsQuery struct {
	Status      *string `form:"status" binding:"omitempty,oneof=created scheduled received completed rejected"`
	WarehouseID *string `form:"warehouse_id" binding:"omitempty,uuid"`
	Page        int     `form:"page" binding:"omitempty,min=1"`
	Limit       int     `form:"limit" binding:"omitempty,min=1,max=100"`
}

type FindWarehousesQuery struct {
	BuyerLat *float64 `form:"buyer_lat" binding:"omitempty,gte=-90,lte=90"`
	BuyerLon *float64 `form:"buyer_lon" binding:"omitempty,gte=-180,lte=180"`
}

type ScheduleIntakeRequest struct {
	WarehouseID string  `json:"warehouse_id" binding:"required,uuid"`
	SlotID      string  `json:"slot_id" binding:"required,uuid"`
	ZoneID      *string `json:"zone_id" binding:"omitempty,uuid"`
}

type ConfirmIntakeItem struct {
	ItemID           string  `json:"item_id" binding:"required,uuid"`
	ReceivedQuantity float64 `json:"received_quantity" binding:"required,gt=0"`
	CertificateID    *string `json:"certificate_id" binding:"omitempty,uuid"`
}

type ConfirmIntakeRequest struct {
	Items []ConfirmIntakeItem `json:"items" binding:"required,min=1,dive"`
}

type RejectIntakeRequest struct {
	// Reason — код причины (enum reason в событии intake.rejected).
	Reason  string  `json:"reason" binding:"required,oneof=certificate_invalid product_spoiled quantity_mismatch wrong_product slot_missed"`
	Details *string `json:"details" binding:"omitempty,max=1000"`
}

type IntakeItemResponse struct {
	ID               uuid.UUID  `json:"id"`
	ProductID        uuid.UUID  `json:"product_id"`
	CertificateID    *uuid.UUID `json:"certificate_id"`
	ExpectedQuantity float64    `json:"expected_quantity"`
	ReceivedQuantity *float64   `json:"received_quantity"`
	BatchNumber      *string    `json:"batch_number"`
	ProductionDate   *string    `json:"production_date"`
	ExpirationDate   *string    `json:"expiration_date"`
	TemperatureZone  string     `json:"temperature_zone"`
}

type IntakeRequestResponse struct {
	ID              uuid.UUID `json:"id"`
	SellerCompanyID uuid.UUID `json:"seller_company_id"`

	WarehouseID *uuid.UUID `json:"warehouse_id"`
	ZoneID      *uuid.UUID `json:"zone_id"`
	SlotID      *uuid.UUID `json:"slot_id"`

	Status string `json:"status"`

	RejectionReason *string `json:"rejection_reason"`

	CreatedAt   string  `json:"created_at"`
	ScheduledAt *string `json:"scheduled_at"`
	ReceivedAt  *string `json:"received_at"`
	CompletedAt *string `json:"completed_at"`
}

type IntakeRequestDetailResponse struct {
	IntakeRequestResponse

	Items []IntakeItemResponse `json:"items"`
}

type IntakeRequestListResponse struct {
	Requests []IntakeRequestResponse `json:"requests"`
	Total    int                     `json:"total"`
	Page     int                     `json:"page"`
	Limit    int                     `json:"limit"`
}

type WarehouseSuggestion struct {
	WarehouseID        uuid.UUID `json:"warehouse_id"`
	WarehouseCompanyID uuid.UUID `json:"warehouse_company_id"`

	Name    string `json:"name"`
	Address string `json:"address"`
	City    string `json:"city"`

	ZoneID          uuid.UUID `json:"zone_id"`
	TemperatureZone string    `json:"temperature_zone"`
	FreeCapacity    float64   `json:"free_capacity"`

	DistanceKm *float64 `json:"distance_km"`
}

type WarehouseSuggestionsResponse struct {
	Suggestions []WarehouseSuggestion `json:"suggestions"`
}

// --- Request → service input ---

func (r *CreateIntakeItemRequest) ToInput() (intakeservice.CreateIntakeItemInput, error) {
	productID, err := uuid.Parse(r.ProductID)
	if err != nil {
		return intakeservice.CreateIntakeItemInput{}, err
	}

	var certificateID *uuid.UUID
	if r.CertificateID != nil && *r.CertificateID != "" {
		parsed, err := uuid.Parse(*r.CertificateID)
		if err != nil {
			return intakeservice.CreateIntakeItemInput{}, err
		}
		certificateID = &parsed
	}

	productionDate, err := parseOptionalDate(r.ProductionDate)
	if err != nil {
		return intakeservice.CreateIntakeItemInput{}, err
	}

	expirationDate, err := parseOptionalDate(r.ExpirationDate)
	if err != nil {
		return intakeservice.CreateIntakeItemInput{}, err
	}

	return intakeservice.CreateIntakeItemInput{
		ProductID:        productID,
		CertificateID:    certificateID,
		ExpectedQuantity: r.ExpectedQuantity,
		BatchNumber:      r.BatchNumber,
		ProductionDate:   productionDate,
		ExpirationDate:   expirationDate,
		TemperatureZone:  zonemodel.TemperatureZone(r.TemperatureZone),
	}, nil
}

func (r *CreateIntakeRequestRequest) ToInput() (intakeservice.CreateIntakeRequestInput, error) {
	items := make([]intakeservice.CreateIntakeItemInput, 0, len(r.Items))
	for i := range r.Items {
		item, err := r.Items[i].ToInput()
		if err != nil {
			return intakeservice.CreateIntakeRequestInput{}, err
		}

		items = append(items, item)
	}

	return intakeservice.CreateIntakeRequestInput{
		Items: items,
	}, nil
}

// ToFilter нормализует пагинацию и разбирает статус и warehouse_id.
func (q *ListIntakeRequestsQuery) ToFilter() (intakeservice.IntakeRequestFilter, int, int, error) {
	filter := intakeservice.IntakeRequestFilter{}

	if q.Status != nil && *q.Status != "" {
		status := intakemodel.Status(*q.Status)
		filter.Status = &status
	}

	if q.WarehouseID != nil && *q.WarehouseID != "" {
		warehouseID, err := uuid.Parse(*q.WarehouseID)
		if err != nil {
			return intakeservice.IntakeRequestFilter{}, 0, 0, err
		}
		filter.WarehouseID = &warehouseID
	}

	if q.Page == 0 {
		q.Page = 1
	}
	if q.Limit == 0 {
		q.Limit = 20
	}

	return filter, q.Page, q.Limit, nil
}

// ToLocation собирает координату продавца: либо оба параметра, либо ни один.
func (q *FindWarehousesQuery) ToLocation() (*fulfillmentservice.Location, error) {
	if q.BuyerLat == nil && q.BuyerLon == nil {
		return nil, nil
	}

	if q.BuyerLat == nil || q.BuyerLon == nil {
		return nil, errCoordinatesRequired
	}

	return &fulfillmentservice.Location{
		Lat: *q.BuyerLat,
		Lon: *q.BuyerLon,
	}, nil
}

var errCoordinatesRequired = fmt.Errorf("buyer_lat and buyer_lon must be passed together")

func (r *ScheduleIntakeRequest) ToInput() (intakeservice.ScheduleIntakeInput, error) {
	warehouseID, err := uuid.Parse(r.WarehouseID)
	if err != nil {
		return intakeservice.ScheduleIntakeInput{}, err
	}

	slotID, err := uuid.Parse(r.SlotID)
	if err != nil {
		return intakeservice.ScheduleIntakeInput{}, err
	}

	var zoneID *uuid.UUID
	if r.ZoneID != nil && *r.ZoneID != "" {
		parsed, err := uuid.Parse(*r.ZoneID)
		if err != nil {
			return intakeservice.ScheduleIntakeInput{}, err
		}
		zoneID = &parsed
	}

	return intakeservice.ScheduleIntakeInput{
		WarehouseID: warehouseID,
		SlotID:      slotID,
		ZoneID:      zoneID,
	}, nil
}

func (r *ConfirmIntakeRequest) ToInput() (intakeservice.ConfirmIntakeInput, error) {
	items := make([]intakemodel.ConfirmItem, 0, len(r.Items))
	for _, item := range r.Items {
		itemID, err := uuid.Parse(item.ItemID)
		if err != nil {
			return intakeservice.ConfirmIntakeInput{}, err
		}

		var certificateID *uuid.UUID
		if item.CertificateID != nil && *item.CertificateID != "" {
			parsed, err := uuid.Parse(*item.CertificateID)
			if err != nil {
				return intakeservice.ConfirmIntakeInput{}, err
			}
			certificateID = &parsed
		}

		confirmItem, err := intakemodel.NewConfirmItem(itemID, item.ReceivedQuantity, certificateID)
		if err != nil {
			return intakeservice.ConfirmIntakeInput{}, err
		}

		items = append(items, *confirmItem)
	}

	return intakeservice.ConfirmIntakeInput{
		Items: items,
	}, nil
}

func (r *RejectIntakeRequest) ToInput() intakeservice.RejectIntakeInput {
	return intakeservice.RejectIntakeInput{
		Reason:  r.Reason,
		Details: r.Details,
	}
}

func parseOptionalDate(value *string) (*time.Time, error) {
	if value == nil || *value == "" {
		return nil, nil
	}

	parsed, err := time.Parse(dateLayout, *value)
	if err != nil {
		return nil, err
	}

	return &parsed, nil
}

// --- service output → response ---

func toIntakeRequestResponse(r *intakeservice.IntakeRequestOutput) IntakeRequestResponse {
	return IntakeRequestResponse{
		ID:              r.ID,
		SellerCompanyID: r.SellerCompanyID,
		WarehouseID:     r.WarehouseID,
		ZoneID:          r.ZoneID,
		SlotID:          r.SlotID,
		Status:          string(r.Status),
		RejectionReason: r.RejectionReason,
		CreatedAt:       r.CreatedAt.UTC().Format(time.RFC3339),
		ScheduledAt:     formatTime(r.ScheduledAt),
		ReceivedAt:      formatTime(r.ReceivedAt),
		CompletedAt:     formatTime(r.CompletedAt),
	}
}

func toIntakeItemResponse(item intakeservice.IntakeItemOutput) IntakeItemResponse {
	return IntakeItemResponse{
		ID:               item.ID,
		ProductID:        item.ProductID,
		CertificateID:    item.CertificateID,
		ExpectedQuantity: item.ExpectedQuantity,
		ReceivedQuantity: item.ReceivedQuantity,
		BatchNumber:      item.BatchNumber,
		ProductionDate:   formatDate(item.ProductionDate),
		ExpirationDate:   formatDate(item.ExpirationDate),
		TemperatureZone:  string(item.TemperatureZone),
	}
}

func toIntakeRequestDetailResponse(d *intakeservice.IntakeRequestDetailOutput) IntakeRequestDetailResponse {
	items := make([]IntakeItemResponse, 0, len(d.Items))
	for _, item := range d.Items {
		items = append(items, toIntakeItemResponse(item))
	}

	return IntakeRequestDetailResponse{
		IntakeRequestResponse: toIntakeRequestResponse(&d.IntakeRequestOutput),
		Items:                 items,
	}
}

func toIntakeRequestListResponse(list *intakeservice.IntakeRequestListOutput, page, limit int) IntakeRequestListResponse {
	requests := make([]IntakeRequestResponse, 0, len(list.Requests))
	for i := range list.Requests {
		requests = append(requests, toIntakeRequestResponse(&list.Requests[i]))
	}

	return IntakeRequestListResponse{
		Requests: requests,
		Total:    list.Total,
		Page:     page,
		Limit:    limit,
	}
}

func toWarehouseSuggestionsResponse(suggestions []fulfillmentservice.Suggestion) WarehouseSuggestionsResponse {
	result := make([]WarehouseSuggestion, 0, len(suggestions))
	for _, s := range suggestions {
		result = append(result, WarehouseSuggestion{
			WarehouseID:        s.WarehouseID,
			WarehouseCompanyID: s.WarehouseCompanyID,
			Name:               s.Name,
			Address:            s.Address,
			City:               s.City,
			ZoneID:             s.ZoneID,
			TemperatureZone:    string(s.TemperatureZone),
			FreeCapacity:       s.FreeCapacity,
			DistanceKm:         s.DistanceKm,
		})
	}

	return WarehouseSuggestionsResponse{
		Suggestions: result,
	}
}

func formatTime(t *time.Time) *string {
	if t == nil {
		return nil
	}

	formatted := t.UTC().Format(time.RFC3339)

	return &formatted
}

func formatDate(t *time.Time) *string {
	if t == nil {
		return nil
	}

	formatted := t.UTC().Format(dateLayout)

	return &formatted
}
