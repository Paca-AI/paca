package router

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/platform/authz/iam"
)

// Deleting documents is its own action, so a role can write them without being
// able to delete them, and the other way round.
func TestDocDeleteGate(t *testing.T) {
	token := issueAccessTokenForRouterTests(t)
	project, id := uuid.NewString(), uuid.NewString()
	inside := []string{"project/" + project, "project/" + project + "/*"}
	role := func(action string) iam.Grant { return projectRole(project, allow([]string{action}, inside...)) }
	writer, deleter := role("docs:write"), role("docs:delete")

	docs := "/api/v1/projects/" + project + "/docs"
	one, folder := docs+"/"+id+"/", docs+"/folders/"+id
	cases := []struct {
		name         string
		grant        iam.Grant
		method, path string
		want         int
	}{
		{"writer edits", writer, http.MethodPatch, one, http.StatusNoContent},
		{"writer cannot delete", writer, http.MethodDelete, one, http.StatusForbidden},
		{"writer renames a folder", writer, http.MethodPatch, folder, http.StatusNoContent},
		{"writer cannot delete a folder", writer, http.MethodDelete, folder, http.StatusForbidden},
		{"writer deletes a comment", writer, http.MethodDelete, one + "comments/" + id, http.StatusNoContent},
		{"deleter deletes", deleter, http.MethodDelete, one, http.StatusNoContent},
		{"deleter deletes a folder", deleter, http.MethodDelete, folder, http.StatusNoContent},
		{"deleter cannot edit", deleter, http.MethodPatch, one, http.StatusForbidden},
	}
	for _, c := range cases {
		found := false
		for _, rt := range walkGates(t, coverageDeps(newTestIAM(&iamUserStore{grants: []iam.Grant{c.grant}}))) {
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
