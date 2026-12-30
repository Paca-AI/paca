package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	filedom "github.com/Paca-AI/api/internal/domain/file"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
)

// fakeTaskFolders maps a node to the task whose folder it is in.
type fakeTaskFolders map[uuid.UUID]uuid.UUID

func (f fakeTaskFolders) TaskFolder(_ context.Context, _, id uuid.UUID) (*filedom.TaskFolder, error) {
	if task, ok := f[id]; ok {
		return &filedom.TaskFolder{TaskID: task}, nil
	}
	return nil, nil
}

// What is in a task's folder is the task's attachments, so changing it through
// Files needs the action on that task.
func TestRequireFileTask(t *testing.T) {
	project, user := uuid.New(), uuid.New()
	mine, theirs := uuid.New(), uuid.New()
	inMine, inTheirs, inGone, elsewhere := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	folders := fakeTaskFolders{inMine: mine, inTheirs: theirs, inGone: uuid.Nil}
	prefix := "project/" + project.String()
	allow := func(resource string) iam.Statement {
		return iam.Statement{Effect: iam.EffectAllow, Actions: []string{"files:write", "tasks:write"}, Resources: []string{resource}}
	}
	// Every file, tasks:write to create tasks, and only some tasks to change.
	some := []iam.Statement{
		{Effect: iam.EffectAllow, Actions: []string{"files:write"}, Resources: []string{prefix + "/*"}},
		allow(prefix), allow(prefix + "/task/" + mine.String()),
	}
	all := []iam.Statement{allow(prefix + "/*")}
	denied := []iam.Statement{allow(prefix + "/*"),
		{Effect: iam.EffectDeny, Actions: []string{"tasks:write"}, Resources: []string{prefix + "/task/" + theirs.String()}}}

	for _, tc := range []struct {
		name string
		role []iam.Statement
		node uuid.UUID
		want int
	}{
		{"a file of no task needs nothing more", some, elsewhere, 204},
		{"a file of a task the caller may change", some, inMine, 204},
		{"a file of another task", some, inTheirs, 403},
		{"a Deny on the task", denied, inTheirs, 403},
		{"a Deny on another task", denied, inMine, 204},
		{"a task that is gone, for a role on some tasks", some, inGone, 403},
		{"a task that is gone, for a role on every task", all, inGone, 204},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newFakeIAM(&fakeIAMStore{grants: map[iam.Principal][]iam.Grant{
				{Type: "user", ID: user.String()}: {projectGrant(project.String(), tc.role...)},
			}})
			if got := patchFile(t, project, user, tc.node, `{"name":"x"}`, RequireFileTask(a, folders, iam.ActionTasksWrite, "projectId", FileURLNode("nodeId"))); got != tc.want {
				t.Fatalf("got %d, want %d", got, tc.want)
			}
		})
	}
}

func TestRequireFileTask_NoLookupFailsClosed(t *testing.T) {
	gate := RequireFileTask(newFakeIAM(&fakeIAMStore{}), nil, iam.ActionTasksWrite, "projectId", FileURLNode("nodeId"))
	if got := patchFile(t, uuid.New(), uuid.New(), uuid.New(), `{}`, gate); got != http.StatusInternalServerError {
		t.Fatalf("got %d, want 500", got)
	}
}

func patchFile(t *testing.T, project, user, node uuid.UUID, body string, gate func(http.Handler) http.Handler) int {
	t.Helper()
	r := chi.NewRouter()
	r.With(asCaller(user, uuid.Nil), gate).
		Patch("/projects/{projectId}/files/nodes/{nodeId}", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPatch,
		"/projects/"+project.String()+"/files/nodes/"+node.String(), strings.NewReader(body))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec.Code
}
