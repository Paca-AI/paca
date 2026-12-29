// Package importdom defines project imports: a request to read a project from
// another tool, such as Jira Cloud, into a new Paca project, run by a worker.
package importdom

import (
	"time"

	"github.com/google/uuid"
)

// Source is the tool an import reads from.
type Source string

// Source values.
const (
	SourceJira Source = "jira"
)

// Status is the lifecycle stage of an import.
type Status string

// Status values. An import moves pending -> processing -> completed|failed. A
// failed import can be retried, which moves it back to pending; a completed
// one is final.
const (
	StatusPending    Status = "pending"
	StatusProcessing Status = "processing"
	StatusCompleted  Status = "completed"
	StatusFailed     Status = "failed"
)

// Active reports whether the import is queued or running.
func (s Status) Active() bool {
	return s == StatusPending || s == StatusProcessing
}

// Phase is the step an import is in. Each phase can be run again after a
// crash without writing anything twice.
type Phase string

// Phase values, in the order they run.
const (
	// PhaseSchema creates the statuses and task types.
	PhaseSchema Phase = "schema"
	// PhaseListing lists the issues to import.
	PhaseListing Phase = "listing"
	// PhaseIssues writes tasks, comments and sprints, a batch at a time.
	PhaseIssues Phase = "issues"
	// PhaseRelations sets parents and writes links.
	PhaseRelations Phase = "relations"
	// PhaseDone: nothing is left.
	PhaseDone Phase = "done"
)

// StaleAfter is how long an active import may go without progress before it
// is treated as abandoned (its worker died) and queued again. Every batch
// records progress, so a running import stays well inside it.
const StaleAfter = 15 * time.Minute

// ProjectImport is one import and its outcome.
type ProjectImport struct {
	ID          uuid.UUID
	ProjectID   uuid.UUID
	RequestedBy *uuid.UUID
	Source      Source
	// SourceSite and SourceKey name what is read, e.g. acme.atlassian.net
	// and OPS.
	SourceSite   string
	SourceKey    string
	Status       Status
	Phase        Phase
	Options      Options
	Progress     Progress
	Report       Report
	ErrorMessage *string
	CreatedAt    time.Time
	UpdatedAt    time.Time
	CompletedAt  *time.Time
}

// Options are the choices made when the import was requested.
type Options struct {
	// People maps a source account id to the Paca user it is. Accounts not
	// listed are matched by email address where the source shows one.
	People map[string]uuid.UUID `json:"people,omitempty"`
}

// Progress counts what has been imported so far.
type Progress struct {
	IssuesTotal int `json:"issues_total"`
	IssuesDone  int `json:"issues_done"`
	Comments    int `json:"comments"`
	Sprints     int `json:"sprints"`
	Links       int `json:"links"`
	// Members is how many people were added to the project.
	Members int `json:"members"`
	// Attachments is how many files were copied.
	Attachments int `json:"attachments"`
	// Fields is how many custom fields were created.
	Fields int `json:"fields"`
}

// Report lists what could not be imported exactly, for the person who ran the
// import to review.
type Report struct {
	Notes []Note `json:"notes,omitempty"`
	// UnmatchedPeople are the source's people with no Paca user: their
	// assignments were left empty and their comments were posted by the
	// person who ran the import.
	UnmatchedPeople []Person `json:"unmatched_people,omitempty"`
}

// Person is someone in the source.
type Person struct {
	AccountID string `json:"account_id"`
	Name      string `json:"name"`
}

// Note is one kind of difference between the source and what was imported,
// with how often it happened. Code names it; Detail says what it was about,
// such as a node, field or link type.
type Note struct {
	Code   NoteCode `json:"code"`
	Detail string   `json:"detail,omitempty"`
	Count  int      `json:"count"`
}

// NoteCode names a kind of Note.
type NoteCode string

// NoteCode values.
const (
	// NoteContentUnsupported, NoteContentSimplified and NoteContentUnresolved
	// come from converting rich text: content left out, imported in a
	// simpler form, or pointing at something that was not found.
	NoteContentUnsupported NoteCode = "content_unsupported"
	NoteContentSimplified  NoteCode = "content_simplified"
	NoteContentUnresolved  NoteCode = "content_unresolved"
	// NoteRestrictedComment: a comment visible only to a group or role, or
	// an internal service desk note, was not imported.
	NoteRestrictedComment NoteCode = "restricted_comment"
	// NoteIssueUnavailable: an issue listed at first could not be read later,
	// usually because it was deleted or moved meanwhile.
	NoteIssueUnavailable NoteCode = "issue_unavailable"
	// NoteIssueFailed: Jira kept answering with an error for an issue, so it
	// was not imported. Detail is its key.
	NoteIssueFailed NoteCode = "issue_failed"
	// NoteIssueRenumbered: a task made in the project meanwhile already had
	// an issue's number, so the issue got a new one. Detail is its key.
	NoteIssueRenumbered NoteCode = "issue_renumbered"
	// NoteLinkOutside: a link to an issue outside the imported project was
	// not imported.
	NoteLinkOutside NoteCode = "link_outside_project"
	// NoteParentOutside: an issue's parent is outside the imported project.
	NoteParentOutside NoteCode = "parent_outside_project"
	// NoteEpicParent: an epic's parent was dropped, since epics have none in
	// Paca.
	NoteEpicParent NoteCode = "epic_parent_dropped"
	// NoteLinkTypeMapped: a link type Paca does not have was imported as
	// "relates to".
	NoteLinkTypeMapped NoteCode = "link_type_mapped"
	// NoteAttachmentsSkipped: attachments were not imported, because this
	// server has no file storage for them.
	NoteAttachmentsSkipped NoteCode = "attachments_skipped"
	// NoteAttachmentTooLarge: an attachment was larger than Paca accepts.
	NoteAttachmentTooLarge NoteCode = "attachment_too_large"
	// NoteAttachmentUnavailable: Jira would not give out an attachment,
	// usually because it was deleted meanwhile or is in a restricted comment.
	NoteAttachmentUnavailable NoteCode = "attachment_unavailable"
	// NoteFieldSkipped: an issue's value for a custom field was left out,
	// because Paca has no type that can hold it. Detail is the field's name.
	NoteFieldSkipped NoteCode = "field_skipped"
	// NoteFieldSimplified: a custom field's value lost some of its form: the
	// time of a date, or the formatting of a text.
	NoteFieldSimplified NoteCode = "field_simplified"
	// NoteStoryPointsRounded: an issue's story points were not a whole
	// number.
	NoteStoryPointsRounded NoteCode = "story_points_rounded"
	// NoteEarlierSprints: an issue was in several sprints; only the current
	// one was kept.
	NoteEarlierSprints NoteCode = "earlier_sprints"
	// NoteSecurityDropped: an issue only some people could see in Jira is
	// visible to the whole project here. Detail is the security level.
	NoteSecurityDropped NoteCode = "security_dropped"
	// NoteTimeTracking, NoteWatchers and NoteVotes: an issue had estimates or
	// logged work, watchers or votes, which were not imported.
	NoteTimeTracking NoteCode = "time_tracking_skipped"
	NoteWatchers     NoteCode = "watchers_skipped"
	NoteVotes        NoteCode = "votes_skipped"
)
