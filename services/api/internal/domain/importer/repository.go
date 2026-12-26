package importdom

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"

	sprintdom "github.com/Paca-AI/api/internal/domain/sprint"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
)

// ErrNotFound is returned when an import does not exist.
var ErrNotFound = errors.New("project import not found")

// ItemKind is what a mapping row maps.
type ItemKind string

// ItemKind values.
const (
	ItemIssue  ItemKind = "issue"
	ItemSprint ItemKind = "sprint"
	ItemStatus ItemKind = "status"
	ItemType   ItemKind = "type"
	// ItemPerson maps a source account to a project member; TargetID is
	// nil for a person with no matching user.
	ItemPerson ItemKind = "person"
	// ItemField maps a source field to the custom field made for it.
	ItemField ItemKind = "field"
)

// Item maps one thing read from the source to what was written for it.
type Item struct {
	Kind      ItemKind
	SourceID  string
	TargetID  *uuid.UUID
	SourceKey string
	Position  int64
	Done      bool
	Data      json.RawMessage
}

// Comment is a task comment to write.
type Comment struct {
	ID        uuid.UUID
	TaskID    uuid.UUID
	ActorID   *uuid.UUID // project member
	Content   json.RawMessage
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Attachment is a file copied from the source and attached to a task. Its
// object is stored before the batch is written; the batch records it.
type Attachment struct {
	ID          uuid.UUID // the task attachment
	FileID      uuid.UUID
	TaskID      uuid.UUID
	StorageKey  string
	Bucket      string
	FileName    string
	ContentType string
	Size        int64
	// AddedBy is the user shown as having attached it.
	AddedBy   *uuid.UUID
	CreatedAt time.Time
}

// Batch is what one batch of issues writes, in one transaction.
type Batch struct {
	// Sprints are new sprints, each with the item that maps it.
	Sprints     []*sprintdom.Sprint
	SprintItems []Item
	// Fields are new custom fields, each with the item that maps it, and
	// FieldOptions are options to add to fields written before, by id.
	Fields       []*taskdom.CustomFieldDefinition
	FieldItems   []Item
	FieldOptions map[uuid.UUID][]taskdom.CustomFieldOption
	Tasks        []*taskdom.Task
	Comments     []Comment
	// Attachments are written after the tasks they belong to.
	Attachments []Attachment
	// Issues are the batch's issue items, done, with what PhaseRelations
	// needs in Data.
	Issues   []Item
	Progress Progress
	Report   Report
}

// Link is a task link to write.
type Link struct {
	SourceTaskID uuid.UUID
	TargetTaskID uuid.UUID
	Type         taskdom.LinkType
	CreatedAt    time.Time
}

// Repository persists imports and writes what they import. Every write is
// safe to repeat.
type Repository interface {
	// Create inserts the import with its encrypted credentials.
	Create(ctx context.Context, imp *ProjectImport, credentials string) error
	FindByID(ctx context.Context, id uuid.UUID) (*ProjectImport, error)
	// ListByProject returns the project's imports, newest first.
	ListByProject(ctx context.Context, projectID uuid.UUID) ([]*ProjectImport, error)
	// Claim moves a pending import to processing, and reports false when it
	// is not pending (already claimed, finished or gone).
	Claim(ctx context.Context, id uuid.UUID) (bool, error)
	// Credentials returns the import's encrypted credentials, "" once
	// cleared.
	Credentials(ctx context.Context, id uuid.UUID) (string, error)
	// SaveProgress records the phase, progress and report.
	SaveProgress(ctx context.Context, id uuid.UUID, phase Phase, progress Progress, report Report) error
	// MarkCompleted finishes the import and clears its credentials.
	MarkCompleted(ctx context.Context, id uuid.UUID, progress Progress, report Report) error
	// MarkFailed finishes the import as failed, keeping its credentials so
	// it can be retried.
	MarkFailed(ctx context.Context, id uuid.UUID, message string) error
	// Touch records that a processing import is still running, and reports
	// false when it is no longer processing.
	Touch(ctx context.Context, id uuid.UUID) (bool, error)
	// Release moves a processing import back to pending, for a worker that
	// stops before finishing it.
	Release(ctx context.Context, id uuid.UUID) error
	// Retry moves a failed import back to pending, and reports false when
	// it is not failed.
	Retry(ctx context.Context, id uuid.UUID) (bool, error)
	// RequeueStale moves imports that have been active without progress
	// since before notAfter back to pending, and returns their ids.
	RequeueStale(ctx context.Context, notAfter time.Time) ([]uuid.UUID, error)

	// Items returns the import's items of a kind, keyed by source id.
	Items(ctx context.Context, importID uuid.UUID, kind ItemKind) (map[string]Item, error)
	// PutItems inserts items, leaving any already there unchanged.
	PutItems(ctx context.Context, importID uuid.UUID, items []Item) error
	// PendingIssues returns up to limit issue items not done yet, in
	// position order.
	PendingIssues(ctx context.Context, importID uuid.UUID, limit int) ([]Item, error)
	// CountIssues returns how many issue items there are, and how many are
	// done.
	CountIssues(ctx context.Context, importID uuid.UUID) (total, done int, err error)

	// CreateStatus and CreateType write a status or task type together
	// with the item that maps it.
	CreateStatus(ctx context.Context, importID uuid.UUID, s *taskdom.TaskStatus, item Item) error
	CreateType(ctx context.Context, importID uuid.UUID, t *taskdom.TaskType, item Item) error
	// WriteBatch writes a batch of issues.
	WriteBatch(ctx context.Context, importID, projectID uuid.UUID, b *Batch) error
	// SetParents sets each task's parent, keyed by task id.
	SetParents(ctx context.Context, projectID uuid.UUID, parents map[uuid.UUID]uuid.UUID) error
	// WriteLinks writes task links.
	WriteLinks(ctx context.Context, links []Link) error
	// ReserveNumbers makes sure new tasks are numbered after every listed
	// issue. An issue not done yet whose number is already another task's
	// gets a new one, as its Position.
	ReserveNumbers(ctx context.Context, importID, projectID uuid.UUID) error
	// Sprints returns the sprints written so far that still exist, keyed by
	// source id.
	Sprints(ctx context.Context, importID uuid.UUID) (map[string]uuid.UUID, error)
	// ProjectRoleID returns the id of the project's role with the name.
	ProjectRoleID(ctx context.Context, projectID uuid.UUID, name string) (uuid.UUID, error)
}
