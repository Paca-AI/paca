package worker

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"

	automationdom "github.com/Paca-AI/api/internal/domain/automation"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
)

// storingTaskCreator creates tasks the reader can find again, like the real
// service does, so a walk can adopt what it just created.
type storingTaskCreator struct {
	reader  *fakeAutomationTaskReader
	created []taskdom.CreateTaskInput
}

func (s *storingTaskCreator) CreateTask(_ context.Context, in taskdom.CreateTaskInput) (*taskdom.Task, error) {
	s.created = append(s.created, in)
	t := &taskdom.Task{ID: uuid.New(), ProjectID: in.ProjectID, Title: in.Title, ParentTaskID: in.ParentTaskID}
	s.reader.byID[t.ID] = t
	return t, nil
}

func TestCreateTaskFromConfig_NoParentCreatesTopLevelTaskEveryTime(t *testing.T) {
	creator := &fakeTaskCreator{}
	c := &AutomationConsumer{taskRepo: &fakeAutomationTaskReader{}, taskCreator: creator}
	cfg := &automationdom.TaskCreate{Title: "Daily closing {{event.scheduled_date}}", Tags: []string{"routine"}}

	for i := 0; i < 2; i++ {
		created, err := c.createTaskFromConfig(context.Background(), uuid.New(), nil, nil, cfg, "auto",
			map[string]string{"event.scheduled_date": "2026-12-08"})
		if err != nil || created == nil {
			t.Fatalf("run %d: created %v, err %v", i, created, err)
		}
	}
	// The same title twice: with no parent there is nothing to de-duplicate
	// against, and a routine must be created on every run.
	if len(creator.created) != 2 {
		t.Fatalf("expected 2 creates, got %d", len(creator.created))
	}
	in := creator.created[0]
	if in.ParentTaskID != nil || in.Title != "Daily closing 2026-12-08" || len(in.Tags) != 1 {
		t.Fatalf("unexpected input: %+v", in)
	}
}

func TestCreateTaskFromConfig_NoParentRefusesALinkToTheParent(t *testing.T) {
	creator := &fakeTaskCreator{}
	c := &AutomationConsumer{taskRepo: &fakeAutomationTaskReader{}, taskCreator: creator}
	_, err := c.createTaskFromConfig(context.Background(), uuid.New(), nil, nil,
		&automationdom.TaskCreate{Title: "X", Link: "blocks"}, "auto", nil)
	if err == nil || len(creator.created) != 0 {
		t.Fatalf("expected an error and no task, got err %v, %d created", err, len(creator.created))
	}
}

func TestRunAction_CreateTaskWithoutATask(t *testing.T) {
	reader := &fakeAutomationTaskReader{byID: map[uuid.UUID]*taskdom.Task{}}
	creator := &storingTaskCreator{reader: reader}
	c := &AutomationConsumer{taskRepo: reader, taskCreator: creator}
	node := func(cfg automationdom.ActionConfig) *automationdom.Node {
		raw, _ := json.Marshal(cfg)
		return &automationdom.Node{ID: uuid.New(), Kind: automationdom.KindAction, Type: string(automationdom.ActionCreateTask), Config: raw}
	}

	applied, detail, err := c.runAction(context.Background(), uuid.New(),
		node(automationdom.ActionConfig{Create: &automationdom.TaskCreate{Title: "Weekly report"}}), nil, nil, nil, "auto", uuid.New())
	if err != nil || !applied {
		t.Fatalf("applied %v, err %v", applied, err)
	}
	var out map[string]string
	if json.Unmarshal(detail, &out) != nil || out[createdTaskDetailKey] == "" {
		t.Fatalf("detail = %s, want the created task id", detail)
	}
	if id, _ := uuid.Parse(out[createdTaskDetailKey]); reader.byID[id] == nil || reader.byID[id].ParentTaskID != nil {
		t.Fatalf("created task not stored as a top-level task: %+v", reader.byID)
	}

	// An explicit parent resolves without a walk task: the new task is its child.
	explicit := &taskdom.Task{ID: uuid.New(), Title: "Routines"}
	reader.byID[explicit.ID] = explicit
	applied, detail, err = c.runAction(context.Background(), uuid.New(),
		node(automationdom.ActionConfig{
			Create: &automationdom.TaskCreate{Title: "Under an explicit parent"},
			Target: &automationdom.TaskTarget{Kind: automationdom.TaskTargetOther, OtherTaskID: &explicit.ID},
		}), nil, nil, nil, "auto", uuid.New())
	if err != nil || !applied || len(creator.created) != 2 {
		t.Fatalf("explicit parent: applied %v, err %v, %d created", applied, err, len(creator.created))
	}
	if p := creator.created[1].ParentTaskID; p == nil || *p != explicit.ID {
		t.Fatalf("expected a child of the explicit parent, got parent %v", p)
	}
	if json.Unmarshal(detail, &out) != nil || out[createdTaskDetailKey] == "" {
		t.Fatalf("detail = %s", detail)
	}

	// A target relative to a task cannot be resolved without one.
	_, _, err = c.runAction(context.Background(), uuid.New(),
		node(automationdom.ActionConfig{
			Create: &automationdom.TaskCreate{Title: "X"},
			Target: &automationdom.TaskTarget{Kind: automationdom.TaskTargetChildren},
		}), nil, nil, nil, "auto", uuid.New())
	if err == nil || len(creator.created) != 2 {
		t.Fatalf("expected a target error and no further task, got err %v, %d created", err, len(creator.created))
	}
}

func TestWalkAction_TaskLessRunAdoptsTheTaskItCreates(t *testing.T) {
	reader := &fakeAutomationTaskReader{byID: map[uuid.UUID]*taskdom.Task{}}
	creator := &storingTaskCreator{reader: reader}
	repo := &fakeCronRepo{}
	scheduler, client := newTestCronScheduler(t, repo, reader)
	defer func() { _ = client.Close() }()
	c := scheduler.consumer
	c.taskCreator = creator

	raw, _ := json.Marshal(automationdom.ActionConfig{Create: &automationdom.TaskCreate{Title: "Daily closing"}})
	create := &automationdom.Node{ID: uuid.New(), Kind: automationdom.KindAction, Type: string(automationdom.ActionCreateTask), Config: raw}
	w := &walker{
		consumer: c, projectID: uuid.New(), automationName: "auto", runID: uuid.New(),
		nodesByID: map[uuid.UUID]*automationdom.Node{create.ID: create},
		outgoing:  map[uuid.UUID][]*automationdom.Edge{},
		visited:   map[uuid.UUID]bool{},
	}

	w.walk(context.Background(), create.ID)

	if len(creator.created) != 1 {
		t.Fatalf("expected 1 create, got %d", len(creator.created))
	}
	if w.task == nil || w.task.Title != "Daily closing" {
		t.Fatalf("the run did not adopt the created task: %+v", w.task)
	}
	if len(repo.createdRunSteps) != 1 || repo.createdRunSteps[0].Status != automationdom.RunStepCompleted {
		t.Fatalf("steps = %+v", repo.createdRunSteps)
	}
	// What a paused walk would persist now names the created task.
	if ctx := w.walkContext(); ctx.TaskID == nil || *ctx.TaskID != w.task.ID {
		t.Fatalf("walk context task = %v", ctx.TaskID)
	}
}
