package middleware

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/apierr"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
	"github.com/Paca-AI/api/internal/transport/http/presenter"
)

// RequireBulkTasks authorizes a bulk task request that names its tasks in
// body.task_ids: action on every one of them, as project/<projectParam>/task/<id>.
// Any task the caller is not allowed on refuses the whole request, so nothing
// is partially applied for want of access.
//
// With attrs set (bulk update), the body's other fields are the change applied
// to every task, and it is authorized per task as TaskChange authorizes a
// single update: when the body sets the sprint, status, type or assignees, each
// task must be allowed both as it is and as it will be. add_assignee_ids adds
// to each task's current assignees, so the value after is that task's current
// assignees plus the added ones.
//
// More than taskdom.MaxBulkTasks ids is a 400, so one request cannot run an
// unbounded number of checks. A body it cannot read is left to the handler's
// own 400; data after the body's JSON value is a 400. Declare it after the
// route's action gate.
func RequireBulkTasks(a *iam.Authorizer, action iam.Action, projectParam string, members MemberPrincipalLookup, attrs bool) func(http.Handler) http.Handler {
	extract := TaskAttrs(members)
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
			buf, err := peekBodyLimit(r, maxItemsPeekBody)
			if err != nil {
				presenter.Error(w, r, err)
				return
			}
			var body map[string]json.RawMessage
			switch err := decodeSingleJSON(bytes.NewReader(buf), &body); {
			case errors.Is(err, errTrailingJSON):
				presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, err.Error()))
				return
			case err != nil:
				next.ServeHTTP(w, r) // not the shape the handler binds: its 400
				return
			}
			if body, err = foldBodyKeys(body); err != nil {
				presenter.Error(w, r, err)
				return
			}
			var ids []uuid.UUID
			if raw, ok := body["task_ids"]; ok {
				if err := json.Unmarshal(raw, &ids); err != nil {
					next.ServeHTTP(w, r) // the handler's 400
					return
				}
			}
			if len(ids) > taskdom.MaxBulkTasks {
				presenter.Error(w, r, apierr.New(apierr.CodeBadRequest,
					"at most "+strconv.Itoa(taskdom.MaxBulkTasks)+" tasks per request"))
				return
			}

			var change map[string][]string
			var added []string
			if attrs {
				if change, err = extract(r.Context(), body); err != nil {
					presenter.Error(w, r, err)
					return
				}
				if added, err = addedAssigneePrincipals(r, body, members); err != nil {
					presenter.Error(w, r, err)
					return
				}
			}
			if a == nil {
				presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "authorization not configured"))
				return
			}

			seen := make(map[uuid.UUID]struct{}, len(ids))
			for _, id := range ids {
				if _, dup := seen[id]; dup {
					continue
				}
				seen[id] = struct{}{}
				resource := "project/" + projectID + "/task/" + id.String()
				taskAttrs := change
				if added != nil {
					taskAttrs, err = withAddedAssignees(r, a, resource, change, added)
					if errors.Is(err, iam.ErrResourceNotInProject) {
						proceedIfAllowed(w, r, false, nil)
						return
					}
					if err != nil {
						presenter.Error(w, r, err)
						return
					}
				}
				var res iam.Result
				if len(taskAttrs) == 0 {
					res, err = a.Authorize(r.Context(), p, string(action), resource)
				} else {
					res, err = a.AuthorizeChange(r.Context(), p, string(action), resource, taskAttrs)
				}
				if !proceedIfAllowed(w, r, res.Allowed, err) {
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// addedAssigneePrincipals resolves body.add_assignee_ids (project member ids)
// to principal ids. Absent or empty is nil: nothing is added.
func addedAssigneePrincipals(r *http.Request, body map[string]json.RawMessage, members MemberPrincipalLookup) ([]string, error) {
	raw, ok := body["add_assignee_ids"]
	if !ok || string(bytes.TrimSpace(raw)) == "null" {
		return nil, nil
	}
	var memberIDs []uuid.UUID
	if err := json.Unmarshal(raw, &memberIDs); err != nil {
		return nil, apierr.New(apierr.CodeBadRequest, "invalid add_assignee_ids")
	}
	if len(memberIDs) == 0 {
		return nil, nil
	}
	if members == nil {
		return nil, apierr.New(apierr.CodeInternalError, "authorization not configured")
	}
	out := make([]string, 0, len(memberIDs))
	for _, id := range memberIDs {
		pid, err := members.MemberPrincipalID(r.Context(), id)
		if err != nil {
			return nil, err
		}
		out = append(out, pid)
	}
	return out, nil
}

// withAddedAssignees returns change with task.assignee_id set to the task's
// current assignees plus added.
func withAddedAssignees(r *http.Request, a *iam.Authorizer, resource string, change map[string][]string, added []string) (map[string][]string, error) {
	current, err := a.ResourceAttributes(r.Context(), resource, "task.assignee_id")
	if err != nil {
		return nil, err
	}
	after := slices.Clone(current["task.assignee_id"])
	for _, p := range added {
		if !slices.Contains(after, p) {
			after = append(after, p)
		}
	}
	out := make(map[string][]string, len(change)+1)
	for k, v := range change {
		out[k] = v
	}
	out["task.assignee_id"] = after
	return out, nil
}
