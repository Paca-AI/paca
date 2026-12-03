// Package audit defines the administrative audit log: an append-only record
// of every attempt to change something through the administration API.
package audit

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
)

// Outcome is how an audited request ended.
type Outcome string

// Outcomes of an audited request.
const (
	// OutcomeSuccess is a 2xx or 3xx response.
	OutcomeSuccess Outcome = "success"
	// OutcomeDenied is a 401 or 403: the caller was not allowed.
	OutcomeDenied Outcome = "denied"
	// OutcomeFailed is any other 4xx or a 5xx.
	OutcomeFailed Outcome = "failed"
)

// ValidOutcomes is the set of outcome values a filter may name.
var ValidOutcomes = map[Outcome]bool{OutcomeSuccess: true, OutcomeDenied: true, OutcomeFailed: true}

// OutcomeForStatus classifies an HTTP status.
func OutcomeForStatus(status int) Outcome {
	switch {
	case status == 401 || status == 403:
		return OutcomeDenied
	case status >= 400:
		return OutcomeFailed
	default:
		return OutcomeSuccess
	}
}

// ErrInvalidCursor reports a malformed pagination cursor.
var ErrInvalidCursor = errors.New("audit: invalid cursor")

// Entry is one audited request.
type Entry struct {
	ID         uuid.UUID
	OccurredAt time.Time
	// ActorAccountID is nil when the request carried no valid credential.
	ActorAccountID *uuid.UUID
	ActorKind      string
	// ActorName is filled when reading (joined from accounts), never stored.
	ActorName  string
	AuthMethod string
	// Action is "<resource>:<verb>", e.g. "users.roles:replace".
	Action     string
	Resource   string
	TargetID   string
	HTTPMethod string
	Route      string
	Status     int
	Outcome    Outcome
	IP         string
	UserAgent  string
	RequestID  string
	// Request is the redacted JSON request body, or nil.
	Request json.RawMessage
}

// Filter narrows a listing. Zero values mean "any".
type Filter struct {
	ActorAccountID *uuid.UUID
	Resource       string
	Outcome        Outcome
	From           *time.Time
	To             *time.Time
}

// Cursor is the keyset position of the last row of a page.
type Cursor struct {
	OccurredAt time.Time
	ID         uuid.UUID
}

// Repository persists and reads audit entries.
type Repository interface {
	// Create appends e.
	Create(ctx context.Context, e *Entry) error
	// List returns up to limit entries matching f, newest first, starting
	// after cursor (nil for the first page), and whether more follow.
	List(ctx context.Context, f Filter, after *Cursor, limit int) (entries []*Entry, hasMore bool, err error)
}
