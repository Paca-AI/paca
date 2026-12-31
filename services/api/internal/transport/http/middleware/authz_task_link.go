package middleware

import (
	"bytes"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/apierr"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
	"github.com/Paca-AI/api/internal/transport/http/presenter"
)

// maxLinkPeekBody bounds the body read to learn which task a link names.
const maxLinkPeekBody = 64 << 10

// RequireLinkTarget authorizes action on the task a link request names in
// body.target_task_id, as project/<projectParam>/task/<id>. The route's
// own gate covers the task in the path; without this one a member could link
// to, and read the summary of, a task their role hides. A task that does not
// exist in the project is denied like one the caller may not read, so the
// response cannot be used to probe ids. A body it cannot read is left to the
// handler's own 400. Declare it after the route's action gate.
func RequireLinkTarget(a *iam.Authorizer, action iam.Action, projectParam string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p, err := IAMPrincipalFrom(r)
			if err != nil {
				presenter.Error(w, r, err)
				return
			}
			projectID, err := urlUUID(r, projectParam, "project")
			if err != nil {
				presenter.Error(w, r, err)
				return
			}
			buf, err := peekBodyLimit(r, maxLinkPeekBody)
			if err != nil {
				presenter.Error(w, r, err)
				return
			}
			var body struct {
				TargetTaskID uuid.UUID `json:"target_task_id"`
			}
			switch err := decodeSingleJSON(bytes.NewReader(buf), &body); {
			case errors.Is(err, errTrailingJSON):
				presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, err.Error()))
				return
			case err != nil || body.TargetTaskID == uuid.Nil:
				next.ServeHTTP(w, r) // the handler's own 400
				return
			}
			if a == nil {
				presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "authorization not configured"))
				return
			}
			resource := "project/" + projectID + "/task/" + body.TargetTaskID.String()
			res, err := a.Authorize(r.Context(), p, string(action), resource)
			if !proceedWithResult(w, r, string(action), resource, p, res, err) {
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
