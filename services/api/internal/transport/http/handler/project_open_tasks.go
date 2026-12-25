package handler

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/platform/authz/iam"
	"github.com/Paca-AI/api/internal/transport/http/dto"
	"github.com/Paca-AI/api/internal/transport/http/middleware"
)

// openTaskCounter counts the open tasks of several projects in one query (see
// postgres.TaskRepository.CountOpenTasksPerProject).
type openTaskCounter interface {
	CountOpenTasksPerProject(ctx context.Context, projectIDs []uuid.UUID) (map[uuid.UUID]int64, error)
}

// WithProjectOpenTaskCounts wires the counts of include=open_task_count.
// They also need WithProjectsScoper, which tells whose tasks the caller may read.
func WithProjectOpenTaskCounts(c openTaskCounter) ProjectHandlerOption {
	return func(h *ProjectHandler) { h.openTasks = c }
}

// includesOpenTaskCount reports whether the include query param, a
// comma-separated list, asks for the open task counts.
func includesOpenTaskCount(r *http.Request) bool {
	return slices.Contains(strings.Split(r.URL.Query().Get("include"), ","), "open_task_count")
}

// addOpenTaskCounts sets the open task count of every project whose tasks the
// caller may all read. A partial count would look like the project's own, so
// the others get none.
func (h *ProjectHandler) addOpenTaskCounts(r *http.Request, projects []dto.ProjectResponse) error {
	if h.openTasks == nil || h.scoper == nil || len(projects) == 0 {
		return nil
	}
	principal, err := middleware.IAMPrincipalFrom(r)
	if err != nil {
		return err
	}
	ids := make([]string, len(projects))
	for i, p := range projects {
		ids[i] = p.ID.String()
	}
	scopes, err := h.scoper.ListScopes(r.Context(), principal, string(iam.ActionTasksRead), ids, "task")
	if err != nil {
		return err
	}
	readsAll := func(p dto.ProjectResponse) bool {
		scope, ok := scopes[p.ID.String()]
		return ok && scope.Unrestricted()
	}
	var countable []uuid.UUID
	for _, p := range projects {
		if readsAll(p) {
			countable = append(countable, p.ID)
		}
	}
	counts, err := h.openTasks.CountOpenTasksPerProject(r.Context(), countable)
	if err != nil {
		return err
	}
	for i := range projects {
		if readsAll(projects[i]) {
			count := counts[projects[i].ID]
			projects[i].OpenTaskCount = &count
		}
	}
	return nil
}
