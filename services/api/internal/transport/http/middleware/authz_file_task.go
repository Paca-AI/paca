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

// RequireFileTask adds action on the task when the node a file manager request
// acts on or into is in a task's folder. The files there are the task's
// attachments, so files:write alone must not change them: the caller also needs
// what the task's own attachment routes ask for. A move stays within one task,
// so the node that moves is enough. Declare it after the route's files gate.
func RequireFileTask(a *iam.Authorizer, lookup FileTaskLookup, action iam.Action, projectParam string, target FileTarget) func(http.Handler) http.Handler {
	return RequireAction(a, action, func(r *http.Request) (string, error) {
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
	})
}
