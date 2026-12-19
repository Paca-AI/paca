package userdom

import "errors"

// Sentinel domain errors for the user aggregate.
var (
	ErrNotFound               = errors.New("user: not found")
	ErrUsernameTaken          = errors.New("user: username already in use")
	ErrEmailTaken             = errors.New("user: email already in use")
	ErrForbidden              = errors.New("user: forbidden")
	ErrInvalidCurrentPassword = errors.New("user: incorrect current password")
	// ErrPasswordSetTokenInvalid covers "not found", "expired", and
	// "already used" alike — deliberately not distinguished for callers, so
	// a caller can't use response differences to enumerate tokens.
	ErrPasswordSetTokenInvalid = errors.New("user: password set token invalid or expired")
	// ErrNoPendingPasswordSet is returned when a password-set token is
	// requested for an account that is not waiting for a password to be set
	// (for example one created by SSO sign-in): such a token could never be
	// redeemed, so none is issued.
	ErrNoPendingPasswordSet = errors.New("user: account has no pending password set")
	// ErrInvalidCursor is returned when a client-supplied pagination cursor
	// fails to decode.
	ErrInvalidCursor = errors.New("user: invalid pagination cursor")
)
