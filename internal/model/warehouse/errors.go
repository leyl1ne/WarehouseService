package warehouse

import "errors"

var (
	ErrCompanyIDIsRequired = errors.New("company id is required")
	ErrNameIsRequired      = errors.New("warehouse name is required")
	ErrWarehouseNotFound   = errors.New("warehouse not found")
	ErrWarehouseInactive   = errors.New("warehouse is inactive")
)
