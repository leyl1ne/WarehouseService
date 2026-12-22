package intake

import (
	"context"
	"time"

	"github.com/google/uuid"

	intakemodel "github.com/leyl1ne/WarehouseService/internal/model/intake"
	slotmodel "github.com/leyl1ne/WarehouseService/internal/model/slot"
	warehousemodel "github.com/leyl1ne/WarehouseService/internal/model/warehouse"
	zonemodel "github.com/leyl1ne/WarehouseService/internal/model/zone"
	fulfillmentservice "github.com/leyl1ne/WarehouseService/internal/service/fulfillment"
)

//go:generate go run github.com/vektra/mockery/v2@latest --name "^(Repository|Finder|CertificateVerifier)$"
type Repository interface {
	WithTransaction(ctx context.Context, fn func(txCtx context.Context) error) error

	CreateIntakeRequest(ctx context.Context, req intakemodel.Request) (*intakemodel.Request, error)
	CreateIntakeItems(ctx context.Context, items []intakemodel.Item) error
	GetIntakeRequestByID(ctx context.Context, id uuid.UUID) (*intakemodel.Request, error)
	ListIntakeRequests(ctx context.Context, filter IntakeRequestFilter, page, limit int) (*IntakeRequestListResult, error)
	ListIntakeItems(ctx context.Context, requestID uuid.UUID) ([]intakemodel.Item, error)

	ScheduleIntakeRequest(ctx context.Context, id uuid.UUID, params ScheduleIntakeParams) (*intakemodel.Request, error)
	BookSlotCapacity(ctx context.Context, slotID uuid.UUID, quantity float64) error
	ReleaseSlotCapacity(ctx context.Context, slotID uuid.UUID, quantity float64) error
	UpdateIntakeItemReceipt(ctx context.Context, itemID, requestID uuid.UUID, receivedQuantity float64, certificateID *uuid.UUID, at time.Time) error
	IncreaseZoneUsedCapacity(ctx context.Context, zoneID uuid.UUID, quantity float64) error
	CompleteIntakeRequest(ctx context.Context, id, receivedBy uuid.UUID, at time.Time) (*intakemodel.Request, error)
	RejectIntakeRequest(ctx context.Context, id uuid.UUID, params RejectIntakeParams) (*intakemodel.Request, error)

	GetWarehouseByID(ctx context.Context, id uuid.UUID) (*warehousemodel.Warehouse, error)
	GetZoneByID(ctx context.Context, id uuid.UUID) (*zonemodel.Zone, error)
	GetZoneByTemperature(ctx context.Context, warehouseID uuid.UUID, temperatureZone zonemodel.TemperatureZone) (*zonemodel.Zone, error)
	ListZonesByWarehouse(ctx context.Context, warehouseID uuid.UUID) ([]zonemodel.Zone, error)
	GetSlotByID(ctx context.Context, id uuid.UUID) (*slotmodel.Slot, error)
	ListWarehouseIDsByCompany(ctx context.Context, companyID uuid.UUID) ([]uuid.UUID, error)
}

// Finder — подбор складов под позиции заявки (сервис fulfillment).
type Finder interface {
	FindWarehousesForItems(ctx context.Context, items []fulfillmentservice.ItemNeed, location *fulfillmentservice.Location) ([]fulfillmentservice.Suggestion, error)
}

// CertificateVerifier — проверка сертификата в CertificateService (gRPC VerifyCertificate).
type CertificateVerifier interface {
	VerifyCertificate(ctx context.Context, certificateID uuid.UUID) (*CertificateVerification, error)
}

// --- Input types ---

type CreateIntakeItemInput struct {
	ProductID        uuid.UUID
	CertificateID    *uuid.UUID
	ExpectedQuantity float64
	BatchNumber      *string
	ProductionDate   *time.Time
	ExpirationDate   *time.Time
	TemperatureZone  zonemodel.TemperatureZone
}

type CreateIntakeRequestInput struct {
	Items []CreateIntakeItemInput
}

type ScheduleIntakeInput struct {
	WarehouseID uuid.UUID
	SlotID      uuid.UUID

	// ZoneID — необязательная зона склада, в которую привозится партия.
	ZoneID *uuid.UUID
}

type ConfirmIntakeInput struct {
	Items []intakemodel.ConfirmItem
}

type RejectIntakeInput struct {
	Reason  string
	Details *string
}

type FindWarehousesInput struct {
	// Location nil — сортировать по free_capacity DESC.
	Location *fulfillmentservice.Location
}

// --- Repository parameter types ---

type IntakeRequestFilter struct {
	SellerCompanyID *uuid.UUID
	WarehouseID     *uuid.UUID
	Status          *intakemodel.Status

	// WarehouseIDs — если не nil, список ограничивается заявками этих складов
	// (пустой срез — пустой результат).
	WarehouseIDs []uuid.UUID
}

type ScheduleIntakeParams struct {
	WarehouseID uuid.UUID
	ZoneID      *uuid.UUID
	SlotID      uuid.UUID
	ScheduledAt time.Time
}

type RejectIntakeParams struct {
	Reason  string
	Details *string

	RejectedBy uuid.UUID
	At         time.Time
}

// --- Output types ---

type CertificateVerification struct {
	CertificateID uuid.UUID
	Valid         bool
	Reason        string
}

type IntakeRequestOutput struct {
	ID              uuid.UUID
	SellerCompanyID uuid.UUID

	WarehouseID *uuid.UUID
	ZoneID      *uuid.UUID
	SlotID      *uuid.UUID

	Status intakemodel.Status

	RejectionReason  *string
	RejectionDetails *string
	RejectedBy       *uuid.UUID
	ReceivedBy       *uuid.UUID

	CreatedAt   time.Time
	UpdatedAt   time.Time
	ScheduledAt *time.Time
	ReceivedAt  *time.Time
	CompletedAt *time.Time
}

type IntakeItemOutput struct {
	ID              uuid.UUID
	IntakeRequestID uuid.UUID

	ProductID        uuid.UUID
	CertificateID    *uuid.UUID
	ExpectedQuantity float64
	ReceivedQuantity *float64

	BatchNumber    *string
	ProductionDate *time.Time
	ExpirationDate *time.Time

	TemperatureZone zonemodel.TemperatureZone
}

type IntakeRequestDetailOutput struct {
	IntakeRequestOutput

	Items []IntakeItemOutput
}

type IntakeRequestListResult struct {
	Requests []intakemodel.Request
	Total    int
}

type IntakeRequestListOutput struct {
	Requests []IntakeRequestOutput
	Total    int
}

// --- Converters ---

func toIntakeRequestOutput(r *intakemodel.Request) *IntakeRequestOutput {
	return &IntakeRequestOutput{
		ID:               r.ID,
		SellerCompanyID:  r.SellerCompanyID,
		WarehouseID:      r.WarehouseID,
		ZoneID:           r.ZoneID,
		SlotID:           r.SlotID,
		Status:           r.Status,
		RejectionReason:  r.RejectionReason,
		RejectionDetails: r.RejectionDetails,
		RejectedBy:       r.RejectedBy,
		ReceivedBy:       r.ReceivedBy,
		CreatedAt:        r.CreatedAt,
		UpdatedAt:        r.UpdatedAt,
		ScheduledAt:      r.ScheduledAt,
		ReceivedAt:       r.ReceivedAt,
		CompletedAt:      r.CompletedAt,
	}
}

func toIntakeRequestListOutput(list *IntakeRequestListResult) *IntakeRequestListOutput {
	requests := make([]IntakeRequestOutput, 0, len(list.Requests))
	for i := range list.Requests {
		requests = append(requests, *toIntakeRequestOutput(&list.Requests[i]))
	}

	return &IntakeRequestListOutput{
		Requests: requests,
		Total:    list.Total,
	}
}

func toIntakeItemOutput(item *intakemodel.Item) IntakeItemOutput {
	return IntakeItemOutput{
		ID:               item.ID,
		IntakeRequestID:  item.IntakeRequestID,
		ProductID:        item.ProductID,
		CertificateID:    item.CertificateID,
		ExpectedQuantity: item.ExpectedQuantity,
		ReceivedQuantity: item.ReceivedQuantity,
		BatchNumber:      item.BatchNumber,
		ProductionDate:   item.ProductionDate,
		ExpirationDate:   item.ExpirationDate,
		TemperatureZone:  item.TemperatureZone,
	}
}

func toIntakeItemListOutput(items []intakemodel.Item) []IntakeItemOutput {
	output := make([]IntakeItemOutput, 0, len(items))
	for i := range items {
		output = append(output, toIntakeItemOutput(&items[i]))
	}

	return output
}

func toIntakeRequestDetailOutput(r *intakemodel.Request, items []intakemodel.Item) *IntakeRequestDetailOutput {
	return &IntakeRequestDetailOutput{
		IntakeRequestOutput: *toIntakeRequestOutput(r),
		Items:               toIntakeItemListOutput(items),
	}
}
