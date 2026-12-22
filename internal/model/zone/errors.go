package zone

import "errors"

var (
	ErrWarehouseIDIsRequired   = errors.New("warehouse id is required")
	ErrInvalidTemperatureZone  = errors.New("invalid temperature zone")
	ErrInvalidTemperatureRange = errors.New("temperature_min must be less than or equal to temperature_max")
	ErrInvalidHumidityRange    = errors.New("humidity_min must be less than or equal to humidity_max")
	ErrInvalidCapacity         = errors.New("total capacity must be greater than zero")
	ErrZoneNotFound            = errors.New("warehouse zone not found")
	ErrZoneAlreadyExists       = errors.New("warehouse zone already exists")
	ErrInsufficientCapacity    = errors.New("insufficient zone capacity")
)
