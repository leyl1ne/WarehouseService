package intake

import "errors"

var (
	ErrIntakeRequestIDIsRequired = errors.New("intake request id is required")
	ErrIntakeItemIDIsRequired    = errors.New("intake item id is required")
	ErrProductIDIsRequired       = errors.New("product id is required")
	ErrInvalidQuantity           = errors.New("quantity must be greater than zero")
	ErrInvalidTemperatureZone    = errors.New("invalid temperature zone")
	ErrIncorrectDateSequence     = errors.New("expiration date before production date")
	ErrIntakeRequestNotFound     = errors.New("intake request not found")
	ErrIntakeItemNotFound        = errors.New("intake item not found")
	ErrInvalidStatusTransition   = errors.New("invalid intake request status transition")
)
