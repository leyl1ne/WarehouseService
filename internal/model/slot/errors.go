package slot

import "errors"

var (
	ErrWarehouseIDIsRequired = errors.New("warehouse id is required")
	ErrInvalidTimeRange      = errors.New("end_time must be after start_time")
	ErrInvalidCapacity       = errors.New("max capacity must be greater than zero")
	ErrSlotNotFound          = errors.New("intake slot not found")
	ErrSlotCapacityExceeded  = errors.New("intake slot capacity exceeded")
)
