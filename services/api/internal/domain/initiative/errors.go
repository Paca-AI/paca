package initiativedom

import "errors"

// Sentinel errors of the initiative domain.
var (
	ErrNotFound      = errors.New("initiative: not found")
	ErrTitleInvalid  = errors.New("initiative: title must be 1 to 255 characters")
	ErrStatusInvalid = errors.New("initiative: invalid status")
	ErrDatesInvalid  = errors.New("initiative: start date must not be after target date")
	ErrMetricInvalid = errors.New("initiative: metric name or unit is too long")
	ErrOwnerInvalid  = errors.New("initiative: owner not found")
	ErrInvalidCursor = errors.New("initiative: invalid cursor")
)
