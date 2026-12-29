package middleware

import (
	"context"
	"net/http"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/apierr"
	filedom "github.com/Paca-AI/api/internal/domain/file"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
)

// FileTaskLookup reports the task folder a file manager node of the project is,
// or lies in; nil when it is elsewhere or unknown.
type FileTaskLookup interface {
	TaskFolder(ctx context.Context, projectID, nodeID uuid.UUID) (*filedom.TaskFolder, error)
}

// RequireFileTask adds action on the task wherever a file manager request
// touches a task's folder. The files there are the task's attachments, so
// files:write alone must not change them: the caller also needs what the task's
// own attachment routes ask for. Every target is checked, so a move needs the
// action on the task a file leaves and on the one it joins. Declare it after
// the route's files gate.
func RequireFileTask(a *iam.Authorizer, lookup FileTaskLookup, action iam.Action, projectParam string, targets ...FileTarget) func(http.Handler) http.Handler {
	checks := make([]ActionCheck, len(targets))
	for i, target := range targets {
		checks[i] = ActionCheck{Action: action, Resource: func(r *http.Request) (string, error) {
			id, ok, err := target(r)
			if err != nil {
				return "", err
			}
			if !ok {
				return "", ErrNoResource
			}
			if lookup == nil {
				return "", apierr.New(apierr.CodeInternalError, "authorization not configured")
			}
			pid, err := urlUUID(r, projectParam, "project")
			if err != nil {
				return "", err
			}
			folder, err := lookup.TaskFolder(r.Context(), uuid.MustParse(pid), id)
			if err != nil {
				return "", err
			}
			if folder == nil {
				return "", ErrNoResource
			}
			// A task that is gone has no attributes to load, so only a role that
			// reaches every task passes.
			return "project/" + pid + "/task/" + folder.TaskID.String(), nil
		}}
	}
	return RequireActions(a, checks...)
}

// RequireFileIntoTask adds action on the project when a file manager update
// moves the node named by nodeParam into a task's folder it is not in yet.
// Whoever may read the task reads the files there, so without files:read a
// caller could move a file onto a task to read it.
func RequireFileIntoTask(a *iam.Authorizer, lookup FileTaskLookup, action iam.Action, projectParam, nodeParam string) func(http.Handler) http.Handler {
	return RequireActions(a, ActionCheck{Action: action, Resource: func(r *http.Request) (string, error) {
		parent, moves, err := requestMove(r, DocTreeFileMove)
		if err != nil {
			return "", err
		}
		if !moves || parent == nil {
			return "", ErrNoResource
		}
		if lookup == nil {
			return "", apierr.New(apierr.CodeInternalError, "authorization not configured")
		}
		pid, err := urlUUID(r, projectParam, "project")
		if err != nil {
			return "", err
		}
		node, err := urlUUID(r, nodeParam, "file")
		if err != nil {
			return "", err
		}
		into, err := lookup.TaskFolder(r.Context(), uuid.MustParse(pid), *parent)
		if err != nil {
			return "", err
		}
		if into == nil {
			return "", ErrNoResource
		}
		from, err := lookup.TaskFolder(r.Context(), uuid.MustParse(pid), uuid.MustParse(node))
		if err != nil {
			return "", err
		}
		if from != nil && from.ID == into.ID {
			return "", ErrNoResource
		}
		return "project/" + pid, nil
	}})
}
