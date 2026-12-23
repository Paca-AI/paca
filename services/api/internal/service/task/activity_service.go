package tasksvc

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	activitydom "github.com/Paca-AI/api/internal/domain/activity"
	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	notificationdom "github.com/Paca-AI/api/internal/domain/notification"
	projectdom "github.com/Paca-AI/api/internal/domain/project"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
	"github.com/Paca-AI/api/internal/events"
	mentionpkg "github.com/Paca-AI/api/internal/pkg/mention"
	activitysvc "github.com/Paca-AI/api/internal/service/activity"
)

// memberLookup resolves an account to a project member: comment authors (via
// activitysvc) and @-mentioned agents alike.
type memberLookup interface {
	activitysvc.MemberLookup
}

// taskLookup is the minimal interface ActivitySvc needs to verify that a
// task belongs to the project the caller was authorized against, before
// returning or adding to its timeline.
type taskLookup interface {
	FindTaskByID(ctx context.Context, id uuid.UUID) (*taskdom.Task, error)
}

// agentCommentTrigger creates an agent conversation when an agent is @-mentioned
// in a task comment.
type agentCommentTrigger interface {
	TriggerCommentMention(ctx context.Context, projectID, agentID, taskID, commentID, triggeredByMemberID uuid.UUID, message string) (*agentdom.AgentConversation, error)
}

// agentLookup reads an agent's settings; only
// agentdom.Agent.AssignedCommentTrigger and AssignedCommentWindowMinutes are
// consulted here.
type agentLookup interface {
	FindAgentByID(ctx context.Context, id uuid.UUID) (*agentdom.Agent, error)
}

// memberByIDLookup resolves a task assignee (a project_members id) to its
// member record, to tell agent assignees from people.
type memberByIDLookup interface {
	FindMemberByID(ctx context.Context, memberID uuid.UUID) (*projectdom.ProjectMember, error)
}

// pendingCommentTriggerLimit bounds how many due batches one
// FireDuePendingCommentTriggers call reads.
const pendingCommentTriggerLimit = 100

// memberTypeHuman is projectdom.ProjectMember.MemberType for a person, as
// opposed to "agent" and "service_account".
const memberTypeHuman = "human"

// taskComments configures activitysvc's comment handling for tasks.
var taskComments = activitysvc.CommentKind{
	EntityType:           events.EntityTask,
	IDKey:                "task_id",
	TopicAdded:           events.TopicTaskCommentAdded,
	TopicUpdated:         events.TopicTaskCommentUpdated,
	TopicDeleted:         events.TopicTaskCommentDeleted,
	ErrNotFound:          taskdom.ErrActivityNotFound,
	ErrForbidden:         taskdom.ErrActivityForbidden,
	ErrNotAComment:       taskdom.ErrActivityNotAComment,
	ErrContentInvalid:    taskdom.ErrCommentContentInvalid,
	ErrActorUnidentified: taskdom.ErrCommentActorUnidentified,
}

// ActivitySvc implements taskdom.ActivityService on top of activitysvc: it
// adds the task-specific parts — scoping to the task's project, and @mention
// notifications and agent triggers on new comments.
type ActivitySvc struct {
	act             *activitysvc.Service
	taskRepo        taskLookup
	memberRepo      memberLookup
	notificationSvc notificationdom.Service
	agentTrigger    agentCommentTrigger
	// agents, members and pendingComments back the assigned-comment
	// trigger (see WithAssignedCommentTriggers); all nil when it is off.
	agents          agentLookup
	members         memberByIDLookup
	pendingComments agentdom.PendingCommentTriggerRepository
	now             func() time.Time
}

// NewActivityService returns an ActivitySvc over act. taskRepo verifies a
// task belongs to the caller's authorized project; memberRepo resolves
// @-mentioned agents.
func NewActivityService(act *activitysvc.Service, taskRepo taskLookup, memberRepo memberLookup) *ActivitySvc {
	return &ActivitySvc{act: act, taskRepo: taskRepo, memberRepo: memberRepo, now: time.Now}
}

// taskInProject returns nil when taskID resolves to a task in projectID, and
// notFoundErr otherwise.
func (s *ActivitySvc) taskInProject(ctx context.Context, projectID, taskID uuid.UUID, notFoundErr error) error {
	t, err := s.taskRepo.FindTaskByID(ctx, taskID)
	if err != nil {
		return err
	}
	if t.ProjectID != projectID {
		return notFoundErr
	}
	return nil
}

// WithNotificationService attaches a notification service used to dispatch
// @mention notifications when comments are created.
func (s *ActivitySvc) WithNotificationService(svc notificationdom.Service) *ActivitySvc {
	s.notificationSvc = svc
	return s
}

// WithAgentTrigger attaches an agent trigger used to start a conversation when
// an agent is @-mentioned in a task comment.
func (s *ActivitySvc) WithAgentTrigger(trigger agentCommentTrigger) *ActivitySvc {
	s.agentTrigger = trigger
	return s
}

// WithAssignedCommentTriggers turns on the assigned-comment trigger: a
// comment by a person on a task starts a conversation for every assigned
// agent that opted in (agentdom.Agent.AssignedCommentTrigger), batched
// through pending for the length of the agent's window. See
// HandleAssignedComment. Needs WithAgentTrigger as well to actually start
// anything.
func (s *ActivitySvc) WithAssignedCommentTriggers(agents agentLookup, members memberByIDLookup, pending agentdom.PendingCommentTriggerRepository) *ActivitySvc {
	s.agents = agents
	s.members = members
	s.pendingComments = pending
	return s
}

// WithClock overrides the clock the assigned-comment window is measured
// with (tests).
func (s *ActivitySvc) WithClock(now func() time.Time) *ActivitySvc {
	s.now = now
	return s
}

// RecordActivity records a system-generated task activity. The
// ActivityConsumer worker persists it from the activity stream, so this
// never touches the database itself.
func (s *ActivitySvc) RecordActivity(ctx context.Context, in taskdom.RecordActivityInput) error {
	now := time.Now()
	taskID := in.TaskID
	a := &activitydom.Activity{
		ID:           uuid.New(),
		ProjectID:    in.ProjectID,
		EntityType:   string(events.EntityTask),
		EntityID:     &taskID,
		ActorID:      in.ActorID,
		ActivityType: string(in.ActivityType),
		Content:      in.Content,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if len(a.Content) == 0 {
		a.Content = json.RawMessage("{}")
	}
	payload := activitysvc.EntityPayload(a, taskComments.IDKey)
	s.act.Record(ctx, activitysvc.Entry{
		ProjectID:  in.ProjectID,
		EntityType: events.EntityTask,
		EntityID:   in.TaskID,
		Topic:      a.ActivityType,
		Payload:    payload,
		ActorID:    in.ActorID,
		Origin:     activitysvc.OriginFor(ctx, events.Origin(in.Origin), in.ActorID),
		Plugins:    true,
		Snapshot:   in.Snapshot,
	})
	return nil
}

// RecordSystemComment posts a comment with no human author (the automation
// engine's add_comment). Unlike RecordActivity it is stored and published as
// a normal comment, on the same topic a human comment uses.
func (s *ActivitySvc) RecordSystemComment(ctx context.Context, in taskdom.RecordActivityInput) error {
	_, err := s.act.AddSystemComment(ctx, taskComments, activitysvc.SystemCommentInput{
		ProjectID: in.ProjectID,
		EntityID:  in.TaskID,
		Origin:    events.Origin(in.Origin),
		Content:   in.Content,
	})
	return err
}

// ListActivities returns one page of a task's activities, newest first.
func (s *ActivitySvc) ListActivities(ctx context.Context, projectID, taskID uuid.UUID, cursor *string, limit int) ([]*taskdom.Activity, *string, error) {
	if err := s.taskInProject(ctx, projectID, taskID, taskdom.ErrTaskNotFound); err != nil {
		return nil, nil, err
	}
	items, next, err := s.act.ListForEntity(ctx, events.EntityTask, taskID, cursor, limit)
	if err != nil {
		return nil, nil, err
	}
	out := make([]*taskdom.Activity, 0, len(items))
	for _, a := range items {
		out = append(out, toTaskActivity(a))
	}
	return out, next, nil
}

// AddComment creates a comment on the task, then notifies @-mentioned users
// and triggers @-mentioned agents.
func (s *ActivitySvc) AddComment(ctx context.Context, in taskdom.AddCommentInput) (*taskdom.Activity, error) {
	if err := s.taskInProject(ctx, in.ProjectID, in.TaskID, taskdom.ErrTaskNotFound); err != nil {
		return nil, err
	}
	a, member, err := s.act.AddComment(ctx, taskComments, activitysvc.CommentInput{
		ProjectID: in.ProjectID,
		EntityID:  in.TaskID,
		ActorID:   in.ActorID,
		Content:   in.Content,
	})
	if err != nil {
		return nil, err
	}
	// Mentions linked from plain text by the activity service are only in
	// the stored content, not in the caller's input.
	in.Content = a.Content
	s.handleMentions(ctx, in, a.ID, member)
	return toTaskActivity(a), nil
}

// handleMentions notifies @-mentioned humans and starts a conversation for
// each @-mentioned agent. Best-effort: the comment is already posted.
func (s *ActivitySvc) handleMentions(ctx context.Context, in taskdom.AddCommentInput, commentID uuid.UUID, member *projectdom.ProjectMember) {
	if s.notificationSvc == nil && s.agentTrigger == nil {
		return
	}
	commentText := extractTextFromBlocks(in.Content)
	notify := func(mentionedUserID *uuid.UUID) {
		if s.notificationSvc == nil {
			return
		}
		if err := s.notificationSvc.NotifyMentioned(ctx, notificationdom.NotifyMentionedInput{
			TaskID:          in.TaskID,
			ProjectID:       in.ProjectID,
			CommentText:     commentText,
			ActorMemberID:   member.ID,
			ActorID:         in.ActorID,
			MentionedUserID: mentionedUserID,
		}); err != nil {
			slog.WarnContext(ctx, "comment mention notification failed", "error", err, "project_id", in.ProjectID, "task_id", in.TaskID)
		}
	}

	// Fall back to plain-text parsing when no structured mentions exist, to
	// keep manually typed @mentions and legacy clients working.
	teamMentions := mentionpkg.ExtractTeamMentionsFromBlocks(in.Content)
	if len(teamMentions) == 0 {
		notify(nil)
		return
	}
	for _, m := range teamMentions {
		mentionedID, err := uuid.Parse(m.ID)
		if err != nil {
			continue
		}
		// The web UI embeds agent_id (not user_id) as an agent mention's id,
		// so try it as an agent member first.
		if s.agentTrigger != nil && s.triggerMentionedAgent(ctx, in, commentID, member, mentionedID, commentText) {
			continue
		}
		notify(&mentionedID)
	}
}

// triggerMentionedAgent starts a conversation when mentionedID is an agent
// member, reporting whether it was one.
func (s *ActivitySvc) triggerMentionedAgent(ctx context.Context, in taskdom.AddCommentInput, commentID uuid.UUID, member *projectdom.ProjectMember, mentionedID uuid.UUID, commentText string) bool {
	agentMember, err := s.memberRepo.FindMember(ctx, in.ProjectID, mentionedID)
	if err != nil || !agentMember.IsAgent() || agentMember.AgentID == nil {
		return false
	}
	// An agent mentioning itself (e.g. quoting its own comment) must not
	// retrigger its own conversation, or it can loop indefinitely.
	if agentMember.ID == member.ID {
		// Log it: a silent skip here is indistinguishable from the mention
		// doing nothing, which makes automation re-dispatch via mention
		// (blocked by design for self-mentions) look broken.
		slog.WarnContext(ctx, "comment mention skipped: agent mentioned itself", "project_id", in.ProjectID, "agent_id", *agentMember.AgentID, "task_id", in.TaskID)
		return true
	}
	s.startCommentConversation(ctx, in.ProjectID, *agentMember.AgentID, in.TaskID, commentID, member.ID, commentText)
	return true
}

// startCommentConversation starts a comment_mention conversation for
// agentID on the task and records the session start on the task's
// timeline. Best-effort: a failure is logged, never returned, since the
// comment that caused it is already posted.
func (s *ActivitySvc) startCommentConversation(ctx context.Context, projectID, agentID, taskID, commentID, actorMemberID uuid.UUID, message string) {
	conv, err := s.agentTrigger.TriggerCommentMention(ctx, projectID, agentID, taskID, commentID, actorMemberID, message)
	if err != nil {
		// The comment still succeeds — this is visibility only. Without it a
		// denied trigger (the commenter may not use the agent or its
		// environment) is indistinguishable from the comment doing nothing.
		slog.WarnContext(ctx, "comment trigger failed", "error", err, "project_id", projectID, "agent_id", agentID, "task_id", taskID)
	}
	if conv != nil {
		content, _ := json.Marshal(map[string]any{
			"conversation_id": conv.ID.String(),
			"agent_id":        agentID.String(),
		})
		_ = s.RecordActivity(ctx, taskdom.RecordActivityInput{
			TaskID:       taskID,
			ProjectID:    projectID,
			ActorID:      &agentID,
			Origin:       taskdom.OriginAgent,
			ActivityType: taskdom.ActivityTypeAgentSessionStarted,
			Content:      content,
		})
	}
}

// HandleAssignedComment queues a comment a person posted on a task for
// every agent assigned to it that opted in through
// agentdom.Agent.AssignedCommentTrigger. The comment joins the agent's
// pending batch for the task, due once the agent's window has passed (at
// once when the window is 0), and FireDuePendingCommentTriggers turns each
// due batch into one conversation. Returns how many batches it joined.
//
// worker.AssignedCommentConsumer calls this for every task.comment.added
// event, so none of it runs on the request that posted the comment.
// Nothing is queued for a comment by an agent or a service account (a
// reply must never retrigger its author, and a bot posting through an API
// key is not a person), nor for a comment that @-mentions anyone: it is
// addressed to whoever it mentions. A mentioned agent is started by
// AddComment's mention path, and an assignee the comment does not mention is
// left out of it.
//
// An error means at least one agent is still undecided and the event has
// to be delivered again; the agents queued before the error are not
// repeated, since a batch ignores a comment it already ends with.
func (s *ActivitySvc) HandleAssignedComment(ctx context.Context, projectID, taskID, commentID, actorMemberID uuid.UUID, content json.RawMessage) (int, error) {
	if s.agentTrigger == nil || s.agents == nil || s.members == nil || s.pendingComments == nil {
		return 0, nil
	}
	actor, err := s.members.FindMemberByID(ctx, actorMemberID)
	if errors.Is(err, projectdom.ErrMemberNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if actor.MemberType != memberTypeHuman {
		return 0, nil
	}
	if len(mentionpkg.ExtractTeamMentionsFromBlocks(content)) > 0 {
		return 0, nil
	}
	task, err := s.taskRepo.FindTaskByID(ctx, taskID)
	if errors.Is(err, taskdom.ErrTaskNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if task.ProjectID != projectID || len(task.AssigneeIDs) == 0 {
		return 0, nil
	}
	message := extractTextFromBlocks(content)
	queued := 0
	for _, assigneeID := range task.AssigneeIDs {
		assignee, err := s.members.FindMemberByID(ctx, assigneeID)
		if errors.Is(err, projectdom.ErrMemberNotFound) {
			continue
		}
		if err != nil {
			return queued, err
		}
		if !assignee.IsAgent() || assignee.AgentID == nil {
			continue
		}
		agent, err := s.agents.FindAgentByID(ctx, *assignee.AgentID)
		if errors.Is(err, agentdom.ErrAgentNotFound) {
			continue
		}
		if err != nil {
			return queued, err
		}
		if !agent.AssignedCommentTrigger || !agent.AllowsTrigger(agentdom.TriggerCommentMention) {
			continue
		}
		window := time.Duration(max(agent.AssignedCommentWindowMinutes, 0)) * time.Minute
		if err := s.pendingComments.Append(ctx, &agentdom.PendingCommentTrigger{
			AgentID:        *assignee.AgentID,
			TaskID:         taskID,
			ProjectID:      projectID,
			ActorMemberID:  actorMemberID,
			FirstCommentID: commentID,
			LastCommentID:  commentID,
			CommentCount:   1,
			Message:        message,
			FireAt:         s.now().Add(window),
		}); err != nil {
			return queued, err
		}
		queued++
	}
	return queued, nil
}

// FireDuePendingCommentTriggers starts one conversation per pending
// assigned-comment batch whose window has elapsed, and removes the batch.
// Returns how many conversations it started.
//
// worker.AssignedCommentConsumer calls this from every replica's read
// loop, with no lock between them. Each batch is claimed atomically
// against the comment it was read with (see
// agentdom.PendingCommentTriggerRepository.Claim), so a batch is fired at
// most once however many replicas read it, and a comment that arrives
// while this runs is never dropped — its batch is left for the next call.
// A batch whose agent has since turned the setting off, or is no longer
// assigned to the task, is claimed and dropped without a conversation.
func (s *ActivitySvc) FireDuePendingCommentTriggers(ctx context.Context) (int, error) {
	if s.agentTrigger == nil || s.agents == nil || s.members == nil || s.pendingComments == nil {
		return 0, nil
	}
	due, err := s.pendingComments.ListDue(ctx, s.now(), pendingCommentTriggerLimit)
	if err != nil {
		return 0, err
	}
	fired := 0
	for _, p := range due {
		wanted, err := s.pendingCommentStillWanted(ctx, p)
		if err != nil {
			// Left in place and retried on the next call.
			slog.WarnContext(ctx, "assigned comment trigger: re-check batch", "error", err, "project_id", p.ProjectID, "agent_id", p.AgentID, "task_id", p.TaskID)
			continue
		}
		claimed, err := s.pendingComments.Claim(ctx, p.AgentID, p.TaskID, p.LastCommentID)
		if err != nil {
			return fired, err
		}
		if !claimed || !wanted {
			continue
		}
		// Claimed before starting, so a trigger that fails (the commenter
		// may no longer be allowed to use the agent) is logged once rather
		// than retried on every call; the mention path is best-effort too.
		s.startCommentConversation(ctx, p.ProjectID, p.AgentID, p.TaskID, p.LastCommentID, p.ActorMemberID, p.Message)
		fired++
	}
	return fired, nil
}

// pendingCommentStillWanted reports whether p's agent still has the
// assigned-comment trigger on and is still assigned to p's task: both can
// change during the window, and a batch queued under the old state must not
// start a conversation hours later. A missing agent or task counts as not
// wanted; any other lookup failure is returned so the batch is retried.
func (s *ActivitySvc) pendingCommentStillWanted(ctx context.Context, p *agentdom.PendingCommentTrigger) (bool, error) {
	agent, err := s.agents.FindAgentByID(ctx, p.AgentID)
	if errors.Is(err, agentdom.ErrAgentNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !agent.AssignedCommentTrigger || !agent.AllowsTrigger(agentdom.TriggerCommentMention) {
		return false, nil
	}
	task, err := s.taskRepo.FindTaskByID(ctx, p.TaskID)
	if errors.Is(err, taskdom.ErrTaskNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, assigneeID := range task.AssigneeIDs {
		assignee, err := s.members.FindMemberByID(ctx, assigneeID)
		if errors.Is(err, projectdom.ErrMemberNotFound) {
			continue
		}
		if err != nil {
			return false, err
		}
		if assignee.IsAgent() && assignee.AgentID != nil && *assignee.AgentID == p.AgentID {
			return true, nil
		}
	}
	return false, nil
}

// UpdateComment edits the content of an existing comment.
func (s *ActivitySvc) UpdateComment(ctx context.Context, id uuid.UUID, projectID uuid.UUID, taskID uuid.UUID, actorID uuid.UUID, content json.RawMessage) (*taskdom.Activity, error) {
	a, err := s.act.UpdateComment(ctx, taskComments, id, projectID, taskID, actorID, content)
	if err != nil {
		return nil, err
	}
	return toTaskActivity(a), nil
}

// DeleteComment soft-deletes a comment.
func (s *ActivitySvc) DeleteComment(ctx context.Context, id uuid.UUID, projectID uuid.UUID, taskID uuid.UUID, actorID uuid.UUID) error {
	return s.act.DeleteComment(ctx, taskComments, id, projectID, taskID, actorID)
}

// toTaskActivity maps a log entry to the task timeline's shape.
func toTaskActivity(a *activitydom.Activity) *taskdom.Activity {
	return &taskdom.Activity{
		ID:                  a.ID,
		TaskID:              a.EntityIDOrNil(),
		ActorID:             a.ActorID,
		ActorName:           a.ActorName,
		ActorUsername:       a.ActorUsername,
		ActorAvatarKey:      a.ActorAvatarKey,
		ActorAvatarThumbKey: a.ActorAvatarThumbKey,
		ActivityType:        taskdom.ActivityType(a.ActivityType),
		Content:             a.Content,
		CreatedAt:           a.CreatedAt,
		UpdatedAt:           a.UpdatedAt,
		DeletedAt:           a.DeletedAt,
	}
}

// extractTextFromBlocks walks a BlockNote JSON blocks array and concatenates
// all "text" values found in inline content.  Falls back to the legacy
// {"text":"..."} object format for backward compatibility.
func extractTextFromBlocks(raw json.RawMessage) string {
	var blocks []struct {
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(raw, &blocks) == nil && len(blocks) > 0 {
		var parts []string
		for _, b := range blocks {
			// A block whose content isn't inline content (a table's rows) is
			// skipped, so it doesn't blank the rest of the comment.
			var content []struct {
				Text string `json:"text"`
			}
			if json.Unmarshal(b.Content, &content) != nil {
				continue
			}
			for _, c := range content {
				if c.Text != "" {
					parts = append(parts, c.Text)
				}
			}
		}
		return strings.Join(parts, " ")
	}
	var legacy struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &legacy) == nil {
		return legacy.Text
	}
	return ""
}
