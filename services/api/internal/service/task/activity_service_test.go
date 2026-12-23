// Package tasksvc_test contains unit tests for the task activity service.
// Tests use in-memory fake repositories and do not require any infrastructure.
package tasksvc_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	activitydom "github.com/Paca-AI/api/internal/domain/activity"
	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	projectdom "github.com/Paca-AI/api/internal/domain/project"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
	userdom "github.com/Paca-AI/api/internal/domain/user"
	activitysvc "github.com/Paca-AI/api/internal/service/activity"
	tasksvc "github.com/Paca-AI/api/internal/service/task"
)

// ---------------------------------------------------------------------------
// Fakes
// ---------------------------------------------------------------------------

// fakeCommentActivityRepo holds the tasks ActivitySvc checks project
// ownership against, plus the shared in-memory activity log behind it.
type fakeCommentActivityRepo struct {
	tasks map[uuid.UUID]*taskdom.Task
	log   *activitysvc.MemoryRepository
}

func newFakeCommentActivityRepo() *fakeCommentActivityRepo {
	return &fakeCommentActivityRepo{
		tasks: make(map[uuid.UUID]*taskdom.Task),
		log:   activitysvc.NewMemoryRepository(),
	}
}

func (r *fakeCommentActivityRepo) FindTaskByID(_ context.Context, id uuid.UUID) (*taskdom.Task, error) {
	e, ok := r.tasks[id]
	if !ok {
		return nil, taskdom.ErrTaskNotFound
	}
	return e, nil
}

// seed stores a in the activity log, under its task's project.
func (r *fakeCommentActivityRepo) seed(a *taskdom.Activity) {
	entityID := a.TaskID
	_ = r.log.Create(context.Background(), &activitydom.Activity{
		ID:           a.ID,
		ProjectID:    r.tasks[entityID].ProjectID,
		EntityType:   "task",
		EntityID:     &entityID,
		ActorID:      a.ActorID,
		ActivityType: string(a.ActivityType),
		Content:      a.Content,
	})
}

// count returns how many entries the activity log holds for the project.
func (r *fakeCommentActivityRepo) count(projectID uuid.UUID) int {
	items, _, _ := r.log.List(context.Background(), activitydom.ListFilter{ProjectID: projectID}, 1000)
	return len(items)
}

// find returns one entry from the activity log.
func (r *fakeCommentActivityRepo) find(id uuid.UUID) *activitydom.Activity {
	a, _ := r.log.FindByID(context.Background(), id)
	return a
}

// fakeCommentMemberRepo mirrors production FindMember semantics
// closely enough to exercise the unidentified-actor branch: the
// userdom.SystemActorUserID identity (with no agentID) is never itself a
// project member, exactly like the real repository.
type fakeCommentMemberRepo struct {
	// membersByUser maps a user UUID to the ProjectMember it resolves to.
	// Any user UUID not present here (other than the system actor) simulates
	// a genuine "not a member of this project" case.
	membersByUser map[uuid.UUID]*projectdom.ProjectMember
}

func (r *fakeCommentMemberRepo) FindMember(_ context.Context, _ uuid.UUID, actorID uuid.UUID) (*projectdom.ProjectMember, error) {
	if actorID == userdom.SystemActorUserID {
		// Matches production: the system/agent-bot identity is never itself
		// a project member.
		return nil, projectdom.ErrMemberNotFound
	}
	if m, ok := r.membersByUser[actorID]; ok {
		return m, nil
	}
	return nil, projectdom.ErrMemberNotFound
}

// ListAllMembers lets the activity service resolve an @username typed as
// plain text, the way the real repository does.
func (r *fakeCommentMemberRepo) ListAllMembers(context.Context, uuid.UUID) ([]*projectdom.ProjectMember, error) {
	members := make([]*projectdom.ProjectMember, 0, len(r.membersByUser))
	for _, m := range r.membersByUser {
		members = append(members, m)
	}
	return members, nil
}

// fakeAgentTrigger records TriggerCommentMention invocations so tests can
// assert whether an agent conversation was (or wasn't) started.
type fakeAgentTrigger struct {
	calls    []uuid.UUID // agentID passed on each call
	messages []string    // message passed on each call
}

func (f *fakeAgentTrigger) TriggerCommentMention(_ context.Context, _, agentID, _, _, _ uuid.UUID, message string) (*agentdom.AgentConversation, error) {
	f.calls = append(f.calls, agentID)
	f.messages = append(f.messages, message)
	return &agentdom.AgentConversation{ID: uuid.New()}, nil
}

// fakeAgentLookup serves agent settings by agent id.
type fakeAgentLookup struct {
	agents map[uuid.UUID]*agentdom.Agent
	err    error // returned instead of a result when set
}

func (f *fakeAgentLookup) FindAgentByID(_ context.Context, id uuid.UUID) (*agentdom.Agent, error) {
	if f.err != nil {
		return nil, f.err
	}
	if a, ok := f.agents[id]; ok {
		return a, nil
	}
	return nil, agentdom.ErrAgentNotFound
}

// fakeMemberByID serves project members by project_members id (task
// assignees), separately from fakeCommentMemberRepo's by-user lookup.
type fakeMemberByID struct {
	members map[uuid.UUID]*projectdom.ProjectMember
}

func (f *fakeMemberByID) FindMemberByID(_ context.Context, id uuid.UUID) (*projectdom.ProjectMember, error) {
	if m, ok := f.members[id]; ok {
		return m, nil
	}
	return nil, projectdom.ErrMemberNotFound
}

// fakePendingComments is an in-memory agentdom.PendingCommentTriggerRepository
// with the same append semantics as the Postgres one.
type fakePendingComments struct {
	rows map[[2]uuid.UUID]*agentdom.PendingCommentTrigger
	// afterListDue, when set, runs once right after ListDue took its
	// snapshot: the moment a concurrent comment would land.
	afterListDue func()
}

func newFakePendingComments() *fakePendingComments {
	return &fakePendingComments{rows: map[[2]uuid.UUID]*agentdom.PendingCommentTrigger{}}
}

func (f *fakePendingComments) Append(_ context.Context, p *agentdom.PendingCommentTrigger) error {
	key := [2]uuid.UUID{p.AgentID, p.TaskID}
	if cur, ok := f.rows[key]; ok {
		if cur.LastCommentID == p.LastCommentID {
			return nil
		}
		cur.ActorMemberID = p.ActorMemberID
		cur.LastCommentID = p.LastCommentID
		cur.CommentCount++
		cur.Message += "\n\n" + p.Message
		return nil
	}
	cp := *p
	f.rows[key] = &cp
	return nil
}

func (f *fakePendingComments) ListDue(_ context.Context, now time.Time, limit int) ([]*agentdom.PendingCommentTrigger, error) {
	var out []*agentdom.PendingCommentTrigger
	for _, p := range f.rows {
		if !p.FireAt.After(now) && len(out) < limit {
			cp := *p
			out = append(out, &cp)
		}
	}
	if hook := f.afterListDue; hook != nil {
		f.afterListDue = nil
		hook()
	}
	return out, nil
}

func (f *fakePendingComments) Claim(_ context.Context, agentID, taskID, lastCommentID uuid.UUID) (bool, error) {
	key := [2]uuid.UUID{agentID, taskID}
	row, ok := f.rows[key]
	if !ok || row.LastCommentID != lastCommentID {
		return false, nil
	}
	delete(f.rows, key)
	return true, nil
}

func textCommentContent(text string) json.RawMessage {
	b, _ := json.Marshal([]map[string]any{{
		"type":    "paragraph",
		"content": []map[string]any{{"type": "text", "text": text}},
	}})
	return b
}

// assignedCommentFixture wires an ActivitySvc with one task, one human
// member who comments on it, and one agent assigned to it whose settings
// the test controls.
type assignedCommentFixture struct {
	svc       *tasksvc.ActivitySvc
	trigger   *fakeAgentTrigger
	pending   *fakePendingComments
	agent     *agentdom.Agent                         // the assigned agent's settings
	task      *taskdom.Task                           // the task commented on
	byUser    map[uuid.UUID]*projectdom.ProjectMember // comment authors by account id
	byID      map[uuid.UUID]*projectdom.ProjectMember // the same members by member id
	agents    *fakeAgentLookup
	taskID    uuid.UUID
	projectID uuid.UUID
	humanID   uuid.UUID // account id of the commenting person
	agentID   uuid.UUID
	now       time.Time

	humanMemberID uuid.UUID // the commenting person's project member id
}

func newAssignedCommentFixture(t *testing.T, agent *agentdom.Agent) *assignedCommentFixture {
	t.Helper()
	repo := newFakeCommentActivityRepo()
	f := &assignedCommentFixture{
		trigger:   &fakeAgentTrigger{},
		pending:   newFakePendingComments(),
		taskID:    uuid.New(),
		projectID: uuid.New(),
		humanID:   uuid.New(),
		agentID:   uuid.New(),
		now:       time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC),
	}
	humanMemberID := uuid.New()
	f.humanMemberID = humanMemberID
	agentMemberID := uuid.New()
	agent.ID = f.agentID
	f.agent = agent
	f.task = &taskdom.Task{ID: f.taskID, ProjectID: f.projectID, AssigneeIDs: []uuid.UUID{agentMemberID, humanMemberID}}
	repo.tasks[f.taskID] = f.task
	human := &projectdom.ProjectMember{ID: humanMemberID, MemberType: "human"}
	agentMember := &projectdom.ProjectMember{ID: agentMemberID, MemberType: "agent", AgentID: &f.agentID}
	f.byUser = map[uuid.UUID]*projectdom.ProjectMember{
		f.humanID: human,
		f.agentID: agentMember,
	}
	memberRepo := &fakeCommentMemberRepo{membersByUser: f.byUser}
	f.byID = map[uuid.UUID]*projectdom.ProjectMember{
		humanMemberID: human,
		agentMemberID: agentMember,
	}
	byID := &fakeMemberByID{members: f.byID}
	f.agents = &fakeAgentLookup{agents: map[uuid.UUID]*agentdom.Agent{f.agentID: agent}}
	agents := f.agents
	f.svc = tasksvc.NewActivityService(activitysvc.New(repo.log, memberRepo, nil), repo, memberRepo).
		WithAgentTrigger(f.trigger).
		WithAssignedCommentTriggers(agents, byID, f.pending).
		WithClock(func() time.Time { return f.now })
	return f
}

// comment posts a comment and then delivers it the way
// worker.AssignedCommentConsumer does once it reads the comment's event.
func (f *assignedCommentFixture) comment(t *testing.T, actorID uuid.UUID, content json.RawMessage) *taskdom.Activity {
	t.Helper()
	a, err := f.svc.AddComment(context.Background(), taskdom.AddCommentInput{
		TaskID: f.taskID, ProjectID: f.projectID, ActorID: actorID, Content: content,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	f.deliver(t, a)
	return a
}

func (f *assignedCommentFixture) deliver(t *testing.T, a *taskdom.Activity) {
	t.Helper()
	if _, err := f.svc.HandleAssignedComment(context.Background(), f.projectID, f.taskID, a.ID, *a.ActorID, a.Content); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// fire runs the sweep the consumer runs, and returns how many batches it
// started.
func (f *assignedCommentFixture) fire(t *testing.T) int {
	t.Helper()
	n, err := f.svc.FireDuePendingCommentTriggers(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	return n
}

// teamMentionContent builds BlockNote block content embedding a single
// @-mention whose id is mentionedID, matching the shape ExtractTeamMentionsFromBlocks parses.
func teamMentionContent(mentionedID uuid.UUID) json.RawMessage {
	blocks := []map[string]any{
		{
			"type": "paragraph",
			"content": []map[string]any{
				{
					"type": "teamMention",
					"props": map[string]any{
						"id":   mentionedID.String(),
						"name": "bot",
					},
				},
			},
		},
	}
	b, _ := json.Marshal(blocks)
	return b
}

func validCommentContent() json.RawMessage {
	return json.RawMessage(`[{"type":"paragraph","content":[{"type":"text","text":"hello"}]}]`)
}

// ---------------------------------------------------------------------------
// AddComment
// ---------------------------------------------------------------------------

func TestActivitySvc_AddComment_UnidentifiedSystemActor_ReturnsClearError(t *testing.T) {
	repo := newFakeCommentActivityRepo()
	taskID := uuid.New()
	projectID := uuid.New()
	repo.tasks[taskID] = &taskdom.Task{ID: taskID, ProjectID: projectID}
	memberRepo := &fakeCommentMemberRepo{membersByUser: map[uuid.UUID]*projectdom.ProjectMember{}}
	svc := tasksvc.NewActivityService(activitysvc.New(repo.log, memberRepo, nil), repo, memberRepo)

	_, err := svc.AddComment(context.Background(), taskdom.AddCommentInput{
		TaskID:    taskID,
		ProjectID: projectID,
		ActorID:   userdom.SystemActorUserID, // the built-in system actor
		Content:   validCommentContent(),
	})

	if !errors.Is(err, taskdom.ErrCommentActorUnidentified) {
		t.Fatalf("expected ErrCommentActorUnidentified, got %v", err)
	}
	if errors.Is(err, projectdom.ErrMemberNotFound) {
		t.Errorf("clear error should not also satisfy errors.Is(ErrMemberNotFound); callers must not accidentally treat this as the generic not-a-member case")
	}
}

func TestActivitySvc_AddComment_GenuineNonMember_ReturnsMemberNotFound(t *testing.T) {
	repo := newFakeCommentActivityRepo()
	taskID := uuid.New()
	projectID := uuid.New()
	repo.tasks[taskID] = &taskdom.Task{ID: taskID, ProjectID: projectID}
	memberRepo := &fakeCommentMemberRepo{membersByUser: map[uuid.UUID]*projectdom.ProjectMember{}}
	svc := tasksvc.NewActivityService(activitysvc.New(repo.log, memberRepo, nil), repo, memberRepo)

	realUserID := uuid.New() // a real human, just not a member of this project

	_, err := svc.AddComment(context.Background(), taskdom.AddCommentInput{
		TaskID:    taskID,
		ProjectID: projectID,
		ActorID:   realUserID,
		Content:   validCommentContent(),
	})

	if !errors.Is(err, projectdom.ErrMemberNotFound) {
		t.Fatalf("expected ErrMemberNotFound for a genuine non-member, got %v", err)
	}
	if errors.Is(err, taskdom.ErrCommentActorUnidentified) {
		t.Errorf("a genuine non-member should not be rewrapped as ErrCommentActorUnidentified")
	}
}

func TestActivitySvc_AddComment_ResolvedMember_Succeeds(t *testing.T) {
	repo := newFakeCommentActivityRepo()
	taskID := uuid.New()
	projectID := uuid.New()
	repo.tasks[taskID] = &taskdom.Task{ID: taskID, ProjectID: projectID}
	memberID := uuid.New()
	actorID := uuid.New()
	memberRepo := &fakeCommentMemberRepo{membersByUser: map[uuid.UUID]*projectdom.ProjectMember{
		actorID: {ID: memberID, MemberType: "human"},
	}}
	svc := tasksvc.NewActivityService(activitysvc.New(repo.log, memberRepo, nil), repo, memberRepo)

	a, err := svc.AddComment(context.Background(), taskdom.AddCommentInput{
		TaskID:    taskID,
		ProjectID: projectID,
		ActorID:   actorID,
		Content:   validCommentContent(),
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if a.ActorID == nil || *a.ActorID != memberID {
		t.Errorf("expected comment actor_id %s, got %v", memberID, a.ActorID)
	}
}

// ---------------------------------------------------------------------------
// AddComment: agent self-mention guard
// ---------------------------------------------------------------------------

// TestActivitySvc_AddComment_AgentSelfMention_DoesNotRetrigger pins the guard
// that prevents the #354 production incident: an agent re-reading its own
// prior comment and treating an embedded @mention of itself as a fresh
// instruction, spawning a new conversation for itself with no cooldown
// anywhere in the trigger path to break the resulting loop.
func TestActivitySvc_AddComment_AgentSelfMention_DoesNotRetrigger(t *testing.T) {
	repo := newFakeCommentActivityRepo()
	taskID := uuid.New()
	projectID := uuid.New()
	repo.tasks[taskID] = &taskdom.Task{ID: taskID, ProjectID: projectID}
	agentMemberID := uuid.New() // same agent posts the comment and is mentioned in it
	memberRepo := &fakeCommentMemberRepo{membersByUser: map[uuid.UUID]*projectdom.ProjectMember{
		agentMemberID: {ID: agentMemberID, MemberType: "agent"},
	}}
	trigger := &fakeAgentTrigger{}
	svc := tasksvc.NewActivityService(activitysvc.New(repo.log, memberRepo, nil), repo, memberRepo).WithAgentTrigger(trigger)

	_, err := svc.AddComment(context.Background(), taskdom.AddCommentInput{
		TaskID:    taskID,
		ProjectID: projectID,
		ActorID:   agentMemberID,
		Content:   teamMentionContent(agentMemberID),
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(trigger.calls) != 0 {
		t.Errorf("agent mentioning itself should not retrigger a conversation, got %d call(s): %v", len(trigger.calls), trigger.calls)
	}
}

// TestActivitySvc_AddComment_MentioningDifferentAgent_Triggers is the
// positive control for the self-mention guard above: a mention of a
// different agent must still start a conversation as before.
func TestActivitySvc_AddComment_MentioningDifferentAgent_Triggers(t *testing.T) {
	repo := newFakeCommentActivityRepo()
	taskID := uuid.New()
	projectID := uuid.New()
	repo.tasks[taskID] = &taskdom.Task{ID: taskID, ProjectID: projectID}
	posterAgentID := uuid.New()
	mentionedAgentID := uuid.New()
	memberRepo := &fakeCommentMemberRepo{membersByUser: map[uuid.UUID]*projectdom.ProjectMember{
		posterAgentID:    {ID: posterAgentID, MemberType: "agent"},
		mentionedAgentID: {ID: mentionedAgentID, MemberType: "agent", AgentID: &mentionedAgentID},
	}}
	trigger := &fakeAgentTrigger{}
	svc := tasksvc.NewActivityService(activitysvc.New(repo.log, memberRepo, nil), repo, memberRepo).WithAgentTrigger(trigger)

	_, err := svc.AddComment(context.Background(), taskdom.AddCommentInput{
		TaskID:    taskID,
		ProjectID: projectID,
		ActorID:   posterAgentID,
		Content:   teamMentionContent(mentionedAgentID),
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(trigger.calls) != 1 || trigger.calls[0] != mentionedAgentID {
		t.Errorf("expected exactly one trigger call for agent %s, got %v", mentionedAgentID, trigger.calls)
	}
}

// ---------------------------------------------------------------------------
// UpdateComment / DeleteComment
// ---------------------------------------------------------------------------

func TestActivitySvc_UpdateComment_UnidentifiedSystemActor_ReturnsClearError(t *testing.T) {
	repo := newFakeCommentActivityRepo()
	commentID := uuid.New()
	taskID := uuid.New()
	projectID := uuid.New()
	existingAuthor := uuid.New()
	repo.tasks[taskID] = &taskdom.Task{ID: taskID, ProjectID: projectID}
	repo.seed(&taskdom.Activity{
		ID:           commentID,
		TaskID:       taskID,
		ActivityType: taskdom.ActivityTypeComment,
		ActorID:      &existingAuthor,
		Content:      validCommentContent(),
	})
	memberRepo := &fakeCommentMemberRepo{membersByUser: map[uuid.UUID]*projectdom.ProjectMember{}}
	svc := tasksvc.NewActivityService(activitysvc.New(repo.log, memberRepo, nil), repo, memberRepo)

	_, err := svc.UpdateComment(context.Background(), commentID, projectID, taskID, userdom.SystemActorUserID, validCommentContent())

	if !errors.Is(err, taskdom.ErrCommentActorUnidentified) {
		t.Fatalf("expected ErrCommentActorUnidentified, got %v", err)
	}
}

func TestActivitySvc_DeleteComment_UnidentifiedSystemActor_ReturnsClearError(t *testing.T) {
	repo := newFakeCommentActivityRepo()
	commentID := uuid.New()
	taskID := uuid.New()
	projectID := uuid.New()
	existingAuthor := uuid.New()
	repo.tasks[taskID] = &taskdom.Task{ID: taskID, ProjectID: projectID}
	repo.seed(&taskdom.Activity{
		ID:           commentID,
		TaskID:       taskID,
		ActivityType: taskdom.ActivityTypeComment,
		ActorID:      &existingAuthor,
		Content:      validCommentContent(),
	})
	memberRepo := &fakeCommentMemberRepo{membersByUser: map[uuid.UUID]*projectdom.ProjectMember{}}
	svc := tasksvc.NewActivityService(activitysvc.New(repo.log, memberRepo, nil), repo, memberRepo)

	err := svc.DeleteComment(context.Background(), commentID, projectID, taskID, userdom.SystemActorUserID)

	if !errors.Is(err, taskdom.ErrCommentActorUnidentified) {
		t.Fatalf("expected ErrCommentActorUnidentified, got %v", err)
	}
}

// ---------------------------------------------------------------------------
// Cross-project isolation tests (same bug class as GHSA-xwmv-9c7h-g947)
//
// Every activity/comment operation is authorized against the URL project,
// but the task/comment ID itself is caller-supplied. A member of project A
// must not be able to read or mutate project B's task activity by
// guessing/knowing its UUID.
// ---------------------------------------------------------------------------

func TestActivitySvc_ListActivities_WrongProject_ReturnsNotFound(t *testing.T) {
	repo := newFakeCommentActivityRepo()
	taskID := uuid.New()
	ownerProjectID := uuid.New()
	attackerProjectID := uuid.New()
	repo.tasks[taskID] = &taskdom.Task{ID: taskID, ProjectID: ownerProjectID}
	repo.seed(&taskdom.Activity{ID: uuid.New(), TaskID: taskID, ActivityType: taskdom.ActivityTypeTaskCreated})
	memberRepo := &fakeCommentMemberRepo{}
	svc := tasksvc.NewActivityService(activitysvc.New(repo.log, memberRepo, nil), repo, memberRepo)

	_, _, err := svc.ListActivities(context.Background(), attackerProjectID, taskID, nil, 10)
	if !errors.Is(err, taskdom.ErrTaskNotFound) {
		t.Fatalf("expected ErrTaskNotFound for cross-project ListActivities, got %v", err)
	}
}

func TestActivitySvc_AddComment_WrongProject_ReturnsNotFound(t *testing.T) {
	repo := newFakeCommentActivityRepo()
	taskID := uuid.New()
	ownerProjectID := uuid.New()
	attackerProjectID := uuid.New()
	repo.tasks[taskID] = &taskdom.Task{ID: taskID, ProjectID: ownerProjectID}
	actorID := uuid.New()
	memberRepo := &fakeCommentMemberRepo{membersByUser: map[uuid.UUID]*projectdom.ProjectMember{
		actorID: {ID: uuid.New(), MemberType: "human"},
	}}
	svc := tasksvc.NewActivityService(activitysvc.New(repo.log, memberRepo, nil), repo, memberRepo)

	// actorID is a legitimate member of attackerProjectID, but taskID
	// belongs to a different project — the comment must be rejected even
	// though the actor would resolve to a valid member.
	_, err := svc.AddComment(context.Background(), taskdom.AddCommentInput{
		TaskID:    taskID,
		ProjectID: attackerProjectID,
		ActorID:   actorID,
		Content:   validCommentContent(),
	})
	if !errors.Is(err, taskdom.ErrTaskNotFound) {
		t.Fatalf("expected ErrTaskNotFound for cross-project AddComment, got %v", err)
	}
	if repo.count(attackerProjectID) != 0 {
		t.Errorf("no comment should have been persisted, found %d activities", repo.count(attackerProjectID))
	}
}

func TestActivitySvc_UpdateComment_WrongProject_ReturnsNotFound(t *testing.T) {
	repo := newFakeCommentActivityRepo()
	commentID := uuid.New()
	taskID := uuid.New()
	ownerProjectID := uuid.New()
	attackerProjectID := uuid.New()
	author := uuid.New()
	repo.tasks[taskID] = &taskdom.Task{ID: taskID, ProjectID: ownerProjectID}
	repo.seed(&taskdom.Activity{
		ID:           commentID,
		TaskID:       taskID,
		ActivityType: taskdom.ActivityTypeComment,
		ActorID:      &author,
		Content:      validCommentContent(),
	})
	memberRepo := &fakeCommentMemberRepo{membersByUser: map[uuid.UUID]*projectdom.ProjectMember{
		author: {ID: author, MemberType: "human"},
	}}
	svc := tasksvc.NewActivityService(activitysvc.New(repo.log, memberRepo, nil), repo, memberRepo)

	_, err := svc.UpdateComment(context.Background(), commentID, attackerProjectID, taskID, author, validCommentContent())
	if !errors.Is(err, taskdom.ErrActivityNotFound) {
		t.Fatalf("expected ErrActivityNotFound for cross-project UpdateComment, got %v", err)
	}
	_, err = svc.UpdateComment(context.Background(), commentID, ownerProjectID, uuid.New(), author, validCommentContent())
	if !errors.Is(err, taskdom.ErrActivityNotFound) {
		t.Fatalf("expected ErrActivityNotFound for wrong-task UpdateComment, got %v", err)
	}
}

func TestActivitySvc_DeleteComment_WrongProject_ReturnsNotFound(t *testing.T) {
	repo := newFakeCommentActivityRepo()
	commentID := uuid.New()
	taskID := uuid.New()
	ownerProjectID := uuid.New()
	attackerProjectID := uuid.New()
	author := uuid.New()
	repo.tasks[taskID] = &taskdom.Task{ID: taskID, ProjectID: ownerProjectID}
	repo.seed(&taskdom.Activity{
		ID:           commentID,
		TaskID:       taskID,
		ActivityType: taskdom.ActivityTypeComment,
		ActorID:      &author,
		Content:      validCommentContent(),
	})
	memberRepo := &fakeCommentMemberRepo{membersByUser: map[uuid.UUID]*projectdom.ProjectMember{
		author: {ID: author, MemberType: "human"},
	}}
	svc := tasksvc.NewActivityService(activitysvc.New(repo.log, memberRepo, nil), repo, memberRepo)

	err := svc.DeleteComment(context.Background(), commentID, attackerProjectID, taskID, author)
	if !errors.Is(err, taskdom.ErrActivityNotFound) {
		t.Fatalf("expected ErrActivityNotFound for cross-project DeleteComment, got %v", err)
	}
	err = svc.DeleteComment(context.Background(), commentID, ownerProjectID, uuid.New(), author)
	if !errors.Is(err, taskdom.ErrActivityNotFound) {
		t.Fatalf("expected ErrActivityNotFound for wrong-task DeleteComment, got %v", err)
	}
	if repo.find(commentID).DeletedAt != nil {
		t.Error("comment must not be deleted by a cross-project request")
	}
}

// ---------------------------------------------------------------------------
// Assigned-comment trigger
// ---------------------------------------------------------------------------

func TestActivitySvc_AssignedComment_ZeroWindow_FiresOnTheNextSweep(t *testing.T) {
	f := newAssignedCommentFixture(t, &agentdom.Agent{AssignedCommentTrigger: true, AssignedCommentWindowMinutes: 0})

	f.comment(t, f.humanID, textCommentContent("please look at this"))

	// No time has to pass: the batch is due the moment it is queued.
	if n := f.fire(t); n != 1 {
		t.Fatalf("expected one batch fired, got %d", n)
	}
	if len(f.trigger.calls) != 1 || f.trigger.calls[0] != f.agentID {
		t.Fatalf("expected one trigger call for the assigned agent, got %v", f.trigger.calls)
	}
	if f.trigger.messages[0] != "please look at this" {
		t.Errorf("expected the comment text as message, got %q", f.trigger.messages[0])
	}
	if len(f.pending.rows) != 0 {
		t.Errorf("expected the fired row to be gone, got %d rows", len(f.pending.rows))
	}
}

func TestActivitySvc_AssignedComment_SettingOff_DoesNothing(t *testing.T) {
	f := newAssignedCommentFixture(t, &agentdom.Agent{AssignedCommentTrigger: false})

	f.comment(t, f.humanID, textCommentContent("hello"))

	if n := f.fire(t); n != 0 || len(f.trigger.calls) != 0 || len(f.pending.rows) != 0 {
		t.Errorf("expected no trigger and nothing queued, got fired=%d calls=%v rows=%d", n, f.trigger.calls, len(f.pending.rows))
	}
}

func TestActivitySvc_AssignedComment_CommentMentionDisabled_DoesNothing(t *testing.T) {
	none := []string{}
	f := newAssignedCommentFixture(t, &agentdom.Agent{AssignedCommentTrigger: true, AllowedTriggerTypes: &none})

	f.comment(t, f.humanID, textCommentContent("hello"))

	if n := f.fire(t); n != 0 || len(f.trigger.calls) != 0 || len(f.pending.rows) != 0 {
		t.Errorf("expected no trigger and nothing queued, got fired=%d calls=%v rows=%d", n, f.trigger.calls, len(f.pending.rows))
	}
}

func TestActivitySvc_AssignedComment_CommentByAgent_DoesNothing(t *testing.T) {
	f := newAssignedCommentFixture(t, &agentdom.Agent{AssignedCommentTrigger: true})

	// The agent's own reply must not retrigger it.
	f.comment(t, f.agentID, textCommentContent("done, see the PR"))

	if n := f.fire(t); n != 0 || len(f.trigger.calls) != 0 || len(f.pending.rows) != 0 {
		t.Errorf("expected no trigger and nothing queued, got fired=%d calls=%v rows=%d", n, f.trigger.calls, len(f.pending.rows))
	}
}

func TestActivitySvc_AssignedComment_CommentByServiceAccount_DoesNothing(t *testing.T) {
	f := newAssignedCommentFixture(t, &agentdom.Agent{AssignedCommentTrigger: true, AssignedCommentWindowMinutes: 2})
	botID, botMemberID := uuid.New(), uuid.New()
	bot := &projectdom.ProjectMember{ID: botMemberID, MemberType: "service_account"}
	f.byUser[botID] = bot
	f.byID[botMemberID] = bot

	// A bot posting through an API key is not a person.
	f.comment(t, botID, textCommentContent("build finished"))

	if len(f.trigger.calls) != 0 || len(f.pending.rows) != 0 {
		t.Errorf("expected no trigger and nothing queued, got calls=%v rows=%d", f.trigger.calls, len(f.pending.rows))
	}
}

func TestActivitySvc_AssignedComment_AlreadyMentioned_TriggersOnce(t *testing.T) {
	f := newAssignedCommentFixture(t, &agentdom.Agent{AssignedCommentTrigger: true, AssignedCommentWindowMinutes: 0})

	f.comment(t, f.humanID, teamMentionContent(f.agentID))

	if n := f.fire(t); n != 0 {
		t.Fatalf("expected nothing fired for a mentioned agent, got %d", n)
	}
	if len(f.trigger.calls) != 1 {
		t.Fatalf("expected exactly one trigger call (the mention), got %v", f.trigger.calls)
	}
	if len(f.pending.rows) != 0 {
		t.Errorf("expected nothing queued for a mentioned agent, got %d rows", len(f.pending.rows))
	}
}

// A comment addressed to another agent starts that agent through the mention
// path, and must not also start the agent assigned to the task.
func TestActivitySvc_AssignedComment_MentionsAnotherAgent_OnlyThatAgentStarts(t *testing.T) {
	f := newAssignedCommentFixture(t, &agentdom.Agent{AssignedCommentTrigger: true, AssignedCommentWindowMinutes: 0})
	reviewerID, reviewerMemberID := uuid.New(), uuid.New()
	reviewer := &projectdom.ProjectMember{ID: reviewerMemberID, MemberType: "agent", AgentID: &reviewerID}
	f.byUser[reviewerID] = reviewer
	f.byID[reviewerMemberID] = reviewer

	f.comment(t, f.humanID, teamMentionContent(reviewerID))

	if n := f.fire(t); n != 0 || len(f.pending.rows) != 0 {
		t.Fatalf("expected nothing queued for the assigned agent, got fired=%d rows=%d", n, len(f.pending.rows))
	}
	if len(f.trigger.calls) != 1 || f.trigger.calls[0] != reviewerID {
		t.Fatalf("expected one trigger call, for the mentioned agent, got %v", f.trigger.calls)
	}
}

// A comment addressed to a person is not for the assigned agent either.
func TestActivitySvc_AssignedComment_MentionsAPerson_DoesNothing(t *testing.T) {
	f := newAssignedCommentFixture(t, &agentdom.Agent{AssignedCommentTrigger: true, AssignedCommentWindowMinutes: 0})
	colleagueID, colleagueMemberID := uuid.New(), uuid.New()
	colleague := &projectdom.ProjectMember{ID: colleagueMemberID, MemberType: "human"}
	f.byUser[colleagueID] = colleague
	f.byID[colleagueMemberID] = colleague

	f.comment(t, f.humanID, teamMentionContent(colleagueID))

	if n := f.fire(t); n != 0 || len(f.trigger.calls) != 0 || len(f.pending.rows) != 0 {
		t.Errorf("expected no trigger and nothing queued, got fired=%d calls=%v rows=%d", n, f.trigger.calls, len(f.pending.rows))
	}
}

// An @username typed as text, not picked from the mention menu, is stored as
// a mention when it names a project member, so it counts like one.
func TestActivitySvc_AssignedComment_TypedMentionOfAMember_DoesNothing(t *testing.T) {
	f := newAssignedCommentFixture(t, &agentdom.Agent{AssignedCommentTrigger: true, AssignedCommentWindowMinutes: 0})
	colleagueID, colleagueMemberID := uuid.New(), uuid.New()
	colleague := &projectdom.ProjectMember{ID: colleagueMemberID, AccountID: colleagueID, UserID: colleagueID, MemberType: "human", Username: "ana"}
	f.byUser[colleagueID] = colleague
	f.byID[colleagueMemberID] = colleague

	f.comment(t, f.humanID, textCommentContent("@ana can you take a look?"))

	if n := f.fire(t); n != 0 || len(f.trigger.calls) != 0 || len(f.pending.rows) != 0 {
		t.Errorf("expected no trigger and nothing queued, got fired=%d calls=%v rows=%d", n, f.trigger.calls, len(f.pending.rows))
	}
}

// An @word that names nobody in the project is plain text: the comment is
// addressed to no one and still reaches the assigned agent.
func TestActivitySvc_AssignedComment_TypedAtWordNamingNobody_StillTriggers(t *testing.T) {
	f := newAssignedCommentFixture(t, &agentdom.Agent{AssignedCommentTrigger: true, AssignedCommentWindowMinutes: 0})

	f.comment(t, f.humanID, textCommentContent("fails with @nobody in the log"))

	if n := f.fire(t); n != 1 || len(f.trigger.calls) != 1 || f.trigger.calls[0] != f.agentID {
		t.Errorf("expected one trigger for the assigned agent, got fired=%d calls=%v", n, f.trigger.calls)
	}
}

// A comment with a mention leaves an open batch alone: the earlier comments
// in it were not addressed to anyone and still reach the assigned agent.
func TestActivitySvc_AssignedComment_MentionDuringTheWindow_KeepsTheBatch(t *testing.T) {
	f := newAssignedCommentFixture(t, &agentdom.Agent{AssignedCommentTrigger: true, AssignedCommentWindowMinutes: 2})
	colleagueID, colleagueMemberID := uuid.New(), uuid.New()
	colleague := &projectdom.ProjectMember{ID: colleagueMemberID, MemberType: "human"}
	f.byUser[colleagueID] = colleague
	f.byID[colleagueMemberID] = colleague

	f.comment(t, f.humanID, textCommentContent("first"))
	f.now = f.now.Add(30 * time.Second)
	f.comment(t, f.humanID, teamMentionContent(colleagueID))

	if len(f.pending.rows) != 1 {
		t.Fatalf("expected the first comment's batch to stay, got %d rows", len(f.pending.rows))
	}
	for _, row := range f.pending.rows {
		if row.CommentCount != 1 || row.Message != "first" {
			t.Errorf("expected only the first comment in the batch, got count=%d message=%q", row.CommentCount, row.Message)
		}
	}
}

func TestActivitySvc_AssignedComment_Window_BatchesAndFires(t *testing.T) {
	f := newAssignedCommentFixture(t, &agentdom.Agent{AssignedCommentTrigger: true, AssignedCommentWindowMinutes: 2})

	f.comment(t, f.humanID, textCommentContent("first"))
	f.now = f.now.Add(30 * time.Second)
	f.comment(t, f.humanID, textCommentContent("second"))

	if len(f.pending.rows) != 1 {
		t.Fatalf("expected one batched row, got %d", len(f.pending.rows))
	}
	for _, row := range f.pending.rows {
		if row.CommentCount != 2 || row.Message != "first\n\nsecond" {
			t.Errorf("expected both comments batched, got count=%d message=%q", row.CommentCount, row.Message)
		}
		if !row.FireAt.Equal(time.Date(2026, 11, 30, 12, 2, 0, 0, time.UTC)) {
			t.Errorf("expected fire_at fixed by the first comment, got %v", row.FireAt)
		}
	}

	// Still inside the window: nothing fires.
	f.now = f.now.Add(60 * time.Second)
	if n := f.fire(t); n != 0 || len(f.trigger.calls) != 0 {
		t.Fatalf("expected nothing due yet, got fired=%d calls=%v", n, f.trigger.calls)
	}

	// Window elapsed: one conversation carrying both comments, row gone.
	f.now = f.now.Add(60 * time.Second)
	if n := f.fire(t); n != 1 {
		t.Fatalf("expected one batch fired, got %d", n)
	}
	if len(f.trigger.calls) != 1 || f.trigger.calls[0] != f.agentID {
		t.Fatalf("expected one trigger call for the assigned agent, got %v", f.trigger.calls)
	}
	if f.trigger.messages[0] != "first\n\nsecond" {
		t.Errorf("expected both comments in the message, got %q", f.trigger.messages[0])
	}
	if len(f.pending.rows) != 0 {
		t.Errorf("expected the fired row to be deleted, got %d rows", len(f.pending.rows))
	}
}

func TestActivitySvc_AssignedComment_SameEventDeliveredTwice_IsQueuedOnce(t *testing.T) {
	f := newAssignedCommentFixture(t, &agentdom.Agent{AssignedCommentTrigger: true, AssignedCommentWindowMinutes: 2})

	a := f.comment(t, f.humanID, textCommentContent("hello"))
	// The stream is at-least-once: the same comment can arrive again.
	f.deliver(t, a)

	for _, row := range f.pending.rows {
		if row.CommentCount != 1 || row.Message != "hello" {
			t.Errorf("expected the comment recorded once, got count=%d message=%q", row.CommentCount, row.Message)
		}
	}
}

func TestActivitySvc_AssignedComment_LookupFailure_IsReturnedForRedelivery(t *testing.T) {
	f := newAssignedCommentFixture(t, &agentdom.Agent{AssignedCommentTrigger: true, AssignedCommentWindowMinutes: 2})
	a := &taskdom.Activity{ID: uuid.New(), ActorID: &f.humanMemberID, Content: textCommentContent("hello")}
	f.agents.err = errors.New("db down")

	_, err := f.svc.HandleAssignedComment(context.Background(), f.projectID, f.taskID, a.ID, *a.ActorID, a.Content)
	if err == nil {
		t.Fatal("expected the lookup failure to be returned, so the event is not acked")
	}

	// Delivered again once the database is back: the comment is queued.
	f.agents.err = nil
	f.deliver(t, a)
	if len(f.pending.rows) != 1 {
		t.Errorf("expected the redelivered comment to be queued, got %d rows", len(f.pending.rows))
	}
}

func TestActivitySvc_FireDue_CommentArrivingMidRun_IsKeptForNextRun(t *testing.T) {
	f := newAssignedCommentFixture(t, &agentdom.Agent{AssignedCommentTrigger: true, AssignedCommentWindowMinutes: 2})
	f.comment(t, f.humanID, textCommentContent("first"))
	f.now = f.now.Add(3 * time.Minute)
	// A second comment lands after the due rows were read but before the
	// batch is claimed: it must not be deleted unseen.
	f.pending.afterListDue = func() { f.comment(t, f.humanID, textCommentContent("late")) }

	if n := f.fire(t); n != 0 {
		t.Fatalf("expected the batch to be left alone, got %d fired", n)
	}
	if len(f.trigger.calls) != 0 || len(f.pending.rows) != 1 {
		t.Fatalf("expected no trigger and the row kept, got calls=%v rows=%d", f.trigger.calls, len(f.pending.rows))
	}

	if n := f.fire(t); n != 1 {
		t.Fatalf("expected the batch fired on the next run, got %d", n)
	}
	if len(f.trigger.messages) != 1 || f.trigger.messages[0] != "first\n\nlate" {
		t.Errorf("expected both comments in one conversation, got %q", f.trigger.messages)
	}
	if len(f.pending.rows) != 0 {
		t.Errorf("expected the fired row to be gone, got %d rows", len(f.pending.rows))
	}
}

func TestActivitySvc_FireDue_BatchReadByTwoReplicas_FiresOnce(t *testing.T) {
	f := newAssignedCommentFixture(t, &agentdom.Agent{AssignedCommentTrigger: true, AssignedCommentWindowMinutes: 2})
	f.comment(t, f.humanID, textCommentContent("hello"))
	f.now = f.now.Add(3 * time.Minute)
	// Another replica sweeps the same due row between this one's read and
	// its claim; nothing holds a lock between them.
	other := 0
	f.pending.afterListDue = func() { other = f.fire(t) }

	mine := f.fire(t)

	if mine+other != 1 || len(f.trigger.calls) != 1 {
		t.Errorf("expected the batch fired exactly once, got mine=%d other=%d calls=%v", mine, other, f.trigger.calls)
	}
}

func TestActivitySvc_FireDue_SettingTurnedOffDuringWindow_DropsBatch(t *testing.T) {
	f := newAssignedCommentFixture(t, &agentdom.Agent{AssignedCommentTrigger: true, AssignedCommentWindowMinutes: 2})
	f.comment(t, f.humanID, textCommentContent("hello"))
	f.agent.AssignedCommentTrigger = false
	f.now = f.now.Add(3 * time.Minute)

	if n := f.fire(t); n != 0 {
		t.Fatalf("expected nothing fired, got %d", n)
	}
	if len(f.trigger.calls) != 0 || len(f.pending.rows) != 0 {
		t.Errorf("expected no trigger and the batch dropped, got calls=%v rows=%d", f.trigger.calls, len(f.pending.rows))
	}
}

func TestActivitySvc_FireDue_CommentMentionDisabledDuringWindow_DropsBatch(t *testing.T) {
	f := newAssignedCommentFixture(t, &agentdom.Agent{AssignedCommentTrigger: true, AssignedCommentWindowMinutes: 2})
	f.comment(t, f.humanID, textCommentContent("hello"))
	none := []string{}
	f.agent.AllowedTriggerTypes = &none
	f.now = f.now.Add(3 * time.Minute)

	if n := f.fire(t); n != 0 {
		t.Fatalf("expected nothing fired, got %d", n)
	}
	if len(f.trigger.calls) != 0 || len(f.pending.rows) != 0 {
		t.Errorf("expected no trigger and the batch dropped, got calls=%v rows=%d", f.trigger.calls, len(f.pending.rows))
	}
}

func TestActivitySvc_FireDue_AgentUnassignedDuringWindow_DropsBatch(t *testing.T) {
	f := newAssignedCommentFixture(t, &agentdom.Agent{AssignedCommentTrigger: true, AssignedCommentWindowMinutes: 2})
	f.comment(t, f.humanID, textCommentContent("hello"))
	f.task.AssigneeIDs = f.task.AssigneeIDs[1:] // drops the agent, keeps the person
	f.now = f.now.Add(3 * time.Minute)

	if n := f.fire(t); n != 0 {
		t.Fatalf("expected nothing fired, got %d", n)
	}
	if len(f.trigger.calls) != 0 || len(f.pending.rows) != 0 {
		t.Errorf("expected no trigger and the batch dropped, got calls=%v rows=%d", f.trigger.calls, len(f.pending.rows))
	}
}
