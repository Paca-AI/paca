package router

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/platform/authz/iam"
)

// Deleting and commenting are their own actions, so a role can work on tasks
// and discuss them without being able to delete them, and the other way round.
func TestTaskDeleteAndCommentGates(t *testing.T) {
	token := issueAccessTokenForRouterTests(t)
	project, task, comment := uuid.NewString(), uuid.NewString(), uuid.NewString()
	inside := []string{"project/" + project, "project/" + project + "/*"}
	role := func(actions ...string) iam.Grant { return projectRole(project, allow(actions, inside...)) }
	writer, commenter, deleter := role("tasks:write"), role("tasks:comment"), role("tasks:delete")
	keepsOne := projectRole(project,
		allow([]string{"tasks:delete"}, inside...),
		deny([]string{"tasks:delete"}, "project/"+project+"/task/"+task))

	tasks := "/api/v1/projects/" + project + "/tasks"
	one := tasks + "/" + task
	comments := one + "/activities/comments"
	bulk := `{"task_ids":["` + task + `"]}`

	cases := []struct {
		name               string
		grant              iam.Grant
		method, path, body string
		want               int
	}{
		{"writer edits", writer, http.MethodPatch, one, "", http.StatusNoContent},
		{"writer cannot delete", writer, http.MethodDelete, one, "", http.StatusForbidden},
		{"writer cannot bulk delete", writer, http.MethodPost, tasks + "/bulk-delete", bulk, http.StatusForbidden},
		{"writer cannot comment", writer, http.MethodPost, comments, "", http.StatusForbidden},

		{"commenter comments", commenter, http.MethodPost, comments, "", http.StatusNoContent},
		{"commenter edits a comment", commenter, http.MethodPatch, comments + "/" + comment, "", http.StatusNoContent},
		{"commenter deletes a comment", commenter, http.MethodDelete, comments + "/" + comment, "", http.StatusNoContent},
		{"commenter cannot edit the task", commenter, http.MethodPatch, one, "", http.StatusForbidden},
		{"commenter cannot delete the task", commenter, http.MethodDelete, one, "", http.StatusForbidden},

		{"deleter deletes", deleter, http.MethodDelete, one, "", http.StatusNoContent},
		{"deleter bulk deletes", deleter, http.MethodPost, tasks + "/bulk-delete", bulk, http.StatusNoContent},
		{"deleter cannot bulk edit", deleter, http.MethodPost, tasks + "/bulk-update", bulk, http.StatusForbidden},
		{"a deny on one task holds for delete", keepsOne, http.MethodDelete, one, "", http.StatusForbidden},
		{"a deny on one task holds for bulk delete", keepsOne, http.MethodPost, tasks + "/bulk-delete", bulk, http.StatusForbidden},
	}
	for _, c := range cases {
		found := false
		for _, rt := range walkGates(t, coverageDeps(newTestIAM(&iamUserStore{grants: []iam.Grant{c.grant}}))) {
			if rt.method != c.method || !patternMatches(rt.pattern, c.path) {
				continue
			}
			found = true
			req := httptest.NewRequestWithContext(t.Context(), c.method, c.path, strings.NewReader(c.body))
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
