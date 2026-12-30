package middleware

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/apierr"
	bundledom "github.com/Paca-AI/api/internal/domain/configbundle"
	projectdom "github.com/Paca-AI/api/internal/domain/project"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
	"github.com/Paca-AI/api/internal/transport/http/httpx"
)

// attrLoader serves the current attributes of existing resources and, as an
// expander, derives a document's ancestor folders from its folder.
type attrLoader struct {
	kind      string
	data      map[string]map[string][]string
	ancestors map[string][]string // folder -> folder + ancestors
}

func (l attrLoader) Kind() string { return l.kind }

func (l attrLoader) Load(_ context.Context, id, _ string, _ []string) (map[string][]string, error) {
	d, ok := l.data[id]
	if !ok {
		return nil, iam.ErrResourceNotInProject
	}
	return d, nil
}

func (l attrLoader) Expand(_ context.Context, _, _ string, attrs map[string][]string) (map[string][]string, error) {
	out := map[string][]string{}
	for k, v := range attrs {
		out[k] = v
	}
	if f := attrs["doc.folder_id"]; len(f) == 1 {
		out["doc.ancestor_folder_ids"] = l.ancestors[f[0]]
	} else {
		out["doc.ancestor_folder_ids"] = nil
	}
	return out, nil
}

type fakeMembers map[uuid.UUID]string

func (m fakeMembers) MemberPrincipalID(_ context.Context, id uuid.UUID) (string, error) {
	if p, ok := m[id]; ok {
		return p, nil
	}
	return "", http.ErrNoLocation
}

// IsProjectMember: everyone fakeMembers knows is a member of every project.
func (m fakeMembers) IsProjectMember(_ context.Context, _ uuid.UUID, principalID string) (bool, error) {
	for _, p := range m {
		if p == principalID {
			return true, nil
		}
	}
	return false, nil
}

func serveBody(t *testing.T, method, pattern, path, body string, mw func(http.Handler) http.Handler) *httptest.ResponseRecorder {
	t.Helper()
	var gotBody string
	r := chi.NewRouter()
	r.Use(asCaller(uuid.MustParse("00000000-0000-0000-0000-0000000000aa"), uuid.Nil))
	r.With(mw).MethodFunc(method, pattern, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.WriteHeader(http.StatusNoContent)
	})
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body)))
	if rec.Code == http.StatusNoContent && gotBody != body {
		t.Errorf("handler saw body %q, want it restored as %q", gotBody, body)
	}
	return rec
}

func TestRequireRequestAttrs_Tasks(t *testing.T) {
	project, s5, s6 := uuid.NewString(), uuid.NewString(), uuid.NewString()
	tIn5, tIn6 := uuid.NewString(), uuid.NewString()
	grant := projectGrant(project, iam.Statement{
		Effect: iam.EffectAllow, Actions: []string{"tasks:write"}, Resources: []string{"project/*/task/*"},
		Conditions: iam.Conditions{"StringEquals": {"task.sprint_id": {s5}}},
	})
	user := iam.User("00000000-0000-0000-0000-0000000000aa")
	store := &fakeIAMStore{grants: map[iam.Principal][]iam.Grant{user: {grant}}}
	a := newFakeIAM(store)
	a.RegisterLoader(attrLoader{kind: "task", data: map[string]map[string][]string{
		tIn5: {"task.sprint_id": {s5}}, tIn6: {"task.sprint_id": {s6}},
	}})

	create := RequireRequestAttrs(a, iam.ActionTasksWrite, ProjectChildCollection("projectId", "task"), TaskAttrs(nil), true)
	change := RequireRequestAttrs(a, iam.ActionTasksWrite, ProjectChildResource("projectId", "task", "taskId"), TaskAttrs(nil), false)
	base := "/projects/" + project + "/tasks"

	cases := []struct {
		name, method, pattern, path, body string
		mw                                func(http.Handler) http.Handler
		want                              int
	}{
		{"create in the allowed sprint", "POST", "/projects/{projectId}/tasks", base, `{"title":"t","sprint_id":"` + s5 + `"}`, create, 204},
		{"create in another sprint", "POST", "/projects/{projectId}/tasks", base, `{"title":"t","sprint_id":"` + s6 + `"}`, create, 403},
		{"create with no sprint at all", "POST", "/projects/{projectId}/tasks", base, `{"title":"t"}`, create, 403},
		{"create with sprint null", "POST", "/projects/{projectId}/tasks", base, `{"title":"t","sprint_id":null}`, create, 403},
		{"edit title, no attribute", "PATCH", "/projects/{projectId}/tasks/{taskId}", base + "/" + tIn5, `{"title":"x"}`, change, 204},
		{"keep the sprint", "PATCH", "/projects/{projectId}/tasks/{taskId}", base + "/" + tIn5, `{"sprint_id":"` + s5 + `"}`, change, 204},
		{"move out of the allowed sprint", "PATCH", "/projects/{projectId}/tasks/{taskId}", base + "/" + tIn5, `{"sprint_id":"` + s6 + `"}`, change, 403},
		{"move to backlog (null)", "PATCH", "/projects/{projectId}/tasks/{taskId}", base + "/" + tIn5, `{"sprint_id":null}`, change, 403},
		{"pull a task in from another sprint", "PATCH", "/projects/{projectId}/tasks/{taskId}", base + "/" + tIn6, `{"sprint_id":"` + s5 + `"}`, change, 403},
		{"malformed uuid is a 400", "PATCH", "/projects/{projectId}/tasks/{taskId}", base + "/" + tIn5, `{"sprint_id":"nope"}`, change, 400},
		{"not an object is left to the handler", "PATCH", "/projects/{projectId}/tasks/{taskId}", base + "/" + tIn5, `[1]`, change, 204},
		// The handler applies what its decoder reads, so the gate must read the
		// same: no second value it skips, no key spelling it misses.
		{"a second JSON value after the body is a 400", "PATCH", "/projects/{projectId}/tasks/{taskId}", base + "/" + tIn5, `{"sprint_id":"` + s6 + `"} {}`, change, 400},
		{"garbage after the body is a 400", "PATCH", "/projects/{projectId}/tasks/{taskId}", base + "/" + tIn5, `{"sprint_id":"` + s6 + `"}x`, change, 400},
		{"data after a create body is a 400", "POST", "/projects/{projectId}/tasks", base, `{"title":"t","sprint_id":"` + s6 + `"} {}`, create, 400},
		{"trailing whitespace is fine", "PATCH", "/projects/{projectId}/tasks/{taskId}", base + "/" + tIn5, "{\"sprint_id\":\"" + s5 + "\"}\n\t ", change, 204},
		{"an upper-case key is still the sprint", "PATCH", "/projects/{projectId}/tasks/{taskId}", base + "/" + tIn5, `{"SPRINT_ID":"` + s6 + `"}`, change, 403},
		{"a mixed-case key on create is still the sprint", "POST", "/projects/{projectId}/tasks", base, `{"title":"t","Sprint_Id":"` + s6 + `"}`, create, 403},
		{"a long-s key is still the sprint", "PATCH", "/projects/{projectId}/tasks/{taskId}", base + "/" + tIn5, `{"ſprint_id":"` + s6 + `"}`, change, 403},
		{"two spellings of one field are a 400", "PATCH", "/projects/{projectId}/tasks/{taskId}", base + "/" + tIn5, `{"sprint_id":"` + s5 + `","Sprint_Id":"` + s6 + `"}`, change, 400},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if rec := serveBody(t, c.method, c.pattern, c.path, c.body, c.mw); rec.Code != c.want {
				t.Fatalf("got %d, want %d: %s", rec.Code, c.want, rec.Body)
			}
		})
	}

	t.Run("a store failure is a 500, never an allow", func(t *testing.T) {
		bad := newFakeIAM(&fakeIAMStore{err: context.DeadlineExceeded})
		mw := RequireRequestAttrs(bad, iam.ActionTasksWrite, ProjectChildCollection("projectId", "task"), TaskAttrs(nil), true)
		if rec := serveBody(t, "POST", "/projects/{projectId}/tasks", base, `{"sprint_id":"`+s5+`"}`, mw); rec.Code != http.StatusInternalServerError {
			t.Fatalf("got %d", rec.Code)
		}
	})
}

func TestRequireRequestAttrs_TaskAssignees(t *testing.T) {
	project, me, other := uuid.NewString(), "00000000-0000-0000-0000-0000000000aa", uuid.NewString()
	myMember, otherMember := uuid.New(), uuid.New()
	// May write only tasks assigned to themself.
	grant := projectGrant(project, iam.Statement{
		Effect: iam.EffectAllow, Actions: []string{"tasks:write"}, Resources: []string{"project/*/task/*"},
		Conditions: iam.Conditions{"StringEquals": {"task.assignee_id": {me}}},
	})
	a := newFakeIAM(&fakeIAMStore{grants: map[iam.Principal][]iam.Grant{iam.User(me): {grant}}})
	members := fakeMembers{myMember: me, otherMember: other}
	create := RequireRequestAttrs(a, iam.ActionTasksWrite, ProjectChildCollection("projectId", "task"), TaskAttrs(members), true)
	path := "/projects/" + project + "/tasks"

	if rec := serveBody(t, "POST", "/projects/{projectId}/tasks", path, `{"assignee_ids":["`+myMember.String()+`"]}`, create); rec.Code != 204 {
		t.Fatalf("assigned to self: %d %s", rec.Code, rec.Body)
	}
	if rec := serveBody(t, "POST", "/projects/{projectId}/tasks", path, `{"assignee_ids":["`+otherMember.String()+`"]}`, create); rec.Code != 403 {
		t.Fatalf("assigned to someone else: %d", rec.Code)
	}
	if rec := serveBody(t, "POST", "/projects/{projectId}/tasks", path, `{"assignee_ids":[]}`, create); rec.Code != 403 {
		t.Fatalf("unassigned: %d", rec.Code)
	}
}

func TestRequireRequestAttrs_TaskReporter(t *testing.T) {
	project, me, other := uuid.NewString(), "00000000-0000-0000-0000-0000000000aa", uuid.NewString()
	myMember, otherMember := uuid.New(), uuid.New()
	mine, theirs := uuid.NewString(), uuid.NewString()
	// May write only the tasks they reported.
	grant := projectGrant(project, iam.Statement{
		Effect: iam.EffectAllow, Actions: []string{"tasks:write"}, Resources: []string{"project/*/task/*"},
		Conditions: iam.Conditions{"StringEquals": {"task.reporter_id": {me}}},
	})
	a := newFakeIAM(&fakeIAMStore{grants: map[iam.Principal][]iam.Grant{iam.User(me): {grant}}})
	a.RegisterLoader(attrLoader{kind: "task", data: map[string]map[string][]string{
		mine: {"task.reporter_id": {me}}, theirs: {"task.reporter_id": {other}},
	}})
	creator := func(members MemberPrincipalLookup) func(http.Handler) http.Handler {
		return RequireRequestAttrsFromRequest(a, iam.ActionTasksWrite, ProjectChildCollection("projectId", "task"), TaskCreateAttrs(members), true)
	}
	members := fakeMembers{myMember: me, otherMember: other}
	create, createNonMember := creator(members), creator(fakeMembers{otherMember: other})
	change := RequireRequestAttrs(a, iam.ActionTasksWrite, ProjectChildResource("projectId", "task", "taskId"), TaskAttrs(members), false)
	base := "/projects/" + project + "/tasks"
	reporter := func(id uuid.UUID) string { return `{"reporter_id":"` + id.String() + `"}` }

	for _, c := range []struct {
		name, method, path, body string
		mw                       func(http.Handler) http.Handler
		want                     int
	}{
		{"create, reporter defaults to the caller", "POST", base, `{"title":"t"}`, create, 204},
		{"create, a null reporter defaults to the caller", "POST", base, `{"reporter_id":null}`, create, 204},
		{"create naming myself", "POST", base, reporter(myMember), create, 204},
		{"create naming someone else", "POST", base, reporter(otherMember), create, 403},
		{"create as a non-member has no reporter", "POST", base, `{"title":"t"}`, createNonMember, 403},
		{"malformed reporter is a 400", "POST", base, `{"reporter_id":"nope"}`, create, 400},
		{"keep myself as reporter", "PATCH", base + "/" + mine, reporter(myMember), change, 204},
		{"hand my task to someone else", "PATCH", base + "/" + mine, reporter(otherMember), change, 403},
		{"clear the reporter of my task", "PATCH", base + "/" + mine, `{"reporter_id":null}`, change, 403},
		{"claim someone else's task", "PATCH", base + "/" + theirs, reporter(myMember), change, 403},
	} {
		t.Run(c.name, func(t *testing.T) {
			pattern := "/projects/{projectId}/tasks"
			if c.method == "PATCH" {
				pattern += "/{taskId}"
			}
			if rec := serveBody(t, c.method, pattern, c.path, c.body, c.mw); rec.Code != c.want {
				t.Fatalf("got %d, want %d: %s", rec.Code, c.want, rec.Body)
			}
		})
	}
}

func TestMemberRepoLookup_IsProjectMember(t *testing.T) {
	down := errors.New("db down")
	for _, tc := range []struct {
		name string
		repo stubMemberRepo
		want bool
		err  error
	}{
		{"member", stubMemberRepo{m: &projectdom.ProjectMember{}}, true, nil},
		{"not a member", stubMemberRepo{err: projectdom.ErrMemberNotFound}, false, nil},
		{"lookup failure is an error", stubMemberRepo{err: down}, false, down},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := MemberRepoLookup{Repo: tc.repo}.IsProjectMember(t.Context(), uuid.New(), uuid.NewString())
			if got != tc.want || !errors.Is(err, tc.err) {
				t.Fatalf("got %v, %v; want %v, %v", got, err, tc.want, tc.err)
			}
		})
	}
}

func TestTaskAttrs_UnknownReporterAnswersLikeTheHandler(t *testing.T) {
	_, err := TaskAttrs(MemberRepoLookup{Repo: stubMemberRepo{err: projectdom.ErrMemberNotFound}})(
		t.Context(), map[string]json.RawMessage{"reporter_id": json.RawMessage(`"` + uuid.NewString() + `"`)})
	var apiErr *apierr.Error
	if !errors.As(err, &apiErr) || apiErr.Code != apierr.CodeBadRequest {
		t.Fatalf("got %v, want a 400", err)
	}
}

func TestRequireRequestAttrs_DocFolders(t *testing.T) {
	project, abc, sub, out := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	inABC := uuid.NewString()
	grant := projectGrant(project, iam.Statement{
		Effect: iam.EffectAllow, Actions: []string{"docs:write"}, Resources: []string{"project/*/doc/*"},
		Conditions: iam.Conditions{"In": {"doc.ancestor_folder_ids": {abc}}},
	})
	user := iam.User("00000000-0000-0000-0000-0000000000aa")
	a := newFakeIAM(&fakeIAMStore{grants: map[iam.Principal][]iam.Grant{user: {grant}}})
	a.RegisterLoader(attrLoader{
		kind:      "doc",
		data:      map[string]map[string][]string{inABC: {"doc.folder_id": {abc}, "doc.ancestor_folder_ids": {abc}}},
		ancestors: map[string][]string{abc: {abc}, sub: {sub, abc}, out: {out}},
	})
	create := RequireRequestAttrs(a, iam.ActionDocsWrite, ProjectChildCollection("projectId", "doc"), DocAttrs, true)
	move := RequireRequestAttrs(a, iam.ActionDocsWrite, ProjectChildResource("projectId", "doc", "docId"), DocAttrs, false)
	base := "/projects/" + project + "/docs"

	for _, c := range []struct {
		name, method, pattern, path, body string
		mw                                func(http.Handler) http.Handler
		want                              int
	}{
		{"create in a subfolder", "POST", "/projects/{projectId}/docs", base, `{"folder_id":"` + sub + `"}`, create, 204},
		{"create elsewhere", "POST", "/projects/{projectId}/docs", base, `{"folder_id":"` + out + `"}`, create, 403},
		{"create at the root", "POST", "/projects/{projectId}/docs", base, `{}`, create, 403},
		{"move into a subfolder", "PATCH", "/projects/{projectId}/docs/{docId}", base + "/" + inABC, `{"folder_id":"` + sub + `"}`, move, 204},
		{"move out", "PATCH", "/projects/{projectId}/docs/{docId}", base + "/" + inABC, `{"folder_id":"` + out + `"}`, move, 403},
		{"move to the root", "PATCH", "/projects/{projectId}/docs/{docId}", base + "/" + inABC, `{"folder_id":null}`, move, 403},
		{"edit content only", "PATCH", "/projects/{projectId}/docs/{docId}", base + "/" + inABC, `{"title":"x"}`, move, 204},
	} {
		t.Run(c.name, func(t *testing.T) {
			if rec := serveBody(t, c.method, c.pattern, c.path, c.body, c.mw); rec.Code != c.want {
				t.Fatalf("got %d, want %d: %s", rec.Code, c.want, rec.Body)
			}
		})
	}
}

type fakeTaskNumbers map[int64]uuid.UUID

func (f fakeTaskNumbers) FindTaskByNumber(_ context.Context, _ uuid.UUID, n int64) (*taskdom.Task, error) {
	id, ok := f[n]
	if !ok {
		return nil, taskdom.ErrTaskNotFound
	}
	return &taskdom.Task{ID: id}, nil
}

func (f fakeTaskNumbers) FindTaskByKey(_ context.Context, _ string, n int64) (*taskdom.Task, error) {
	id, ok := f[n]
	if !ok {
		return nil, taskdom.ErrTaskNotFound
	}
	return &taskdom.Task{ID: id}, nil
}

func TestTaskByNumberResource(t *testing.T) {
	project, task := uuid.NewString(), uuid.New()
	lookup := fakeTaskNumbers{7: task}
	cases := []struct{ number, want string }{
		{"7", "project/" + project + "/task/" + task.String()},
		{"8", "project/" + project},   // unknown number: needs project access, handler 404s
		{"abc", "project/" + project}, // not a number: same
	}
	for _, c := range cases {
		r := chi.NewRouter()
		var got string
		r.Get("/projects/{projectId}/tasks/by-number/{taskNumber}", func(_ http.ResponseWriter, req *http.Request) {
			got, _ = TaskByNumberResource(lookup, "projectId", "taskNumber")(req)
		})
		r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/projects/"+project+"/tasks/by-number/"+c.number, nil))
		if got != c.want {
			t.Errorf("number %q: resource %q, want %q", c.number, got, c.want)
		}
	}
}

type fakeTaskKeys struct {
	projectID uuid.UUID
	taskID    uuid.UUID
}

func (f fakeTaskKeys) FindTaskByNumber(_ context.Context, _ uuid.UUID, _ int64) (*taskdom.Task, error) {
	return nil, taskdom.ErrTaskNotFound
}

func (f fakeTaskKeys) FindTaskByKey(_ context.Context, prefix string, n int64) (*taskdom.Task, error) {
	if prefix == "PRJ" && n == 7 {
		return &taskdom.Task{ID: f.taskID, ProjectID: f.projectID}, nil
	}
	return nil, taskdom.ErrTaskNotFound
}

func TestTaskByKeyResource(t *testing.T) {
	project, task := uuid.New(), uuid.New()
	lookup := fakeTaskKeys{projectID: project, taskID: task}
	cases := []struct{ key, want string }{
		{"PRJ-7", "project/" + project.String() + "/task/" + task.String()},
		{"prj-7", "project/" + project.String() + "/task/" + task.String()},
		{"PRJ-8", "task-key/PRJ-8"},
		{"invalid", "task-key/invalid"},
	}
	for _, c := range cases {
		r := chi.NewRouter()
		var got string
		r.Get("/tasks/by-key/{taskKey}", func(_ http.ResponseWriter, req *http.Request) {
			got, _ = TaskByKeyResource(lookup, "taskKey")(req)
		})
		r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/tasks/by-key/"+c.key, nil))
		if got != c.want {
			t.Errorf("key %q: resource %q, want %q", c.key, got, c.want)
		}
	}
}

func TestViewCreateAndReorderGates(t *testing.T) {
	project, s5, s6 := uuid.NewString(), uuid.NewString(), uuid.NewString()
	vIn5a, vIn5b, vIn6, vBacklog := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	grant := projectGrant(project, iam.Statement{
		Effect: iam.EffectAllow, Actions: []string{"views:write"}, Resources: []string{"project/*/view/*"},
		Conditions: iam.Conditions{"StringEquals": {"view.sprint_id": {s5}}},
	})
	user := iam.User("00000000-0000-0000-0000-0000000000aa")
	a := newFakeIAM(&fakeIAMStore{grants: map[iam.Principal][]iam.Grant{user: {grant}}})
	a.RegisterLoader(attrLoader{kind: "view", data: map[string]map[string][]string{
		vIn5a: {"view.sprint_id": {s5}}, vIn5b: {"view.sprint_id": {s5}}, vIn6: {"view.sprint_id": {s6}}, vBacklog: {},
	}})
	create := RequireRequestAttrsFromRequest(a, iam.ActionViewsWrite, ProjectChildCollection("projectId", "view"), ViewAttrs, true)
	reorder := RequireViewIDs(a, iam.ActionViewsWrite, "projectId")
	base := "/projects/" + project + "/views"
	pattern := "/projects/{projectId}/views"

	for _, c := range []struct {
		name, method, pattern, path, body string
		mw                                func(http.Handler) http.Handler
		want                              int
	}{
		{"create in the allowed sprint", "POST", pattern, base + "?context=sprint&sprint_id=" + s5, `{"name":"v"}`, create, 204},
		{"context defaults to sprint", "POST", pattern, base + "?sprint_id=" + s5, `{"name":"v"}`, create, 204},
		{"create in another sprint", "POST", pattern, base + "?context=sprint&sprint_id=" + s6, `{"name":"v"}`, create, 403},
		{"create a backlog view", "POST", pattern, base + "?context=backlog", `{"name":"v"}`, create, 403},
		{"create a timeline view", "POST", pattern, base + "?context=timeline", `{"name":"v"}`, create, 403},
		{"sprint context without a sprint (handler answers 400)", "POST", pattern, base + "?context=sprint", `{"name":"v"}`, create, 403},
		{"malformed sprint", "POST", pattern, base + "?sprint_id=nope", `{"name":"v"}`, create, 403},
		{"invalid context", "POST", pattern, base + "?context=bogus", `{"name":"v"}`, create, 403},
		{"a body sprint_id is ignored", "POST", pattern, base + "?sprint_id=" + s6, `{"name":"v","sprint_id":"` + s5 + `"}`, create, 403},
		{"reorder views of the allowed sprint", "PUT", pattern + "/positions", base + "/positions", `{"view_ids":["` + vIn5a + `","` + vIn5b + `"]}`, reorder, 204},
		{"reorder naming one view of another sprint", "PUT", pattern + "/positions", base + "/positions", `{"view_ids":["` + vIn5a + `","` + vIn6 + `"]}`, reorder, 403},
		{"reorder naming a backlog view", "PUT", pattern + "/positions", base + "/positions", `{"view_ids":["` + vBacklog + `"]}`, reorder, 403},
		{"reorder naming an unknown view", "PUT", pattern + "/positions", base + "/positions", `{"view_ids":["` + uuid.NewString() + `"]}`, reorder, 403},
		{"reorder body not the handler's shape", "PUT", pattern + "/positions", base + "/positions", `[1]`, reorder, 204},
		{"reorder with data after the body", "PUT", pattern + "/positions", base + "/positions", `{"view_ids":["` + vIn5a + `"]} {"view_ids":["` + vIn6 + `"]}`, reorder, 400},
	} {
		t.Run(c.name, func(t *testing.T) {
			if rec := serveBody(t, c.method, c.pattern, c.path, c.body, c.mw); rec.Code != c.want {
				t.Fatalf("got %d, want %d: %s", rec.Code, c.want, rec.Body)
			}
		})
	}
}

// stubMemberRepo serves one member; the embedded interface is never reached.
type stubMemberRepo struct {
	projectdom.MemberRepository
	m   *projectdom.ProjectMember
	err error
}

func (s stubMemberRepo) FindMemberByID(context.Context, uuid.UUID) (*projectdom.ProjectMember, error) {
	return s.m, s.err
}

func (s stubMemberRepo) FindMember(context.Context, uuid.UUID, uuid.UUID) (*projectdom.ProjectMember, error) {
	return s.m, s.err
}

func TestMemberRepoLookup_UsesAccountID(t *testing.T) {
	account, user := uuid.New(), uuid.New()
	for _, tc := range []struct {
		name string
		m    *projectdom.ProjectMember
	}{
		{"human", &projectdom.ProjectMember{AccountID: account, UserID: account, MemberType: "human"}},
		{"agent", &projectdom.ProjectMember{AccountID: account, AgentID: &user, MemberType: "agent"}},
		{"service account (no UserID)", &projectdom.ProjectMember{AccountID: account, MemberType: "service_account"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := MemberRepoLookup{Repo: stubMemberRepo{m: tc.m}}.MemberPrincipalID(t.Context(), uuid.New())
			if err != nil {
				t.Fatal(err)
			}
			if got != account.String() {
				t.Errorf("got %s, want account id %s", got, account)
			}
		})
	}
}

func TestRequireItemTasks_BodyShape(t *testing.T) {
	project := uuid.NewString()
	a := newFakeIAM(&fakeIAMStore{})
	mw := RequireItemTasks(a, iam.ActionTasksWrite, "projectId")
	pattern, path := "/projects/{projectId}/views/{viewId}/task-positions", "/projects/"+project+"/views/"+uuid.NewString()+"/task-positions"

	if rec := serveBody(t, "PUT", pattern, path, `[1]`, mw); rec.Code != 204 {
		t.Fatalf("body not the handler's shape: got %d, want it left to the handler", rec.Code)
	}
	if rec := serveBody(t, "PUT", pattern, path, `{"items":[]} {"items":[{"task_id":"`+uuid.NewString()+`"}]}`, mw); rec.Code != 400 {
		t.Fatalf("data after the body: got %d, want 400", rec.Code)
	}
}

func TestRequireDocView_NotesFollowTheirView(t *testing.T) {
	project, s5, s6 := uuid.NewString(), uuid.NewString(), uuid.NewString()
	vIn5, vIn6 := uuid.NewString(), uuid.NewString()
	grant := projectGrant(project, iam.Statement{
		Effect: iam.EffectAllow, Actions: []string{"views:read"}, Resources: []string{"project/*/view/*"},
		Conditions: iam.Conditions{"StringEquals": {"view.sprint_id": {s5}}},
	})
	user := iam.User("00000000-0000-0000-0000-0000000000aa")
	a := newFakeIAM(&fakeIAMStore{grants: map[iam.Principal][]iam.Grant{user: {grant}}})
	a.RegisterLoader(attrLoader{kind: "view", data: map[string]map[string][]string{
		vIn5: {"view.sprint_id": {s5}}, vIn6: {"view.sprint_id": {s6}},
	}})
	gate := RequireDocView(a, iam.ActionViewsRead, "projectId")
	base := "/projects/" + project + "/docs"
	pattern := "/projects/{projectId}/docs"

	for _, c := range []struct {
		name, method, path, body string
		want                     int
	}{
		{"list the notes of a readable view", "GET", base + "?view_id=" + vIn5, "", 204},
		{"list the notes of another sprint's view", "GET", base + "?view_id=" + vIn6, "", 403},
		{"list the notes of an unknown view", "GET", base + "?view_id=" + uuid.NewString(), "", 403},
		{"list the docs tree", "GET", base, "", 204},
		{"malformed view id (handler answers 400)", "GET", base + "?view_id=nope", "", 204},
		{"create a note in a readable view", "POST", base, `{"title":"n","view_id":"` + vIn5 + `"}`, 204},
		{"create a note in another sprint's view", "POST", base, `{"title":"n","view_id":"` + vIn6 + `"}`, 403},
		{"view_id matched as the handler binds it", "POST", base, `{"title":"n","View_ID":"` + vIn6 + `"}`, 403},
		{"create a tree document", "POST", base, `{"title":"d"}`, 204},
		{"view_id null", "POST", base, `{"title":"d","view_id":null}`, 204},
		{"body not the handler's shape", "POST", base, `[1]`, 204},
		{"data after the body", "POST", base, `{"title":"n"} {"view_id":"` + vIn6 + `"}`, 400},
	} {
		t.Run(c.name, func(t *testing.T) {
			if rec := serveBody(t, c.method, pattern, c.path, c.body, gate); rec.Code != c.want {
				t.Fatalf("got %d, want %d: %s", rec.Code, c.want, rec.Body)
			}
		})
	}
}

func TestRequireBulkTasks(t *testing.T) {
	project, s5, s6, me, other := uuid.NewString(), uuid.NewString(), uuid.NewString(), "00000000-0000-0000-0000-0000000000aa", uuid.NewString()
	tIn5, tIn5b, tIn6, mine := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	myMember, otherMember := uuid.New(), uuid.New()
	// May write tasks in Sprint 5, and tasks assigned to themself.
	grant := projectGrant(project,
		iam.Statement{
			Effect: iam.EffectAllow, Actions: []string{"tasks:write"}, Resources: []string{"project/*/task/*"},
			Conditions: iam.Conditions{"StringEquals": {"task.sprint_id": {s5}}},
		},
		iam.Statement{
			Effect: iam.EffectAllow, Actions: []string{"tasks:write"}, Resources: []string{"project/*/task/*"},
			Conditions: iam.Conditions{"StringEquals": {"task.assignee_id": {me}}},
		},
	)
	a := newFakeIAM(&fakeIAMStore{grants: map[iam.Principal][]iam.Grant{iam.User(me): {grant}}})
	a.RegisterLoader(attrLoader{kind: "task", data: map[string]map[string][]string{
		tIn5: {"task.sprint_id": {s5}}, tIn5b: {"task.sprint_id": {s5}}, tIn6: {"task.sprint_id": {s6}},
		mine: {"task.sprint_id": {s6}, "task.assignee_id": {me}},
	}})
	members := fakeMembers{myMember: me, otherMember: other}
	update := RequireBulkTasks(a, iam.ActionTasksWrite, "projectId", members, true)
	del := RequireBulkTasks(a, iam.ActionTasksWrite, "projectId", nil, false)
	pattern, path := "/projects/{projectId}/tasks/bulk-update", "/projects/"+project+"/tasks/bulk-update"
	ids := func(ids ...string) string { return `"task_ids":["` + strings.Join(ids, `","`) + `"]` }

	cases := []struct {
		name, body string
		mw         func(http.Handler) http.Handler
		want       int
	}{
		{"status change on allowed tasks", `{` + ids(tIn5, tIn5b) + `,"status_id":"` + uuid.NewString() + `"}`, update, 204},
		{"one task the caller may not write refuses all", `{` + ids(tIn5, tIn6) + `,"importance":1}`, update, 403},
		{"keep the sprint", `{` + ids(tIn5, tIn5b) + `,"sprint_id":"` + s5 + `"}`, update, 204},
		{"move every task out of the allowed sprint", `{` + ids(tIn5, tIn5b) + `,"sprint_id":"` + s6 + `"}`, update, 403},
		{"replace the assignees of my task with someone else", `{` + ids(mine) + `,"assignee_ids":["` + otherMember.String() + `"]}`, update, 403},
		{"add myself to my own task", `{` + ids(mine) + `,"add_assignee_ids":["` + myMember.String() + `"]}`, update, 204},
		// Adding keeps the current assignees, so the task is still assigned to
		// me after and the grant covers it; replacing (above) is refused.
		{"add someone else to my task", `{` + ids(mine) + `,"add_assignee_ids":["` + otherMember.String() + `"]}`, update, 204},
		{"add someone else to a task in another sprint", `{` + ids(tIn6) + `,"add_assignee_ids":["` + otherMember.String() + `"]}`, update, 403},
		{"unknown task is denied", `{` + ids(uuid.NewString()) + `,"add_assignee_ids":["` + myMember.String() + `"]}`, update, 403},
		{"malformed add_assignee_ids is a 400", `{` + ids(mine) + `,"add_assignee_ids":"x"}`, update, 400},
		{"data after the body is a 400", `{` + ids(tIn5) + `} {"task_ids":["` + tIn6 + `"]}`, update, 400},
		{"not an object is left to the handler", `[1]`, update, 204},
		{"malformed task_ids is left to the handler", `{"task_ids":"x"}`, update, 204},
		{"delete allowed tasks", `{` + ids(tIn5, tIn5b) + `}`, del, 204},
		{"delete with a forbidden task", `{` + ids(tIn5, tIn6) + `}`, del, 403},
		{"an upper-case key still names the tasks", `{"TASK_IDS":["` + tIn6 + `"]}`, del, 403},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if rec := serveBody(t, "POST", pattern, path, c.body, c.mw); rec.Code != c.want {
				t.Fatalf("got %d, want %d: %s", rec.Code, c.want, rec.Body)
			}
		})
	}

	t.Run("more than the bulk limit is a 400", func(t *testing.T) {
		many := make([]string, taskdom.MaxBulkTasks+1)
		for i := range many {
			many[i] = tIn5
		}
		if rec := serveBody(t, "POST", pattern, path, `{`+ids(many...)+`}`, del); rec.Code != 400 {
			t.Fatalf("got %d", rec.Code)
		}
	})
}

func TestRequireExportSelection(t *testing.T) {
	project, devEnv, prodEnv := uuid.NewString(), uuid.NewString(), uuid.NewString()
	aAllowed, aAllowed2, aDeniedByID, aProdEnv := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	user := iam.User("00000000-0000-0000-0000-0000000000aa")
	flowAllowed, flowDenied := uuid.NewString(), uuid.NewString()
	grant := projectGrant(project,
		iam.Statement{
			Effect: iam.EffectAllow, Actions: []string{"workflows:read"}, Resources: []string{"project/*/workflow/*"},
		},
		iam.Statement{
			Effect: iam.EffectDeny, Actions: []string{"workflows:read"}, Resources: []string{"project/" + project + "/workflow/" + flowDenied},
		},
		iam.Statement{
			Effect: iam.EffectAllow, Actions: []string{"agents:read"}, Resources: []string{"project/*/agent/*"},
		},
		iam.Statement{
			Effect: iam.EffectDeny, Actions: []string{"agents:read"}, Resources: []string{"project/" + project + "/agent/" + aDeniedByID},
		},
		iam.Statement{
			Effect: iam.EffectDeny, Actions: []string{"agents:read"}, Resources: []string{"project/*/agent/*"},
			Conditions: iam.Conditions{"StringEquals": {"agent.environment_id": {prodEnv}}},
		},
	)
	a := newFakeIAM(&fakeIAMStore{grants: map[iam.Principal][]iam.Grant{user: {grant}}})
	a.RegisterLoader(attrLoader{kind: "agent", data: map[string]map[string][]string{
		aAllowed:    {"agent.environment_id": {devEnv}},
		aAllowed2:   {"agent.environment_id": {devEnv}},
		aDeniedByID: {"agent.environment_id": {devEnv}},
		aProdEnv:    {"agent.environment_id": {prodEnv}},
	}})
	gate := RequireExportSelection(a, "projectId")
	pattern := "/projects/{projectId}/config-bundles/export"
	path := "/projects/" + project + "/config-bundles/export"
	ids := func(vals ...string) string { return `{"agent_ids":["` + strings.Join(vals, `","`) + `"]}` }

	for _, c := range []struct {
		name, body string
		want       int
	}{
		{"allowed agents export", ids(aAllowed, aAllowed2), 204},
		{"explicit deny on one agent refuses whole export", ids(aAllowed, aDeniedByID), 403},
		{"condition deny on agent environment_id refuses export", ids(aAllowed, aProdEnv), 403},
		{"unknown or cross-project agent is denied", ids(uuid.NewString()), 403},
		{"upper-case key still authorizes agent_ids", `{"AGENT_IDS":["` + aDeniedByID + `"]}`, 403},
		{"trailing JSON value is rejected with 400", ids(aAllowed) + ` ` + ids(aDeniedByID), 400},
		{"non-object body is left to handler", `[1]`, 204},
		{"malformed agent_ids is left to handler", `{"agent_ids":"nope"}`, 204},
		{"allowed automation exports", `{"automation_ids":["` + flowAllowed + `"]}`, 204},
		{"deny on one automation refuses whole export", `{"automation_ids":["` + flowAllowed + `","` + flowDenied + `"]}`, 403},
		{"upper-case key still authorizes automation_ids", `{"Automation_IDs":["` + flowDenied + `"]}`, 403},
		{"malformed automation_ids is left to handler", `{"automation_ids":7}`, 204},
	} {
		t.Run(c.name, func(t *testing.T) {
			if rec := serveBody(t, "POST", pattern, path, c.body, gate); rec.Code != c.want {
				t.Fatalf("got %d, want %d: %s", rec.Code, c.want, rec.Body)
			}
		})
	}

	t.Run("more than MaxResources is rejected with 400", func(t *testing.T) {
		many := make([]string, bundledom.MaxResources+1)
		for i := range many {
			many[i] = aAllowed
		}
		if rec := serveBody(t, "POST", pattern, path, ids(many...), gate); rec.Code != 400 {
			t.Fatalf("got %d, want 400", rec.Code)
		}
	})
}

type statusCheckingLoader struct {
	attrLoader
	validStatuses map[string]bool
}

func (l statusCheckingLoader) Expand(_ context.Context, _, _ string, attrs map[string][]string) (map[string][]string, error) {
	out := map[string][]string{}
	for k, v := range attrs {
		out[k] = v
	}
	if s := attrs["task.status_id"]; len(s) > 0 && s[0] != "" {
		if !l.validStatuses[s[0]] {
			return nil, &iam.InvalidAttributeError{Attribute: "task.status_id", Value: s[0]}
		}
		out["task.status_category"] = []string{"in_progress"}
	}
	return out, nil
}

func TestRequireRequestAttrs_UnknownStatusReturns400AndLogsDeny(t *testing.T) {
	project, validStatus, unknownStatus, taskID := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	grant := projectGrant(project, iam.Statement{
		Effect: iam.EffectAllow, Actions: []string{"tasks:write"}, Resources: []string{"project/*/task/*"},
	})
	user := iam.User("00000000-0000-0000-0000-0000000000aa")
	a := newFakeIAM(&fakeIAMStore{grants: map[iam.Principal][]iam.Grant{user: {grant}}})
	a.RegisterLoader(statusCheckingLoader{
		attrLoader:    attrLoader{kind: "task", data: map[string]map[string][]string{taskID: {"task.status_id": {validStatus}}}},
		validStatuses: map[string]bool{validStatus: true},
	})

	var logBuf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	change := RequireRequestAttrs(a, iam.ActionTasksWrite, ProjectChildResource("projectId", "task", "taskId"), TaskAttrs(nil), false)
	bulk := RequireBulkTasks(a, iam.ActionTasksWrite, "projectId", nil, true)

	r := chi.NewRouter()
	r.Use(asCaller(uuid.MustParse("00000000-0000-0000-0000-0000000000aa"), uuid.Nil))
	r.With(change).Patch("/projects/{projectId}/tasks/{taskId}", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	r.With(bulk).Patch("/projects/{projectId}/tasks/bulk", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	// PATCH with unknown status_id returns 400 naming status_id and logs the denial.
	req := httptest.NewRequestWithContext(httpx.WithRequestID(t.Context(), "req-400"), http.MethodPatch,
		"/projects/"+project+"/tasks/"+taskID, strings.NewReader(`{"status_id":"`+unknownStatus+`"}`))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("got %d, want 400: %s", rec.Code, rec.Body.String())
	}
	wantMsg := "status_id " + unknownStatus + " not found in project"
	if !strings.Contains(rec.Body.String(), wantMsg) {
		t.Fatalf("body %q does not contain %q", rec.Body.String(), wantMsg)
	}
	logged := logBuf.String()
	for _, want := range []string{"authz denied", "tasks:write", "req-400", "task.status_id", unknownStatus} {
		if !strings.Contains(logged, want) {
			t.Errorf("debug log %q missing %q", logged, want)
		}
	}

	// Bulk PATCH with unknown status_id also returns 400 naming status_id.
	reqBulk := httptest.NewRequestWithContext(t.Context(), http.MethodPatch,
		"/projects/"+project+"/tasks/bulk", strings.NewReader(`{"task_ids":["`+taskID+`"],"status_id":"`+unknownStatus+`"}`))
	recBulk := httptest.NewRecorder()
	r.ServeHTTP(recBulk, reqBulk)
	if recBulk.Code != http.StatusBadRequest || !strings.Contains(recBulk.Body.String(), wantMsg) {
		t.Fatalf("bulk got %d %s, want 400 with %q", recBulk.Code, recBulk.Body.String(), wantMsg)
	}

	// Valid status_id succeeds.
	reqOK := httptest.NewRequestWithContext(t.Context(), http.MethodPatch,
		"/projects/"+project+"/tasks/"+taskID, strings.NewReader(`{"status_id":"`+validStatus+`"}`))
	recOK := httptest.NewRecorder()
	r.ServeHTTP(recOK, reqOK)
	if recOK.Code != http.StatusNoContent {
		t.Fatalf("valid status got %d, want 204: %s", recOK.Code, recOK.Body.String())
	}
}
