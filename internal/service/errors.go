package service

import "errors"

var (
	ErrForbidden       = errors.New("forbidden")
	ErrBadRequest      = errors.New("bad request")
	ErrNothingToUpdate = errors.New("nothing to update")

	ErrWarehouseNotFound       = errors.New("warehouse not found")
	ErrZoneNotFound            = errors.New("zone not found")
	ErrZoneAlreadyExists       = errors.New("zone already exists")
	ErrAcceptanceAlreadyExists = errors.New("acceptance already exists")

	ErrSlotNotFound         = errors.New("slot not found")
	ErrSlotCapacityExceeded = errors.New("slot capacity exceeded")

	ErrIntakeRequestNotFound        = errors.New("intake request not found")
	ErrIntakeItemNotFound           = errors.New("intake item not found")
	ErrInvalidStatusTransition      = errors.New("invalid intake request status transition")
	ErrInsufficientCapacity         = errors.New("insufficient zone capacity")
	ErrIntakeNotAcceptedByWarehouse = errors.New("warehouse cannot accept intake request")

	ErrProductNotFound               = errors.New("product not found")
	ErrCertificateInvalid            = errors.New("certificate is invalid")
	ErrProductServiceUnavailable     = errors.New("product service unavailable")
	ErrCertificateServiceUnavailable = errors.New("certificate service unavailable")
)

// ValidationError — ошибка бизнес-валидации; Fields содержит сообщение по полю
// (wire-имя поля или путь вида "items[0].certificate_id").
type ValidationError struct {
	Fields map[string]string
}

func (e ValidationError) Error() string {
	return "validation failed"
}

func NewValidationError(fields map[string]string) ValidationError {
	return ValidationError{Fields: fields}
}
