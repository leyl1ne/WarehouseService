package intake

import (
	"time"

	"github.com/google/uuid"

	zonemodel "github.com/leyl1ne/WarehouseService/internal/model/zone"
)

// Status — статус FBO-заявки.
// Жизненный цикл: created → scheduled → received → completed | rejected
type Status string

const (
	StatusCreated   Status = "created"
	StatusScheduled Status = "scheduled"
	StatusReceived  Status = "received"
	StatusCompleted Status = "completed"
	StatusRejected  Status = "rejected"
)

func (s Status) Valid() bool {
	switch s {
	case StatusCreated, StatusScheduled, StatusReceived, StatusCompleted, StatusRejected:
		return true
	}

	return false
}

// CanTransitionTo — допустим ли переход статуса по жизненному циклу заявки.
func (s Status) CanTransitionTo(next Status) bool {
	switch s {
	case StatusCreated:
		return next == StatusScheduled
	case StatusScheduled:
		return next == StatusReceived || next == StatusCompleted || next == StatusRejected
	case StatusReceived:
		return next == StatusCompleted || next == StatusRejected
	}

	return false
}

// Причины отклонения заявки (enum reason в событии intake.rejected).
const (
	RejectionReasonCertificateInvalid = "certificate_invalid"
	RejectionReasonProductSpoiled     = "product_spoiled"
	RejectionReasonQuantityMismatch   = "quantity_mismatch"
	RejectionReasonWrongProduct       = "wrong_product"
	RejectionReasonSlotMissed         = "slot_missed"
)

func IsValidRejectionReason(reason string) bool {
	switch reason {
	case RejectionReasonCertificateInvalid,
		RejectionReasonProductSpoiled,
		RejectionReasonQuantityMismatch,
		RejectionReasonWrongProduct,
		RejectionReasonSlotMissed:
		return true
	}

	return false
}

// Request — FBO-заявка на приёмку партии от продавца.
type Request struct {
	ID uuid.UUID

	// SellerCompanyID — компания-продавец (из UserService.companies).
	SellerCompanyID uuid.UUID

	// WarehouseID / ZoneID / SlotID — nil, пока склад не выбран.
	WarehouseID *uuid.UUID
	ZoneID      *uuid.UUID
	SlotID      *uuid.UUID

	Status Status

	// Заполняется при reject.
	RejectionReason  *string
	RejectionDetails *string
	RejectedBy       *uuid.UUID

	// Заполняется при receive/complete.
	ReceivedBy *uuid.UUID

	CreatedAt   time.Time
	UpdatedAt   time.Time
	ScheduledAt *time.Time
	ReceivedAt  *time.Time
	CompletedAt *time.Time
}

// Item — позиция FBO-заявки: товар + ожидаемое количество + сертификат + даты партии.
type Item struct {
	ID              uuid.UUID
	IntakeRequestID uuid.UUID

	// ProductID и CertificateID ссылаются на другие БД — без FK.
	ProductID     uuid.UUID
	CertificateID *uuid.UUID // nil — можно привязать позже

	ExpectedQuantity float64
	ReceivedQuantity *float64 // nil, пока не подтверждено

	// Данные партии (передаются в ProductService при создании product_batches).
	BatchNumber    *string
	ProductionDate *time.Time
	ExpirationDate *time.Time

	// Требуемая зона хранения товара (из ProductService.storage_requirements).
	TemperatureZone zonemodel.TemperatureZone

	CreatedAt time.Time
	UpdatedAt time.Time
}

// ItemParams — данные для создания позиции заявки.
type ItemParams struct {
	CertificateID    *uuid.UUID
	ExpectedQuantity float64
	BatchNumber      *string
	ProductionDate   *time.Time
	ExpirationDate   *time.Time
	TemperatureZone  zonemodel.TemperatureZone
}

func NewItem(intakeRequestID uuid.UUID, productID uuid.UUID, params ItemParams) (*Item, error) {
	if intakeRequestID == uuid.Nil {
		return nil, ErrIntakeRequestIDIsRequired
	}

	if productID == uuid.Nil {
		return nil, ErrProductIDIsRequired
	}

	if params.ExpectedQuantity <= 0 {
		return nil, ErrInvalidQuantity
	}

	if !params.TemperatureZone.Valid() {
		return nil, ErrInvalidTemperatureZone
	}

	if params.ProductionDate != nil &&
		params.ExpirationDate != nil &&
		params.ExpirationDate.Before(*params.ProductionDate) {
		return nil, ErrIncorrectDateSequence
	}

	now := time.Now()

	return &Item{
		ID:               uuid.New(),
		IntakeRequestID:  intakeRequestID,
		ProductID:        productID,
		CertificateID:    params.CertificateID,
		ExpectedQuantity: params.ExpectedQuantity,
		BatchNumber:      params.BatchNumber,
		ProductionDate:   params.ProductionDate,
		ExpirationDate:   params.ExpirationDate,
		TemperatureZone:  params.TemperatureZone,
		CreatedAt:        now,
		UpdatedAt:        now,
	}, nil
}

// ConfirmItem — фактическое количество по позиции при подтверждении приёмки.
type ConfirmItem struct {
	ItemID           uuid.UUID
	ReceivedQuantity float64

	// CertificateID — сертификат, переданный оператором при confirm
	// (перекрывает привязанный к позиции ранее).
	CertificateID *uuid.UUID
}

func NewConfirmItem(itemID uuid.UUID, receivedQuantity float64, certificateID *uuid.UUID) (*ConfirmItem, error) {
	if itemID == uuid.Nil {
		return nil, ErrIntakeItemIDIsRequired
	}

	if receivedQuantity <= 0 {
		return nil, ErrInvalidQuantity
	}

	return &ConfirmItem{
		ItemID:           itemID,
		ReceivedQuantity: receivedQuantity,
		CertificateID:    certificateID,
	}, nil
}
