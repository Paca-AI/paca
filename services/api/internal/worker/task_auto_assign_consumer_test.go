package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	notificationdom "github.com/Paca-AI/api/internal/domain/notification"
	projectdom "github.com/Paca-AI/api/internal/domain/project"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
	userdom "github.com/Paca-AI/api/internal/domain/user"
	"github.com/Paca-AI/api/internal/events"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
	"github.com/Paca-AI/api/internal/platform/jev"
	"github.com/Paca-AI/api/internal/platform/messaging"
	notificationsvc "github.com/Paca-AI/api/internal/service/notification"
	"github.com/Paca-AI/api/internal/transport/triggergate"
)

type fakeAutoAssignTaskService struct {
	task       *taskdom.Task
	lastUpdate *taskdom.UpdateTaskInput
	// beforeDecide, if set, runs against the live task immediately before
	// UpdateTaskAtomic's decide callback sees it — simulating a concurrent
	// write (e.g. a human's PATCH) that lands exactly once the "row lock"
	// is taken, i.e. after GetTask's earlier, now-stale read but before
	// decide's fresh one.
	beforeDecide func(task *taskdom.Task)
	// statuses backs GetTaskStatus; a status not listed is not found.
	statuses map[uuid.UUID]*taskdom.TaskStatus
	// updateErr, if set, fails UpdateTaskAtomic after decide has run, like a
	// write or commit that does not go through: nothing is stored.
	updateErr error
}

func (f *fakeAutoAssignTaskService) GetTaskStatus(_ context.Context, id uuid.UUID) (*taskdom.TaskStatus, error) {
	if st, ok := f.statuses[id]; ok {
		return st, nil
	}
	return nil, taskdom.ErrStatusNotFound
}

func (f *fakeAutoAssignTaskService) GetTask(_ context.Context, _, _ uuid.UUID) (*taskdom.Task, error) {
	cp := *f.task
	return &cp, nil
}

func (f *fakeAutoAssignTaskService) UpdateTaskAtomic(_ context.Context, _, _ uuid.UUID, decide func(current *taskdom.Task) (taskdom.UpdateTaskInput, bool)) (*taskdom.Task, error) {
	if f.beforeDecide != nil {
		f.beforeDecide(f.task)
	}
	current := *f.task
	in, ok := decide(&current)
	if !ok {
		return f.task, nil
	}
	if f.updateErr != nil {
		return nil, f.updateErr
	}
	f.lastUpdate = &in
	if in.AssigneeIDs != nil {
		f.task.AssigneeIDs = *in.AssigneeIDs
	}
	if in.AssignmentMode != nil {
		f.task.AssignmentMode = *in.AssignmentMode
	}
	return f.task, nil
}

type fakeMemberLister struct {
	members []*projectdom.ProjectMember
}

func (f *fakeMemberLister) CountMembers(context.Context, uuid.UUID, projectdom.MemberFilter) (int64, error) {
	return 0, nil
}

func (f *fakeMemberLister) ListMembers(context.Context, uuid.UUID, int, *string, projectdom.MemberFilter) ([]*projectdom.ProjectMember, bool, error) {
	return nil, false, nil
}

func (f *fakeMemberLister) ListAllMembers(_ context.Context, _ uuid.UUID) ([]*projectdom.ProjectMember, error) {
	return f.members, nil
}

type fakeProjectReader struct {
	project *projectdom.Project
}

func (f *fakeProjectReader) GetByID(_ context.Context, _ uuid.UUID) (*projectdom.Project, error) {
	return f.project, nil
}

func newTestAutoAssignConsumer(taskSvc taskAutoAssignTaskService, memberLister projectMemberLister, projectSvc projectSettingsReader) *TaskAutoAssignConsumer {
	return &TaskAutoAssignConsumer{
		taskService:  taskSvc,
		memberLister: memberLister,
		projectSvc:   projectSvc,
		// The consumer's default transport is SSRF-safe (netguard) and
		// rejects the loopback httptest.Servers these tests point
		// jev_base_url at — see WithHTTPClient.
		jevHTTPClient: &http.Client{Timeout: 5 * time.Second},
		log:           slog.Default(),
	}
}

// projectWithSettings returns a project with a configured Jev API key (so
// jev.ClientForProject resolves to an Enabled() client) and the given
// projects.settings["jev"] sub-object.
func projectWithSettings(t *testing.T, jevSettings map[string]any) *projectdom.Project {
	t.Helper()
	return &projectdom.Project{
		ID:              uuid.New(),
		Settings:        map[string]any{"jev": jevSettings},
		JevAPIKeySecret: "test-key",
	}
}

func TestAssigneeCandidates_FiltersToHumanScope(t *testing.T) {
	humanID, agentID := uuid.New(), uuid.New()
	members := []*projectdom.ProjectMember{
		{ID: humanID, MemberType: "human", FullName: "Alice"},
		{ID: agentID, MemberType: "agent", AgentName: "Bot"},
	}
	c := newTestAutoAssignConsumer(nil, &fakeMemberLister{members: members}, nil)

	all, err := c.assigneeCandidates(context.Background(), uuid.New(), projectdom.JevAutoAssignScopeAll)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(all) != 2 {
		t.Errorf("expected both members with scope=all, got %d", len(all))
	}

	humans, err := c.assigneeCandidates(context.Background(), uuid.New(), projectdom.JevAutoAssignScopeHuman)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(humans) != 1 || humans[0].ID != humanID {
		t.Errorf("expected only the human member with scope=human, got %v", humans)
	}
}

func TestProcessTask_NotEligibleWhenNotAutoMode(t *testing.T) {
	task := &taskdom.Task{ID: uuid.New(), AssignmentMode: taskdom.AssignmentModeManual}
	taskSvc := &fakeAutoAssignTaskService{task: task}
	project := projectWithSettings(t, map[string]any{})
	c := newTestAutoAssignConsumer(taskSvc, &fakeMemberLister{}, &fakeProjectReader{project: project})

	if err := c.processTask(context.Background(), uuid.New(), uuid.New(), uuid.Nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if taskSvc.lastUpdate != nil {
		t.Error("expected no UpdateTask call for a manual-mode task")
	}
}

func TestProcessTask_NotEligibleWhenAlreadyAssigned(t *testing.T) {
	task := &taskdom.Task{
		ID:             uuid.New(),
		AssignmentMode: taskdom.AssignmentModeAuto,
		AssigneeIDs:    []uuid.UUID{uuid.New()},
	}
	taskSvc := &fakeAutoAssignTaskService{task: task}
	project := projectWithSettings(t, map[string]any{})
	c := newTestAutoAssignConsumer(taskSvc, &fakeMemberLister{}, &fakeProjectReader{project: project})

	if err := c.processTask(context.Background(), uuid.New(), uuid.New(), uuid.Nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if taskSvc.lastUpdate != nil {
		t.Error("expected no UpdateTask call when already assigned — naturally idempotent, no retry")
	}
}

func TestProcessTask_UnconfiguredJevIsNoop(t *testing.T) {
	task := &taskdom.Task{ID: uuid.New(), AssignmentMode: taskdom.AssignmentModeAuto}
	taskSvc := &fakeAutoAssignTaskService{task: task}
	// No JevAPIKeySecret set — this project hasn't configured Jev.
	project := &projectdom.Project{ID: uuid.New()}
	c := newTestAutoAssignConsumer(taskSvc, &fakeMemberLister{}, &fakeProjectReader{project: project})

	if err := c.processTask(context.Background(), uuid.New(), uuid.New(), uuid.Nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if taskSvc.lastUpdate != nil {
		t.Error("expected no UpdateTask call when Jev isn't configured")
	}
}

// TestProcessTask_RecordsActivityOnSuccessfulAssignment is a regression test
// for the report that assigning a task to Auto mode never resulted in an
// assignment: with taskChangedFields now tracking assignment_mode changes
// (see task_handler.go), switching a task to Auto mode always publishes a
// task.updated event, which is what wakes this consumer up in the first
// place. This test then verifies the consumer's own write — which bypasses
// TaskHandler — records its own task.updated activity too, so the resulting
// assignment shows up in the task's activity feed.
func TestProcessTask_RecordsActivityOnSuccessfulAssignment(t *testing.T) {
	memberID := uuid.New()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		confidence := 0.9
		_ = json.NewEncoder(w).Encode(jev.Response{
			Answers: map[string]jev.Answer{
				"assignee": {Type: jev.TypeChoice, Choice: memberID.String(), Confidence: &confidence},
			},
		})
	}))
	defer srv.Close()

	taskID := uuid.New()
	task := &taskdom.Task{ID: taskID, AssignmentMode: taskdom.AssignmentModeAuto}
	taskSvc := &fakeAutoAssignTaskService{task: task}
	memberLister := &fakeMemberLister{members: []*projectdom.ProjectMember{
		{ID: memberID, MemberType: "human", FullName: "Alice"},
	}}
	project := &projectdom.Project{ID: uuid.New(), JevAPIKeySecret: "test-key", JevBaseURL: srv.URL}
	rec := &fakeActivityRecorder{}
	c := newTestAutoAssignConsumer(taskSvc, memberLister, &fakeProjectReader{project: project})
	c.activityRec = rec

	if err := c.processTask(context.Background(), uuid.New(), taskID, uuid.Nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if taskSvc.lastUpdate == nil || len(*taskSvc.lastUpdate.AssigneeIDs) != 1 || (*taskSvc.lastUpdate.AssigneeIDs)[0] != memberID {
		t.Fatalf("expected the task to be assigned to %s, got %+v", memberID, taskSvc.lastUpdate)
	}

	if len(rec.recorded) != 1 {
		t.Fatalf("expected exactly one recorded activity, got %d", len(rec.recorded))
	}
	got := rec.recorded[0]
	if got.TaskID != taskID || got.ActivityType != taskdom.ActivityTypeTaskUpdated {
		t.Fatalf("unexpected recorded activity: %+v", got)
	}
	if got.ActorID != nil {
		t.Errorf("expected a system-attributed activity (nil actor), got ActorID=%v", got.ActorID)
	}
	var payload struct {
		Changes []taskdom.FieldChange `json:"changes"`
	}
	if err := json.Unmarshal(got.Content, &payload); err != nil {
		t.Fatalf("could not decode activity content: %v", err)
	}
	if len(payload.Changes) != 1 || payload.Changes[0].Field != "assignee" {
		t.Fatalf("expected a single assignee change, got %+v", payload.Changes)
	}
}

// TestProcessTask_LowConfidenceRevertsToManualAndRecordsActivity is a
// regression test for the report that a low-confidence Jev pick left the
// task stuck showing "Auto" with no assignee and no visible explanation:
// the consumer should revert AssignmentMode to "manual" (so the UI renders
// a plain unassigned task, not a perpetually-pending "Auto" one) and record
// an ActivityTypeAutoAssignSkipped entry explaining why.
func TestProcessTask_LowConfidenceRevertsToManualAndRecordsActivity(t *testing.T) {
	memberID := uuid.New()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		confidence := 0.34
		_ = json.NewEncoder(w).Encode(jev.Response{
			Answers: map[string]jev.Answer{
				"assignee": {Type: jev.TypeChoice, Choice: memberID.String(), Confidence: &confidence},
			},
		})
	}))
	defer srv.Close()

	taskID := uuid.New()
	task := &taskdom.Task{ID: taskID, AssignmentMode: taskdom.AssignmentModeAuto}
	taskSvc := &fakeAutoAssignTaskService{task: task}
	memberLister := &fakeMemberLister{members: []*projectdom.ProjectMember{
		{ID: memberID, MemberType: "human", FullName: "Alice"},
	}}
	project := &projectdom.Project{ID: uuid.New(), JevAPIKeySecret: "test-key", JevBaseURL: srv.URL}
	rec := &fakeActivityRecorder{}
	c := newTestAutoAssignConsumer(taskSvc, memberLister, &fakeProjectReader{project: project})
	c.activityRec = rec

	if err := c.processTask(context.Background(), uuid.New(), taskID, uuid.Nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if taskSvc.lastUpdate == nil || taskSvc.lastUpdate.AssignmentMode == nil ||
		*taskSvc.lastUpdate.AssignmentMode != taskdom.AssignmentModeManual {
		t.Fatalf("expected AssignmentMode reverted to manual, got %+v", taskSvc.lastUpdate)
	}
	if taskSvc.lastUpdate.AssigneeIDs != nil {
		t.Errorf("expected AssigneeIDs left untouched, got %+v", *taskSvc.lastUpdate.AssigneeIDs)
	}

	if len(rec.recorded) != 1 {
		t.Fatalf("expected exactly one recorded activity, got %d", len(rec.recorded))
	}
	got := rec.recorded[0]
	if got.TaskID != taskID || got.ActivityType != taskdom.ActivityTypeAutoAssignSkipped {
		t.Fatalf("unexpected recorded activity: %+v", got)
	}
	if got.ActorID != nil {
		t.Errorf("expected a system-attributed activity (nil actor), got ActorID=%v", got.ActorID)
	}
	var payload struct {
		Reason     string  `json:"reason"`
		Confidence float64 `json:"confidence"`
		Threshold  float64 `json:"threshold"`
	}
	if err := json.Unmarshal(got.Content, &payload); err != nil {
		t.Fatalf("could not decode activity content: %v", err)
	}
	if payload.Reason != "low_confidence" || payload.Confidence != 0.34 || payload.Threshold != assigneeConfidenceThreshold {
		t.Fatalf("unexpected activity content: %+v", payload)
	}
}

// TestProcessTask_NoSuitableCandidateLeavesUnassigned verifies a confident
// "nobody fits" answer never assigns anyone: the task reverts to manual and
// the skip is recorded with its own reason.
func TestProcessTask_NoSuitableCandidateLeavesUnassigned(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		confidence := 0.9
		_ = json.NewEncoder(w).Encode(jev.Response{
			Answers: map[string]jev.Answer{
				"assignee": {Type: jev.TypeChoice, Choice: noneChoiceKey, Confidence: &confidence},
			},
		})
	}))
	defer srv.Close()

	taskID := uuid.New()
	taskSvc := &fakeAutoAssignTaskService{task: &taskdom.Task{ID: taskID, AssignmentMode: taskdom.AssignmentModeAuto}}
	memberLister := &fakeMemberLister{members: []*projectdom.ProjectMember{
		{ID: uuid.New(), MemberType: "human", FullName: "Alice"},
	}}
	project := &projectdom.Project{ID: uuid.New(), JevAPIKeySecret: "test-key", JevBaseURL: srv.URL}
	rec := &fakeActivityRecorder{}
	c := newTestAutoAssignConsumer(taskSvc, memberLister, &fakeProjectReader{project: project})
	c.activityRec = rec

	if err := c.processTask(context.Background(), uuid.New(), taskID, uuid.Nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if taskSvc.lastUpdate == nil || taskSvc.lastUpdate.AssigneeIDs != nil ||
		taskSvc.lastUpdate.AssignmentMode == nil || *taskSvc.lastUpdate.AssignmentMode != taskdom.AssignmentModeManual {
		t.Fatalf("expected a revert to manual with no assignee, got %+v", taskSvc.lastUpdate)
	}
	if len(rec.recorded) != 1 || rec.recorded[0].ActivityType != taskdom.ActivityTypeAutoAssignSkipped {
		t.Fatalf("expected one skipped activity, got %+v", rec.recorded)
	}
	var payload struct {
		Reason string `json:"reason"`
	}
	_ = json.Unmarshal(rec.recorded[0].Content, &payload)
	if payload.Reason != "no_suitable_candidate" {
		t.Errorf("expected reason no_suitable_candidate, got %q", payload.Reason)
	}
}

// TestProcessTask_DoesNotOverwriteConcurrentHumanAssignment is a regression
// test for the race UpdateTaskAtomic exists to close: a human manually
// assigning the task while the Jev call above is in flight must never be
// silently overwritten by a Jev decision that was only ever valid against
// the task's state from before that assignment happened.
func TestProcessTask_DoesNotOverwriteConcurrentHumanAssignment(t *testing.T) {
	memberID := uuid.New()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		confidence := 0.9
		_ = json.NewEncoder(w).Encode(jev.Response{
			Answers: map[string]jev.Answer{
				"assignee": {Type: jev.TypeChoice, Choice: memberID.String(), Confidence: &confidence},
			},
		})
	}))
	defer srv.Close()

	taskID := uuid.New()
	humanPickID := uuid.New()
	task := &taskdom.Task{ID: taskID, AssignmentMode: taskdom.AssignmentModeAuto}
	taskSvc := &fakeAutoAssignTaskService{task: task}
	// Simulates a human manually assigning the task via an ordinary PATCH
	// while the Jev call (srv, above) is in flight — by the time
	// UpdateTaskAtomic's decide runs (the row is now "locked"), the task is
	// no longer eligible.
	taskSvc.beforeDecide = func(current *taskdom.Task) {
		current.AssignmentMode = taskdom.AssignmentModeManual
		current.AssigneeIDs = []uuid.UUID{humanPickID}
	}
	memberLister := &fakeMemberLister{members: []*projectdom.ProjectMember{
		{ID: memberID, MemberType: "human", FullName: "Alice"},
	}}
	project := &projectdom.Project{ID: uuid.New(), JevAPIKeySecret: "test-key", JevBaseURL: srv.URL}
	rec := &fakeActivityRecorder{}
	c := newTestAutoAssignConsumer(taskSvc, memberLister, &fakeProjectReader{project: project})
	c.activityRec = rec

	if err := c.processTask(context.Background(), uuid.New(), taskID, uuid.Nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if taskSvc.lastUpdate != nil {
		t.Fatalf("expected no write once the task is no longer eligible, got %+v", taskSvc.lastUpdate)
	}
	if task.AssignmentMode != taskdom.AssignmentModeManual || len(task.AssigneeIDs) != 1 || task.AssigneeIDs[0] != humanPickID {
		t.Fatalf("expected the human's concurrent assignment to survive untouched, got mode=%v assignees=%v", task.AssignmentMode, task.AssigneeIDs)
	}
	if len(rec.recorded) != 0 {
		t.Fatalf("expected no activity recorded once the task is no longer eligible, got %+v", rec.recorded)
	}
}

// A draft (a task in a refinement-category status) has not been approved, so
// auto-assign leaves it alone: picking an agent would start work nobody has
// signed off. The task stays in auto mode, so the update that approves it
// (moving it out of Refinement) is what assigns it.
func TestProcessTask_SkipsDraftsInRefinement(t *testing.T) {
	var jevCalls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		jevCalls++
		confidence := 0.9
		_ = json.NewEncoder(w).Encode(jev.Response{Answers: map[string]jev.Answer{
			"assignee": {Type: jev.TypeChoice, Choice: uuid.New().String(), Confidence: &confidence},
		}})
	}))
	defer srv.Close()

	statusID := uuid.New()
	task := &taskdom.Task{ID: uuid.New(), AssignmentMode: taskdom.AssignmentModeAuto, StatusID: &statusID}
	taskSvc := &fakeAutoAssignTaskService{task: task, statuses: map[uuid.UUID]*taskdom.TaskStatus{
		statusID: {ID: statusID, Category: taskdom.StatusCategoryRefinement},
	}}
	members := &fakeMemberLister{members: []*projectdom.ProjectMember{{ID: uuid.New(), MemberType: "agent", AgentName: "Dev"}}}
	project := &projectdom.Project{ID: uuid.New(), JevAPIKeySecret: "test-key", JevBaseURL: srv.URL}
	c := newTestAutoAssignConsumer(taskSvc, members, &fakeProjectReader{project: project})

	if err := c.processTask(context.Background(), uuid.New(), task.ID, uuid.Nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if taskSvc.lastUpdate != nil {
		t.Errorf("expected a draft to be left unassigned, got update %+v", taskSvc.lastUpdate)
	}
	if jevCalls != 0 {
		t.Errorf("expected no Jev call for a draft, got %d", jevCalls)
	}
}

// autoAssignRun is a consumer on a real (in-memory) Valkey, with a task in
// auto mode and one candidate that a fake Jev answers about.
type autoAssignRun struct {
	consumer  *TaskAutoAssignConsumer
	client    *redis.Client
	taskSvc   *fakeAutoAssignTaskService
	projectID uuid.UUID
	memberID  uuid.UUID
}

// newAutoAssignRun returns a run where Jev answers choice with confidence; an
// empty choice means "pick the candidate".
func newAutoAssignRun(t *testing.T, member *projectdom.ProjectMember, choice string, confidence float64) *autoAssignRun {
	t.Helper()
	if choice == "" {
		choice = member.ID.String()
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(jev.Response{Answers: map[string]jev.Answer{
			"assignee": {Type: jev.TypeChoice, Choice: choice, Confidence: &confidence},
		}})
	}))
	t.Cleanup(srv.Close)
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	taskSvc := &fakeAutoAssignTaskService{task: &taskdom.Task{ID: uuid.New(), AssignmentMode: taskdom.AssignmentModeAuto}}
	project := &projectdom.Project{ID: uuid.New(), JevAPIKeySecret: "test-key", JevBaseURL: srv.URL}
	c := newTestAutoAssignConsumer(taskSvc, &fakeMemberLister{members: []*projectdom.ProjectMember{member}}, &fakeProjectReader{project: project})
	c.client = client
	c.groupName = taskAutoAssignConsumerGroup
	c.publisher = messaging.NewPublisher(client, discardLogger())
	return &autoAssignRun{consumer: c, client: client, taskSvc: taskSvc, projectID: project.ID, memberID: member.ID}
}

const setToAuto = `{"changes":[{"field":"assignment_mode","old":"manual","new":"auto"}]}`

// deliver hands the consumer the task.updated entry that switched the run's task
// to auto, with attribution ("actor_id", "origin") beside the payload as on the
// real stream.
func (r *autoAssignRun) deliver(t *testing.T, attribution ...map[string]any) {
	t.Helper()
	r.deliverEntry(t, taskdom.ActivityTypeTaskUpdated, setToAuto, attribution...)
}

func (r *autoAssignRun) deliverEntry(t *testing.T, activityType taskdom.ActivityType, content string, attribution ...map[string]any) {
	t.Helper()
	raw, err := json.Marshal(taskActivityStreamPayload{
		TaskID:       r.taskSvc.task.ID.String(),
		ProjectID:    r.projectID.String(),
		ActivityType: string(activityType),
		Content:      content,
	})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	values := map[string]any{"payload": string(raw)}
	for _, a := range attribution {
		maps.Copy(values, a)
	}
	r.consumer.handle(redis.XMessage{ID: "1-1", Values: values})
}

func (r *autoAssignRun) assignments(t *testing.T) []redis.XMessage {
	t.Helper()
	msgs, err := r.client.XRange(context.Background(), events.StreamTaskAssignments, "-", "+").Result()
	if err != nil {
		t.Fatalf("read assignment stream: %v", err)
	}
	return msgs
}

func TestProcessTask_PublishesOneAssignmentEvent(t *testing.T) {
	r := newAutoAssignRun(t, &projectdom.ProjectMember{ID: uuid.New(), MemberType: "human", FullName: "Alice"}, "", 0.9)

	r.deliver(t)
	// The same entry again, as after a crash before the ack: the task already
	// has its assignee, so nobody is told twice.
	r.deliver(t)

	msgs := r.assignments(t)
	if len(msgs) != 1 {
		t.Fatalf("expected exactly one assignment event, got %d", len(msgs))
	}
	var got map[string]string
	if err := json.Unmarshal([]byte(msgs[0].Values["payload"].(string)), &got); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	want := map[string]string{
		"task_id":                r.taskSvc.task.ID.String(),
		"project_id":             r.projectID.String(),
		"new_assignee_member_id": r.memberID.String(),
		"actor_id":               userdom.SystemActorUserID.String(),
	}
	if !maps.Equal(got, want) {
		t.Errorf("payload = %v, want %v", got, want)
	}
}

func TestProcessTask_PublishesNothingWhenNobodyIsAssigned(t *testing.T) {
	cases := []struct {
		name       string
		choice     string
		confidence float64
		arrange    func(*fakeAutoAssignTaskService)
	}{
		{name: "low confidence", confidence: 0.2},
		{name: "no suitable candidate", choice: noneChoiceKey, confidence: 0.9},
		{name: "unknown choice", choice: uuid.NewString(), confidence: 0.9},
		{name: "a human assigned it meanwhile", confidence: 0.9, arrange: func(f *fakeAutoAssignTaskService) {
			f.beforeDecide = func(task *taskdom.Task) { task.AssigneeIDs = []uuid.UUID{uuid.New()} }
		}},
		{name: "the write failed", confidence: 0.9, arrange: func(f *fakeAutoAssignTaskService) {
			f.updateErr = errors.New("commit failed")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newAutoAssignRun(t, &projectdom.ProjectMember{ID: uuid.New(), MemberType: "human", FullName: "Alice"}, tc.choice, tc.confidence)
			if tc.arrange != nil {
				tc.arrange(r.taskSvc)
			}

			r.deliver(t)

			if msgs := r.assignments(t); len(msgs) != 0 {
				t.Errorf("expected no assignment event, got %v", msgs)
			}
		})
	}
}

// autoAssignMembers is the member lookup the real notification service needs.
type autoAssignMembers struct{ *fakeMemberReader }

func (autoAssignMembers) ListAllMembers(context.Context, uuid.UUID) ([]*projectdom.ProjectMember, error) {
	return nil, nil
}

type createdNotifications struct {
	notificationdom.Repository
	created []*notificationdom.Notification
}

func (r *createdNotifications) Create(_ context.Context, n *notificationdom.Notification) error {
	r.created = append(r.created, n)
	return nil
}

type fixedChecker bool

func (c fixedChecker) Authorize(context.Context, iam.Principal, string, string, ...iam.AuthzOption) (iam.Result, error) {
	return iam.Result{Allowed: bool(c)}, nil
}

// gateTriggers is what the real trigger gate decorates here; only task
// assignment is ever called.
type gateTriggers struct {
	triggergate.Triggers
	run *fakeAgentTaskTrigger
}

func (g gateTriggers) TriggerTaskAssigned(ctx context.Context, projectID, agentID, taskID uuid.UUID, by *uuid.UUID, note string) (*agentdom.AgentConversation, error) {
	return g.run.TriggerTaskAssigned(ctx, projectID, agentID, taskID, by, note)
}

type noDefaultEnvironment struct{}

func (noDefaultEnvironment) DefaultEnvironmentID(context.Context, uuid.UUID, uuid.UUID) (*uuid.UUID, error) {
	return nil, nil
}

// The two ends together: what auto-assign puts on the stream, read by the real
// notification consumer, service and trigger gate.
func TestProcessTask_AssignmentReachesTheNotificationConsumer(t *testing.T) {
	agentID, actorAccountID := uuid.New(), uuid.New()
	person := &projectdom.ProjectMember{ID: uuid.New(), AccountID: actorAccountID, MemberType: "human", FullName: "Alice"}
	agent := &projectdom.ProjectMember{ID: uuid.New(), AccountID: agentID, MemberType: "agent", AgentID: &agentID, AgentName: "Dev"}
	byActor := map[string]any{"actor_id": actorAccountID.String(), "origin": "user"}

	cases := []struct {
		name       string
		picked     *projectdom.ProjectMember
		source     map[string]any
		mayRun     bool
		wantNotice bool
		wantRun    bool
		// wantNoEvent: nothing may even reach the notification consumer.
		wantNoEvent bool
	}{
		{name: "a person who switched their own task to auto is notified", picked: person, source: byActor, wantNotice: true},
		{name: "a person picked with no usable actor is notified", picked: person, source: map[string]any{"actor_id": "nonsense"}, wantNotice: true},
		{name: "an agent runs on behalf of an actor who may use it", picked: agent, source: byActor, mayRun: true, wantRun: true},
		{name: "an agent is not started for an actor who may not use it", picked: agent, source: byActor},
		{name: "an automation event without an actor", picked: agent, source: map[string]any{"origin": "automation"}, mayRun: true, wantNoEvent: true},
		{name: "a jev event without an actor", picked: agent, source: map[string]any{"origin": "jev"}, mayRun: true, wantNoEvent: true},
		{name: "an event without attribution", picked: agent, mayRun: true, wantNoEvent: true},
		{name: "a malformed actor", picked: agent, source: map[string]any{"actor_id": "nonsense", "origin": "user"}, mayRun: true, wantNoEvent: true},
		{name: "a nil actor", picked: agent, source: map[string]any{"actor_id": uuid.Nil.String(), "origin": "user"}, mayRun: true, wantNoEvent: true},
		{name: "the system actor claimed by a request", picked: agent, source: map[string]any{"actor_id": userdom.SystemActorUserID.String(), "origin": "user"}, mayRun: true, wantNoEvent: true},
		{name: "an actor who is not a project member", picked: agent, source: map[string]any{"actor_id": uuid.NewString(), "origin": "user"}, mayRun: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newAutoAssignRun(t, tc.picked, "", 0.9)
			actor := &projectdom.ProjectMember{ID: person.ID, ProjectID: r.projectID, AccountID: actorAccountID, MemberType: "human"}
			members := &fakeMemberReader{
				byID: map[uuid.UUID]*projectdom.ProjectMember{actor.ID: actor, tc.picked.ID: tc.picked},
				byUserProject: func(accountID, _ uuid.UUID) (*projectdom.ProjectMember, error) {
					if accountID == actorAccountID {
						return actor, nil
					}
					return nil, projectdom.ErrMemberNotFound
				},
			}
			repo := &createdNotifications{}
			run := &fakeAgentTaskTrigger{}
			gate := triggergate.New(gateTriggers{run: run}, fixedChecker(tc.mayRun), members, noDefaultEnvironment{})
			notifications := newTestNotificationConsumerWithNotificationSvc(t,
				notificationsvc.New(repo, autoAssignMembers{members}, nil), members, gate)

			r.deliver(t, tc.source)
			for _, msg := range r.assignments(t) {
				notifications.handle(msg)
			}

			if got := r.taskSvc.task.AssigneeIDs; len(got) != 1 || got[0] != tc.picked.ID {
				t.Fatalf("assignees = %v, want the picked member", got)
			}
			if tc.wantNotice != (len(repo.created) == 1) {
				t.Errorf("notifications = %d, want one: %v", len(repo.created), tc.wantNotice)
			}
			if run.called != tc.wantRun {
				t.Fatalf("agent run started = %v, want %v", run.called, tc.wantRun)
			}
			if tc.wantNoEvent && len(r.assignments(t)) != 0 {
				t.Error("an agent that must not start was announced")
			}
			if !tc.wantRun {
				return
			}
			if run.gotTriggeredByMemberID == nil || *run.gotTriggeredByMemberID != actor.ID {
				t.Errorf("triggering member = %v, want the actor %s", run.gotTriggeredByMemberID, actor.ID)
			}
		})
	}
}

// Any later change can be what gets an "auto" task assigned, when Jev failed the
// first time or its queue is behind. Only the one that asked for the assignment
// lends its author's rights to a picked agent.
func TestProcessTask_AgentRunsOnlyForWhoAskedForTheAssignment(t *testing.T) {
	agentID, author := uuid.New(), uuid.New()
	for _, tc := range []struct {
		name         string
		activityType taskdom.ActivityType
		content      string
		want         bool
	}{
		{"created in auto", taskdom.ActivityTypeTaskCreated, `{"title":"a","assignment_mode":"auto"}`, true},
		{"switched to auto", taskdom.ActivityTypeTaskUpdated, setToAuto, true},
		{"moved to another status", taskdom.ActivityTypeTaskUpdated, `{"changes":[{"field":"status","old":"Refinement","new":"To Do"}]}`, true},
		{"created in manual, switched to auto by someone else since", taskdom.ActivityTypeTaskCreated, `{"title":"a","assignment_mode":"manual"}`, false},
		{"edited the title", taskdom.ActivityTypeTaskUpdated, `{"changes":[{"field":"title","old":"a","new":"b"}]}`, false},
		{"switched to manual, and to auto by someone else since", taskdom.ActivityTypeTaskUpdated, `{"changes":[{"field":"assignment_mode","old":"auto","new":"manual"}]}`, false},
		{"unreadable content", taskdom.ActivityTypeTaskUpdated, `nonsense`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newAutoAssignRun(t, &projectdom.ProjectMember{ID: uuid.New(), AccountID: agentID, MemberType: "agent", AgentID: &agentID, AgentName: "Dev"}, "", 0.9)

			r.deliverEntry(t, tc.activityType, tc.content, map[string]any{"actor_id": author.String(), "origin": "user"})

			if got := r.taskSvc.task.AssigneeIDs; len(got) != 1 {
				t.Fatalf("assignees = %v, want the agent either way", got)
			}
			msgs := r.assignments(t)
			if !tc.want {
				if len(msgs) != 0 {
					t.Fatalf("announced %v, want nothing", msgs)
				}
				return
			}
			if len(msgs) != 1 || !strings.Contains(fmt.Sprint(msgs[0].Values["payload"]), author.String()) {
				t.Fatalf("announced %v, want it once for the author %s", msgs, author)
			}
		})
	}
}
