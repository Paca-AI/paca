package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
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

func TestListProjects_Sort(t *testing.T) {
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
	if code := serve(nil, "&sort=name"); code != http.StatusOK || called {
		t.Errorf("an unknown sort: %d, by group %v; want it ignored", code, called)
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
