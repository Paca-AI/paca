package settingsdom

import "errors"

// Sentinel domain errors for workspace settings.
var (
	// ErrInvalidColor indicates a primary color value isn't a "#rrggbb" hex string.
	ErrInvalidColor = errors.New("workspace settings: invalid color")
	// ErrBrandNameTooLong indicates a brand name exceeds the maximum length.
	ErrBrandNameTooLong = errors.New("workspace settings: brand name too long")
	// ErrInvalidRedirectURI indicates an OAuth redirect URI allowlist entry
	// is not an acceptable exact https URI.
	ErrInvalidRedirectURI = errors.New("workspace settings: invalid oauth redirect uri")
)
