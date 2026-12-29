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
		return &filedom.TaskFolder{ID: task, TaskID: task}, nil
	}
	return nil, nil
}

// What is in a task's folder is the task's attachments, so changing it through
// Files needs the action on that task, for both ends of a move.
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
	to := func(id uuid.UUID) string { return `{"move":true,"parent_id":"` + id.String() + `"}` }

	for _, tc := range []struct {
		name string
		role []iam.Statement
		node uuid.UUID
		body string
		want int
	}{
		{"a file of no task needs nothing more", some, elsewhere, `{"name":"x"}`, 204},
		{"a file of a task the caller may change", some, inMine, `{"name":"x"}`, 204},
		{"a file of another task", some, inTheirs, `{"name":"x"}`, 403},
		{"moving a file onto another task", some, elsewhere, to(inTheirs), 403},
		{"moving a file off another task", some, inTheirs, to(elsewhere), 403},
		{"moving a file from another task to one's own", some, inTheirs, to(inMine), 403},
		{"moving a file from one's own task to another", some, inMine, to(inTheirs), 403},
		{"moving a file within the task", some, inMine, to(inMine), 204},
		{"a Deny on the task", denied, inTheirs, `{"name":"x"}`, 403},
		{"a Deny on another task", denied, inMine, `{"name":"x"}`, 204},
		{"a task that is gone, for a role on some tasks", some, inGone, `{"name":"x"}`, 403},
		{"a task that is gone, for a role on every task", all, inGone, `{"name":"x"}`, 204},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newFakeIAM(&fakeIAMStore{grants: map[iam.Principal][]iam.Grant{
				{Type: "user", ID: user.String()}: {projectGrant(project.String(), tc.role...)},
			}})
			if got := patchFile(t, project, user, tc.node, tc.body, RequireFileTask(a, folders, iam.ActionTasksWrite, "projectId",
				FileURLNode("nodeId"), FileBodyField("parent_id"))); got != tc.want {
				t.Fatalf("got %d, want %d", got, tc.want)
			}
		})
	}
}

// Whoever may read a task reads the files in its folder, so moving a file there
// must not be a way to read it without files:read.
func TestRequireFileIntoTask(t *testing.T) {
	project, user := uuid.New(), uuid.New()
	one, two := uuid.New(), uuid.New()
	inOne, alsoInOne, inTwo, elsewhere, plain := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	folders := fakeTaskFolders{inOne: one, alsoInOne: one, inTwo: two}
	to := func(id uuid.UUID) string { return `{"move":true,"parent_id":"` + id.String() + `"}` }

	for _, tc := range []struct {
		name    string
		node    uuid.UUID
		body    string
		without int // the answer without files:read; with it, always 204
	}{
		{"a project file onto a task", elsewhere, to(inOne), 403},
		{"a file of another task", inTwo, to(inOne), 403},
		{"with other letters in the field names", elsewhere, `{"Move":true,"Parent_ID":"` + inOne.String() + `"}`, 403},
		{"within the task", alsoInOne, to(inOne), 204},
		{"off the task", inOne, to(plain), 204},
		{"to the root", inOne, `{"move":true,"parent_id":null}`, 204},
		{"a project file elsewhere", elsewhere, to(plain), 204},
		{"a rename that does not move", elsewhere, `{"name":"x","parent_id":"` + inOne.String() + `"}`, 204},
	} {
		for _, read := range []bool{false, true} {
			actions, want := []string{"files:write", "tasks:read", "tasks:write"}, tc.without
			if read {
				actions, want = append(actions, "files:read"), 204
			}
			a := newFakeIAM(&fakeIAMStore{grants: map[iam.Principal][]iam.Grant{
				{Type: "user", ID: user.String()}: {projectGrant(project.String(), iam.Statement{
					Effect: iam.EffectAllow, Actions: actions, Resources: []string{"project/" + project.String() + "/*"}})},
			}})
			if got := patchFile(t, project, user, tc.node, tc.body, RequireFileIntoTask(a, folders, iam.ActionFilesRead, "projectId", "nodeId")); got != want {
				t.Errorf("%s, files:read %v: got %d, want %d", tc.name, read, got, want)
			}
		}
	}
	if got := patchFile(t, project, user, elsewhere, to(inOne), RequireFileIntoTask(newFakeIAM(&fakeIAMStore{}), nil, iam.ActionFilesRead, "projectId", "nodeId")); got != http.StatusInternalServerError {
		t.Errorf("without a lookup: got %d, want 500", got)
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
