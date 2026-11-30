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
// people land here (see tasksvc.ActivitySvc's assigned-comment handling);
// an agent's own replies never retrigger it.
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
	// stream of comments cannot postpone the conversation forever.
	Append(ctx context.Context, p *PendingCommentTrigger) error
	// ListDue returns up to limit rows whose FireAt is not after now, oldest
	// first. Rows are not deleted on read; see Delete.
	ListDue(ctx context.Context, now time.Time, limit int) ([]*PendingCommentTrigger, error)
	// Delete removes the (agentID, taskID) row, if any.
	Delete(ctx context.Context, agentID, taskID uuid.UUID) error
}
