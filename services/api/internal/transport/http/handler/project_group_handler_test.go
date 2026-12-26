package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	accountdom "github.com/Paca-AI/api/internal/domain/account"
	projectdom "github.com/Paca-AI/api/internal/domain/project"
	projectgroupdom "github.com/Paca-AI/api/internal/domain/projectgroup"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
	"github.com/Paca-AI/api/internal/transport/http/dto"
	"github.com/Paca-AI/api/internal/transport/http/handler"
	httpmw "github.com/Paca-AI/api/internal/transport/http/middleware"
)

// recordingGroupSvc answers with groups and records who asked, under which scope.
type recordingGroupSvc struct {
	projectgroupdom.Service
	groups []*projectgroupdom.Group
	viewer projectgroupdom.Viewer
	scope  *iam.Node
	scoped bool
	set    []projectgroupdom.SetMemberInput
}

func (s *recordingGroupSvc) List(ctx context.Context, v projectgroupdom.Viewer) ([]*projectgroupdom.Group, error) {
	s.viewer = v
	s.scope, s.scoped = iam.ScopeFrom(ctx, "project_group")
	return s.groups, nil
}

func userRouter(user uuid.UUID) chi.Router {
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			next.ServeHTTP(w, req.WithContext(httpmw.WithPrincipal(req.Context(),
				httpmw.Principal{AccountID: user, Kind: accountdom.KindUser, Method: httpmw.MethodSession})))
		})
	})
	return r
}

func platformAllow(resource string, actions ...string) iam.Grant {
	return iam.Grant{RoleID: uuid.NewString(), Policy: &iam.Policy{Statements: []iam.Statement{
		{Effect: iam.EffectAllow, Actions: actions, Resources: []string{resource}},
	}}}
}

func dataOf[T any](t *testing.T, body []byte) T {
	t.Helper()
	var env struct {
		Data T `json:"data"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatal(err)
	}
	return env.Data
}

// The list always runs under a scope: a repository treats a context without one
// as unrestricted.
func TestProjectGroupHandler_List(t *testing.T) {
	user, a, b := uuid.New(), uuid.New(), uuid.New()
	for _, tc := range []struct {
		name        string
		grants      []iam.Grant
		allProjects bool
		denied      bool
		actionsOnA  []string
	}{
		{name: "no rights", denied: true, actionsOnA: []string{}},
		{name: "reads all projects", grants: []iam.Grant{platformAllow("project", "projects:read")}, allProjects: true, denied: true, actionsOnA: []string{}},
		{name: "creates in one group", grants: []iam.Grant{platformAllow("project_group/"+a.String(), "projects:create")}, actionsOnA: []string{"projects:create"}},
		{name: "manages groups", grants: []iam.Grant{platformAllow("project_group/*", "project_groups:*")},
			actionsOnA: []string{"project_groups:read", "project_groups:write"}},
		{name: "assigns one role in one group", grants: []iam.Grant{platformAllow("project_group/"+a.String()+"/role/"+uuid.NewString(), "roles:assign")},
			denied: true, actionsOnA: []string{"roles:assign"}},
		{name: "assigns in another group and in projects", grants: []iam.Grant{
			platformAllow("project_group/"+b.String()+"/role/*", "roles:assign"), platformAllow("project/*", "roles:assign"), platformAllow("role/*", "roles:assign")},
			denied: true, actionsOnA: []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &recordingGroupSvc{groups: []*projectgroupdom.Group{{ID: a, Name: "A", ProjectCount: 2}, {ID: b, Name: "B"}}}
			r := userRouter(user)
			r.Get("/project-groups", handler.NewProjectGroupHandler(svc,
				iam.NewAuthorizer(grantsByPrincipal{iam.User(user.String()): tc.grants}, iam.NewRegistry(), iam.NewAttributeSchema())).List)
			w := do(t, r, http.MethodGet, "/project-groups", nil)
			if w.Code != http.StatusOK {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			if svc.viewer != (projectgroupdom.Viewer{AccountID: user, AllProjects: tc.allProjects}) {
				t.Errorf("viewer = %+v", svc.viewer)
			}
			if !svc.scoped || svc.scope.DeniesAll() != tc.denied {
				t.Errorf("scope = %+v (attached %v)", svc.scope, svc.scoped)
			}
			items := dataOf[struct{ Items []dto.ProjectGroupResponse }](t, w.Body.Bytes()).Items
			if len(items) != 2 || items[0].ID != a || items[0].Name != "A" || items[0].ProjectCount != 2 || !slices.Equal(items[0].Actions, tc.actionsOnA) {
				t.Errorf("items = %+v", items)
			}
		})
	}
}

// notAsked fails the test when the caller's actions on groups are looked up.
type notAsked struct {
	*iam.Authorizer
	t *testing.T
}

func (a notAsked) AuthorizeMany(context.Context, iam.Principal, []iam.Query) ([]iam.Result, error) {
	a.t.Error("asked for the actions on no group")
	return nil, nil
}

// Most installations have no group, and the sidebar asks on every page.
func TestProjectGroupHandler_ListEmpty(t *testing.T) {
	r := userRouter(uuid.New())
	r.Get("/project-groups", handler.NewProjectGroupHandler(&recordingGroupSvc{},
		notAsked{iam.NewAuthorizer(grantsByPrincipal{}, iam.NewRegistry(), iam.NewAttributeSchema()), t}).List)
	w := do(t, r, http.MethodGet, "/project-groups", nil)
	if items := dataOf[map[string]any](t, w.Body.Bytes())["items"]; w.Code != http.StatusOK || items == nil {
		t.Errorf("%d %s, want an empty list", w.Code, w.Body)
	}
}

func (s *recordingGroupSvc) SetMember(_ context.Context, in projectgroupdom.SetMemberInput) (*projectgroupdom.Member, error) {
	s.set = append(s.set, in)
	if len(in.RoleIDs) == 0 {
		return nil, nil
	}
	return &projectgroupdom.Member{AccountID: in.AccountID, Type: "human", Name: "Ann"}, nil
}

// Only an explicit empty list takes somebody out of a group.
func TestProjectGroupHandler_SetMember(t *testing.T) {
	user, group, account, role := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	target := "/project-groups/" + group.String() + "/members/"
	for _, tc := range []struct {
		name, path, body string
		want             int
		roles            []uuid.UUID
	}{
		{"roles", target + account.String(), `{"role_ids":["` + role.String() + `"]}`, http.StatusOK, []uuid.UUID{role}},
		{"no roles", target + account.String(), `{"role_ids":[]}`, http.StatusNoContent, []uuid.UUID{}},
		{"field missing", target + account.String(), `{}`, http.StatusBadRequest, nil},
		{"field null", target + account.String(), `{"role_ids":null}`, http.StatusBadRequest, nil},
		{"not a role id", target + account.String(), `{"role_ids":["x"]}`, http.StatusBadRequest, nil},
		{"no body", target + account.String(), ``, http.StatusBadRequest, nil},
		{"bad account", target + "x", `{"role_ids":[]}`, http.StatusBadRequest, nil},
		{"bad group", "/project-groups/x/members/" + account.String(), `{"role_ids":[]}`, http.StatusBadRequest, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &recordingGroupSvc{}
			r := userRouter(user)
			r.Put("/project-groups/{groupId}/members/{accountId}", handler.NewProjectGroupHandler(svc, nil).SetMember)
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPut, tc.path, strings.NewReader(tc.body))
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if w.Code != tc.want {
				t.Fatalf("%d %s, want %d", w.Code, w.Body, tc.want)
			}
			if tc.roles == nil {
				if len(svc.set) != 0 {
					t.Errorf("stored %+v", svc.set)
				}
				return
			}
			if len(svc.set) != 1 || svc.set[0].GroupID != group || svc.set[0].AccountID != account || !slices.Equal(svc.set[0].RoleIDs, tc.roles) ||
				svc.set[0].By == nil || *svc.set[0].By != user {
				t.Errorf("stored %+v", svc.set)
			}
		})
	}
}

func TestListProjects_SortAndInclude(t *testing.T) {
	user := uuid.New()
	var member *uuid.UUID
	called := false
	svc := &mockProjectSvc{listByGroup: func(_ context.Context, accountID *uuid.UUID, page, pageSize int) ([]*projectdom.Project, int64, error) {
		called, member = true, accountID
		if page != 2 || pageSize != 50 {
			t.Errorf("page %d of %d", page, pageSize)
		}
		return nil, 0, nil
	}}
	serve := func(grants []iam.Grant, query string) int {
		called, member = false, nil
		r := userRouter(user)
		r.Get("/projects", handler.NewProjectHandler(svc,
			iam.NewAuthorizer(grantsByPrincipal{iam.User(user.String()): grants}, iam.NewRegistry(), iam.NewAttributeSchema())).ListProjects)
		return do(t, r, http.MethodGet, "/projects?page=2&page_size=50"+query, nil).Code
	}

	if code := serve(nil, "&sort=group"); code != http.StatusOK || !called || member == nil || *member != user {
		t.Errorf("a member's list by group: %d, called %v, for %v", code, called, member)
	}
	if code := serve([]iam.Grant{platformAllow("project", "projects:read")}, "&sort=group"); code != http.StatusOK || !called || member != nil {
		t.Errorf("everyone's list by group: %d, called %v, for %v", code, called, member)
	}
	if code := serve(nil, ""); code != http.StatusOK || called {
		t.Errorf("the default order: %d, by group %v", code, called)
	}
	for _, query := range []string{"&sort=name", "&include=tasks", "&sort=name&include=open_task_count,tasks"} {
		if code := serve(nil, query); code != http.StatusOK || called {
			t.Errorf("%s: %d, by group %v; unknown values are ignored", query, code, called)
		}
	}
}

type fakeOpenTaskCounter struct {
	asked  [][]uuid.UUID
	counts map[uuid.UUID]int64
	err    error
}

func (f *fakeOpenTaskCounter) CountOpenTasksPerProject(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]int64, error) {
	f.asked = append(f.asked, ids)
	return f.counts, f.err
}

// A count is given only where the caller reads every task: a partial count
// would pass for the project's own. All of them come from one query.
func TestListProjects_OpenTaskCount(t *testing.T) {
	user := uuid.New()
	all, none, partial, empty := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	ids := []uuid.UUID{all, none, partial, empty}
	tasksIn := func(id uuid.UUID, denied ...string) iam.Grant {
		sts := []iam.Statement{{Effect: iam.EffectAllow, Actions: []string{"tasks:read"}, Resources: []string{"project/" + id.String() + "/*"}}}
		if len(denied) > 0 {
			sts = append(sts, iam.Statement{Effect: iam.EffectDeny, Actions: []string{"tasks:read"}, Resources: denied})
		}
		return iam.Grant{RoleID: uuid.NewString(), ProjectID: id.String(), Policy: &iam.Policy{Statements: sts}}
	}
	authorizer := iam.NewAuthorizer(grantsByPrincipal{iam.User(user.String()): {
		tasksIn(all), tasksIn(empty), tasksIn(partial, "project/"+partial.String()+"/task/"+uuid.NewString()),
	}}, iam.NewRegistry(), iam.NewAttributeSchema())
	svc := &mockProjectSvc{listAccessible: func(context.Context, uuid.UUID, int, int) ([]*projectdom.Project, int64, error) {
		out := make([]*projectdom.Project, len(ids))
		for i, id := range ids {
			out[i] = &projectdom.Project{ID: id}
		}
		return out, int64(len(out)), nil
	}}
	counter := &fakeOpenTaskCounter{counts: map[uuid.UUID]int64{all: 3, none: 5, partial: 7}}
	serve := func(query string, opts ...handler.ProjectHandlerOption) (int, map[uuid.UUID]*int64) {
		t.Helper()
		r := userRouter(user)
		r.Get("/projects", handler.NewProjectHandler(svc, authorizer, opts...).ListProjects)
		w := do(t, r, http.MethodGet, "/projects"+query, nil)
		got := map[uuid.UUID]*int64{}
		for _, p := range dataOf[struct{ Items []dto.ProjectResponse }](t, w.Body.Bytes()).Items {
			got[p.ID] = p.OpenTaskCount
		}
		return w.Code, got
	}

	_, got := serve("?include=open_task_count", handler.WithProjectsScoper(authorizer), handler.WithProjectOpenTaskCounts(counter))
	if got[all] == nil || *got[all] != 3 || got[empty] == nil || *got[empty] != 0 {
		t.Errorf("readable projects: %v, %v", got[all], got[empty])
	}
	if got[none] != nil || got[partial] != nil {
		t.Errorf("counted tasks the caller may not all read: %v, %v", got[none], got[partial])
	}
	if len(counter.asked) != 1 || !slices.Equal(counter.asked[0], []uuid.UUID{all, empty}) {
		t.Errorf("queries = %v", counter.asked)
	}

	counter.asked = nil
	_, plain := serve("", handler.WithProjectsScoper(authorizer), handler.WithProjectOpenTaskCounts(counter))
	_, unscoped := serve("?include=open_task_count", handler.WithProjectOpenTaskCounts(counter))
	if plain[all] != nil || unscoped[all] != nil || len(counter.asked) != 0 {
		t.Errorf("counted without being asked, or without a scope: %v, %v, %v", plain[all], unscoped[all], counter.asked)
	}

	counter.err = errors.New("db down")
	if code, _ := serve("?include=open_task_count", handler.WithProjectsScoper(authorizer), handler.WithProjectOpenTaskCounts(counter)); code != http.StatusInternalServerError {
		t.Errorf("a failed count: %d, want 500", code)
	}
}

type fakeShortlist struct{ starred, recent []*projectdom.Project }

func (fakeShortlist) SetStarred(context.Context, uuid.UUID, uuid.UUID, bool) error { return nil }
func (fakeShortlist) RecordOpened(context.Context, uuid.UUID, uuid.UUID) error     { return nil }
func (f fakeShortlist) List(context.Context, uuid.UUID, bool) (starred, recent []*projectdom.Project, err error) {
	return f.starred, f.recent, nil
}

func TestProjectShortlist_OpenTaskCount(t *testing.T) {
	user, starred, hidden, recent := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	readsTasks := func(id uuid.UUID) iam.Grant {
		return iam.Grant{RoleID: uuid.NewString(), ProjectID: id.String(), Policy: &iam.Policy{Statements: []iam.Statement{
			{Effect: iam.EffectAllow, Actions: []string{"tasks:read"}, Resources: []string{"project/" + id.String() + "/*"}},
		}}}
	}
	authorizer := iam.NewAuthorizer(grantsByPrincipal{iam.User(user.String()): {readsTasks(starred), readsTasks(recent)}}, iam.NewRegistry(), iam.NewAttributeSchema())
	counter := &fakeOpenTaskCounter{counts: map[uuid.UUID]int64{starred: 1, hidden: 2, recent: 3}}
	r := userRouter(user)
	r.Get("/shortlist", handler.NewProjectHandler(&mockProjectSvc{}, authorizer,
		handler.WithProjectsScoper(authorizer), handler.WithProjectOpenTaskCounts(counter),
		handler.WithProjectShortlist(fakeShortlist{
			starred: []*projectdom.Project{{ID: starred}, {ID: hidden}},
			recent:  []*projectdom.Project{{ID: recent}},
		})).GetMyProjectShortlist)

	w := do(t, r, http.MethodGet, "/shortlist?include=open_task_count", nil)
	got := dataOf[dto.ProjectShortlistResponse](t, w.Body.Bytes())
	if len(got.Starred) != 2 || len(got.Recent) != 1 || got.Starred[0].ID != starred || got.Recent[0].ID != recent {
		t.Fatalf("shortlist: %d %s", w.Code, w.Body)
	}
	if c := got.Starred[0].OpenTaskCount; c == nil || *c != 1 {
		t.Errorf("starred count = %v", c)
	}
	if c := got.Recent[0].OpenTaskCount; c == nil || *c != 3 {
		t.Errorf("recent count = %v", c)
	}
	if got.Starred[1].OpenTaskCount != nil {
		t.Error("counted tasks the caller may not read")
	}
	if len(counter.asked) != 1 {
		t.Errorf("%d queries, want 1", len(counter.asked))
	}

	plain := dataOf[dto.ProjectShortlistResponse](t, do(t, r, http.MethodGet, "/shortlist", nil).Body.Bytes())
	if plain.Starred[0].OpenTaskCount != nil || len(counter.asked) != 1 {
		t.Error("counted without being asked")
	}
	if w := do(t, r, http.MethodGet, "/shortlist?include=tasks", nil); w.Code != http.StatusOK || strings.Contains(w.Body.String(), "open_task_count") {
		t.Errorf("unknown include: %d %s, want it ignored", w.Code, w.Body)
	}
}

func TestMoveProject_Body(t *testing.T) {
	project, group := uuid.New(), uuid.New()
	var moved []*uuid.UUID
	svc := &mockProjectSvc{moveToGroup: func(_ context.Context, id uuid.UUID, groupID *uuid.UUID) (*projectdom.Project, error) {
		moved = append(moved, groupID)
		return &projectdom.Project{ID: id, ProjectGroupID: groupID}, nil
	}}
	r := userRouter(uuid.New())
	r.Put("/projects/{projectId}/group", handler.NewProjectHandler(svc, nil).MoveProject)
	path := "/projects/" + project.String() + "/group"

	move := func(body string) *httptest.ResponseRecorder {
		return do(t, r, http.MethodPut, path, bytes.NewBufferString(body))
	}

	for _, body := range []string{`{}`, `{"project_group_id":"x"}`} {
		if w := move(body); w.Code != http.StatusBadRequest || len(moved) != 0 {
			t.Errorf("%s: %d, moved %v", body, w.Code, moved)
		}
	}
	w := move(`{"project_group_id":"` + group.String() + `"}`)
	if p := dataOf[dto.ProjectResponse](t, w.Body.Bytes()); w.Code != http.StatusOK || p.ProjectGroupID == nil || *p.ProjectGroupID != group {
		t.Errorf("into a group: %d %s", w.Code, w.Body)
	}
	w = move(`{"project_group_id":null}`)
	if data := dataOf[map[string]any](t, w.Body.Bytes()); w.Code != http.StatusOK || data["project_group_id"] != nil || len(moved) != 2 || moved[1] != nil {
		t.Errorf("out of the group: %d %s", w.Code, w.Body)
	}
	if _, ok := dataOf[map[string]any](t, w.Body.Bytes())["project_group_id"]; !ok {
		t.Error("project_group_id is left out instead of null")
	}
}
