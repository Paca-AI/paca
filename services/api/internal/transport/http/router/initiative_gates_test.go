package router

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/platform/authz/iam"
)

// Linking a task needs initiatives:write on the initiative AND tasks:read on
// that task; unlinking needs initiatives:write alone.
func TestInitiativeLinkGates(t *testing.T) {
	token := issueAccessTokenForRouterTests(t)
	project, task, initiative := uuid.NewString(), uuid.NewString(), uuid.NewString()
	writer := platformRole(allow([]string{"initiatives:read", "initiatives:write"}, "initiative/*"))
	reader := platformRole(allow([]string{"initiatives:read"}, "initiative/*"))
	member := projectRole(project, allow([]string{"tasks:read"}, "project/"+project, "project/"+project+"/*"))
	hidden := projectRole(project,
		allow([]string{"tasks:read"}, "project/"+project, "project/"+project+"/*"),
		deny([]string{"tasks:read"}, "project/"+project+"/task/"+task))

	link := "/api/v1/initiatives/" + initiative + "/projects/" + project + "/tasks/" + task
	linkProject := "/api/v1/initiatives/" + initiative + "/projects/" + project
	unlink := "/api/v1/initiatives/" + initiative + "/tasks/" + task
	forTask := "/api/v1/projects/" + project + "/tasks/" + task + "/initiatives"
	one := platformRole(allow([]string{"initiatives:read"}, "initiative/"+initiative))

	cases := []struct {
		name         string
		grants       []iam.Grant
		method, path string
		want         int
	}{
		{"writer who reads the task links it", []iam.Grant{writer, member}, http.MethodPut, link, http.StatusNoContent},
		{"writer who cannot read the task", []iam.Grant{writer}, http.MethodPut, link, http.StatusForbidden},
		{"writer denied that one task", []iam.Grant{writer, hidden}, http.MethodPut, link, http.StatusForbidden},
		{"task reader who may not edit initiatives", []iam.Grant{reader, member}, http.MethodPut, link, http.StatusForbidden},
		{"writer who cannot read the project adds it", []iam.Grant{writer}, http.MethodPut, linkProject, http.StatusForbidden},
		{"writer unlinks without project access", []iam.Grant{writer}, http.MethodDelete, unlink, http.StatusNoContent},
		{"writer removes a project without access", []iam.Grant{writer}, http.MethodDelete, linkProject, http.StatusNoContent},
		{"reader cannot unlink", []iam.Grant{reader}, http.MethodDelete, unlink, http.StatusForbidden},
		{"project roles cannot grant initiatives", []iam.Grant{projectRole(project, allow([]string{"*"}, "project/"+project+"/*"))}, http.MethodGet, "/api/v1/initiatives", http.StatusForbidden},
		{"reader lists", []iam.Grant{reader}, http.MethodGet, "/api/v1/initiatives", http.StatusNoContent},
		{"reader sees a task's initiatives", []iam.Grant{reader, member}, http.MethodGet, forTask, http.StatusNoContent},
		{"task access alone", []iam.Grant{member}, http.MethodGet, forTask, http.StatusForbidden},
		{"one initiative grant cannot list", []iam.Grant{one, member}, http.MethodGet, forTask, http.StatusForbidden},
		{"initiative access alone", []iam.Grant{reader}, http.MethodGet, forTask, http.StatusForbidden},
		{"reader denied that task", []iam.Grant{reader, hidden}, http.MethodGet, forTask, http.StatusForbidden},
	}
	for _, c := range cases {
		routes := walkGates(t, coverageDeps(newTestIAM(&iamUserStore{grants: c.grants})))
		found := false
		for _, rt := range routes {
			if rt.method != c.method || !patternMatches(rt.pattern, c.path) {
				continue
			}
			found = true
			req := httptest.NewRequestWithContext(t.Context(), c.method, c.path, nil)
			req.Header.Set("Authorization", "Bearer "+token)
			rec := httptest.NewRecorder()
			rt.handler.ServeHTTP(rec, req)
			if rec.Code != c.want {
				t.Errorf("%s: got %d, want %d", c.name, rec.Code, c.want)
			}
		}
		if !found {
			t.Errorf("%s: no route for %s %s", c.name, c.method, c.path)
		}
	}
}

func patternMatches(pattern, path string) bool {
	p, s := strings.Split(pattern, "/"), strings.Split(path, "/")
	if len(p) != len(s) {
		return false
	}
	for i := range p {
		if p[i] != s[i] && !strings.HasPrefix(p[i], "{") {
			return false
		}
	}
	return true
}
