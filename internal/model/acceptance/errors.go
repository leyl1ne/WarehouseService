package acceptance

import "errors"

var (
	ErrWarehouseIDIsRequired   = errors.New("warehouse id is required")
	ErrZoneIDIsRequired        = errors.New("zone id is required")
	ErrCategoryIDIsRequired    = errors.New("category id is required")
	ErrInvalidTemperatureZone  = errors.New("invalid temperature zone")
	ErrAcceptanceAlreadyExists = errors.New("acceptance already exists")
)
