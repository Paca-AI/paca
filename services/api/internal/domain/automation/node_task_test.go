package automationdom

import "testing"

func TestCreateTaskNeedsNoTaskAndProvidesOne(t *testing.T) {
	if NodeRequiresTask(KindAction, string(ActionCreateTask)) {
		t.Error("create_task must run without a task (it creates a top-level one)")
	}
	if !NodeProvidesTask(KindAction, string(ActionCreateTask)) {
		t.Error("create_task must provide the run's task")
	}
	for _, a := range []ActionType{ActionUpdateTask, ActionAddComment, ActionNotify, ActionLinkTask} {
		if !NodeRequiresTask(KindAction, string(a)) {
			t.Errorf("%s must still require a task", a)
		}
		if NodeProvidesTask(KindAction, string(a)) {
			t.Errorf("%s must not provide a task", a)
		}
	}
	if NodeProvidesTask(KindCondition, string(ActionCreateTask)) || NodeProvidesTask(KindTrigger, string(ActionCreateTask)) {
		t.Error("only an action node can provide a task")
	}
}
