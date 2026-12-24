package handler_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	accountdom "github.com/Paca-AI/api/internal/domain/account"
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
