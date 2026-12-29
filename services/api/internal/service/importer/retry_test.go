package importsvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"

	importdom "github.com/Paca-AI/api/internal/domain/importer"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
	"github.com/Paca-AI/api/internal/platform/atlassian"
)

// failThenRetry runs an import that must fail, then the retry that must not.
func (h *harness) failThenRetry(t *testing.T, imp *importdom.ProjectImport, between func()) *importdom.ProjectImport {
	t.Helper()
	ctx := context.Background()
	if err := h.svc.Execute(ctx, imp.ID); err == nil {
		t.Fatal("Execute succeeded, want a failure")
	}
	if between != nil {
		between()
	}
	if _, err := h.svc.Retry(ctx, imp.ProjectID, imp.ID); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if err := h.svc.Execute(ctx, imp.ID); err != nil {
		t.Fatalf("Execute after retry: %v", err)
	}
	return h.mustGet(t, imp.ID)
}

// A sprint written before the failure is used again after it, and one deleted
// in between is made again.
func TestImportJira_RetryKeepsSprints(t *testing.T) {
	for _, deleted := range []bool{false, true} {
		t.Run(fmt.Sprintf("deleted=%v", deleted), func(t *testing.T) {
			h := newHarness()
			h.bigProject(150)
			for i := range h.jira.issues {
				h.jira.issues[i].Raw["customfield_10020"] = json.RawMessage(`[{"id":2,"name":"Sprint 2","state":"active"}]`)
			}
			h.store.failBatch = 2
			imp := h.start(t, importdom.Options{})
			done := h.failThenRetry(t, imp, func() {
				if deleted {
					clear(h.store.sprints)
				}
			})
			if len(h.store.sprints) != 1 {
				t.Fatalf("%d sprints, want 1", len(h.store.sprints))
			}
			if !deleted && done.Progress.Sprints != 1 {
				t.Errorf("progress.sprints = %d, want 1", done.Progress.Sprints)
			}
			last := h.taskByNumber(t, 150)
			if _, ok := h.store.sprints[*last.SprintID]; !ok {
				t.Error("a later issue is in a sprint that doesn't exist")
			}
		})
	}
}

// The people found by a batch that failed are still in the report and the
// count after the retry.
func TestImportJira_RetryKeepsPeople(t *testing.T) {
	h := newHarness()
	h.bigProject(3)
	h.store.addUser("Ana", "ana@example.com")
	h.jira.issues[0].Fields.Assignee = &ana
	h.jira.issues[1].Fields.Reporter = &cy
	h.store.failBatch = 1
	done := h.failThenRetry(t, h.start(t, importdom.Options{}), nil)
	if done.Progress.Members != 1 {
		t.Errorf("progress.members = %d, want 1", done.Progress.Members)
	}
	if p := done.Report.UnmatchedPeople; len(p) != 1 || p[0].AccountID != cy.AccountID || p[0].Name != cy.DisplayName {
		t.Errorf("unmatched = %+v, want Cy once", p)
	}
}

// A task made while the import runs or waits for a retry keeps its number;
// the issue with the same one gets a new number, and the report says so.
func TestImportJira_TaskMadeMeanwhile(t *testing.T) {
	h := newHarness()
	h.bigProject(150)
	imp := h.start(t, importdom.Options{})
	made := &taskdom.Task{ID: uuid.New(), ProjectID: imp.ProjectID, TaskNumber: 1, Title: "Made here"}
	h.store.tasks[made.ID] = made
	h.store.failBatch = 1
	done := h.failThenRetry(t, imp, func() {
		// The counter is past the last issue by now.
		if got := h.store.counter[imp.ProjectID]; got != 151 {
			t.Errorf("counter = %d, want 151", got)
		}
	})
	if got := h.taskByNumber(t, 1); got.ID != made.ID {
		t.Errorf("task 1 = %q", got.Title)
	}
	if got := h.taskByNumber(t, 151); got.Title != "Issue OPS-1" {
		t.Errorf("task 151 = %q, want OPS-1's", got.Title)
	}
	if notes := reportNotes(done); notes["issue_renumbered/OPS-1"] != 1 || len(notes) != 1 {
		t.Errorf("notes = %v", notes)
	}
}

func TestImportJira_IssueJiraCannotSend(t *testing.T) {
	h := newHarness()
	h.bigProject(3)
	h.jira.broken = map[string]bool{"1002": true}
	h.jira.gone = map[string]bool{"1003": true}
	imp := h.start(t, importdom.Options{})
	if err := h.svc.Execute(context.Background(), imp.ID); err != nil {
		t.Fatal(err)
	}
	notes := reportNotes(h.mustGet(t, imp.ID))
	if notes["issue_failed/OPS-2"] != 1 || notes["issue_unavailable/"] != 1 || len(notes) != 2 {
		t.Errorf("notes = %v", notes)
	}
}

// An account that may not look people up can still import: the mention keeps
// its text.
func TestImportJira_MentionLookupRefused(t *testing.T) {
	mention := doc(para(`{"type":"mention","attrs":{"id":"acc-x","text":"@Xu"}}`))
	h := newHarness()
	h.bigProject(1)
	h.jira.issues[0].Fields.Description = mention
	h.jira.userErr = &atlassian.Error{Status: 403}
	imp := h.start(t, importdom.Options{})
	if err := h.svc.Execute(context.Background(), imp.ID); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if notes := reportNotes(h.mustGet(t, imp.ID)); notes["content_unresolved/mention"] != 1 {
		t.Errorf("notes = %v", notes)
	}

	// Any other failure still stops it.
	h = newHarness()
	h.bigProject(1)
	h.jira.issues[0].Fields.Description = mention
	h.jira.userErr = errors.New("connection reset")
	if err := h.svc.Execute(context.Background(), h.start(t, importdom.Options{}).ID); err == nil {
		t.Error("Execute succeeded, want the lookup's error")
	}
}
