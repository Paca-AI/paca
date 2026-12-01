package agentdom

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// AssignedCommentWindowCap bounds Agent.AssignedCommentWindowMinutes (one
// day): a longer window would silently hold comments for days, which is
// indistinguishable from the trigger not working.
const AssignedCommentWindowCap = 1440

// DefaultAssignedCommentWindowMinutes is the window a newly created agent
// gets when the request does not set one.
const DefaultAssignedCommentWindowMinutes = 2

// PendingCommentTrigger is one (agent, task) pair's batch of comments
// collected during Agent.AssignedCommentWindowMinutes, waiting to start a
// single comment_mention conversation once FireAt passes. Only comments by
// people land here (see tasksvc.ActivitySvc.HandleAssignedComment); an
// agent's own replies never retrigger it.
type PendingCommentTrigger struct {
	AgentID   uuid.UUID
	TaskID    uuid.UUID
	ProjectID uuid.UUID
	// ActorMemberID is the project member whose comment authorizes the
	// trigger: the last person who commented during the window.
	ActorMemberID  uuid.UUID
	FirstCommentID uuid.UUID
	LastCommentID  uuid.UUID
	CommentCount   int
	// Message is the plain text of every collected comment, in order,
	// separated by blank lines.
	Message   string
	FireAt    time.Time
	CreatedAt time.Time
}

// PendingCommentTriggerRepository persists PendingCommentTrigger rows.
type PendingCommentTriggerRepository interface {
	// Append records a comment for (p.AgentID, p.TaskID): it creates the
	// row with p as-is, or, when one already exists, appends p.Message to
	// its message, bumps its count, and moves LastCommentID and
	// ActorMemberID to p's. FireAt is fixed by the first comment so a steady
	// stream of comments cannot postpone the conversation forever. A comment
	// the row already ends with is ignored, so the same comment delivered
	// twice in a row is recorded once.
	Append(ctx context.Context, p *PendingCommentTrigger) error
	// ListDue returns up to limit rows whose FireAt is not after now, oldest
	// first. Rows are not deleted on read; see Claim.
	ListDue(ctx context.Context, now time.Time, limit int) ([]*PendingCommentTrigger, error)
	// Claim atomically removes the (agentID, taskID) row, but only while its
	// LastCommentID is still lastCommentID — the one the caller read through
	// ListDue. It reports false, leaving the row in place, when a comment
	// was appended since (the row then carries text the caller has not
	// seen) or when the row is already gone (another replica claimed it).
	// So a batch is fired at most once, with no lock between the replicas
	// that read it, and never loses a late comment.
	Claim(ctx context.Context, agentID, taskID, lastCommentID uuid.UUID) (bool, error)
}
