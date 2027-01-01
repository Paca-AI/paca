package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"golang.org/x/sync/errgroup"

	"github.com/Paca-AI/api/internal/apierr"
	attachmentdom "github.com/Paca-AI/api/internal/domain/attachment"
	notificationdom "github.com/Paca-AI/api/internal/domain/notification"
	projectdom "github.com/Paca-AI/api/internal/domain/project"
	sprintdom "github.com/Paca-AI/api/internal/domain/sprint"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
	"github.com/Paca-AI/api/internal/events"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
	"github.com/Paca-AI/api/internal/platform/messaging"
	"github.com/Paca-AI/api/internal/transport/http/dto"
	"github.com/Paca-AI/api/internal/transport/http/middleware"
	"github.com/Paca-AI/api/internal/transport/http/presenter"
)

// TaskHandler handles task management endpoints.
type TaskHandler struct {
	listScoper      ListScoper
	svc             taskdom.Service
	viewSvc         sprintdom.ViewService
	activitySvc     taskdom.ActivityService
	publisher       *messaging.Publisher
	projectSvc      projectServiceForAssigned
	avatarSvc       attachmentdom.AvatarService
	notificationSvc notificationdom.Service
	autofillRepo    taskdom.AutofillRepository
	memberRepo      projectdom.MemberRepository
}

// NewTaskHandler returns a TaskHandler wired to the task service, view service,
// and activity service.
func NewTaskHandler(svc taskdom.Service, viewSvc sprintdom.ViewService, activitySvc taskdom.ActivityService, opts ...TaskHandlerOption) *TaskHandler {
	h := &TaskHandler{svc: svc, viewSvc: viewSvc, activitySvc: activitySvc}
	for _, opt := range opts {
		opt(h)
	}
	return h
}

// TaskHandlerOption is a functional option for TaskHandler.
type TaskHandlerOption func(*TaskHandler)

// WithTaskListScoper limits task lists, counts and sums to the tasks the
// caller may read, inside the queries (see scopedContext).
func WithTaskListScoper(s ListScoper) TaskHandlerOption {
	return func(h *TaskHandler) { h.listScoper = s }
}

// WithTaskPublisher attaches a Valkey publisher used to enqueue assignment
// events for the NotificationConsumer worker.
func WithTaskPublisher(p *messaging.Publisher) TaskHandlerOption {
	return func(h *TaskHandler) {
		h.publisher = p
	}
}

// WithTaskAvatarService configures avatar URL resolution for activity
// responses (comments/system events show the actor's avatar).
func WithTaskAvatarService(svc attachmentdom.AvatarService) TaskHandlerOption {
	return func(h *TaskHandler) {
		h.avatarSvc = svc
	}
}

// WithTaskNotificationService configures notifying a user (in-app and by
// plugin event) when a task's description newly @mentions them
// (see notificationdom.Service.NotifyTaskDescriptionMentioned).
func WithTaskNotificationService(svc notificationdom.Service) TaskHandlerOption {
	return func(h *TaskHandler) {
		h.notificationSvc = svc
	}
}

// toActivityResponse maps a to an ActivityResponse and, if an AvatarService
// is configured, resolves the actor's avatar keys into presigned display URLs.
func (h *TaskHandler) toActivityResponse(ctx context.Context, a *taskdom.Activity) dto.ActivityResponse {
	resp := dto.ActivityFromEntity(a)
	if h.avatarSvc != nil {
		resp.ActorAvatarURL, _ = h.avatarSvc.ResolveAvatarURL(ctx, a.ActorAvatarKey)
		resp.ActorAvatarThumbURL, _ = h.avatarSvc.ResolveAvatarURL(ctx, a.ActorAvatarThumbKey)
	}
	return resp
}

// assignedToMeMemberLookupConcurrency caps how many per-project ListAllMembers
// lookups ListAssignedToMe issues concurrently while resolving the caller's
// member IDs.
const assignedToMeMemberLookupConcurrency = 20

// projectServiceForAssigned is the minimal project-service surface used by
// ListAssignedToMe to resolve which projects the caller belongs to and their
// per-project member ID — task_assignees references project_members.id, not
// the global user ID, so a membership lookup is required before the tasks
// can be queried.
type projectServiceForAssigned interface {
	ListAccessible(ctx context.Context, accountID uuid.UUID, page, pageSize int) ([]*projectdom.Project, int64, error)
	ListAllMembers(ctx context.Context, projectID uuid.UUID) ([]*projectdom.ProjectMember, error)
	// ListMembers is used to resolve the people behind a page of tasks
	// when a list request asks for include=assignees,reporter.
	ListMembers(ctx context.Context, projectID uuid.UUID, limit int, cursorAfter *string, filter projectdom.MemberFilter) ([]*projectdom.ProjectMember, bool, error)
}

// WithTaskAssignedProjectService wires the project service used by
// ListAssignedToMe. Omitting this option makes ListAssignedToMe respond with
// an empty list.
func WithTaskAssignedProjectService(svc projectServiceForAssigned) TaskHandlerOption {
	return func(h *TaskHandler) {
		h.projectSvc = svc
	}
}

// WithTaskMemberRepository attaches the project member repository used to
// default a new task's reporter to its creator's project_members.id. Without
// it, tasks created without an explicit reporter_id have no reporter.
func WithTaskMemberRepository(repo projectdom.MemberRepository) TaskHandlerOption {
	return func(h *TaskHandler) { h.memberRepo = repo }
}

// checkReporter rejects a reporter that is not an active member of projectID.
// It is a no-op when no member repository is configured.
func (h *TaskHandler) checkReporter(ctx context.Context, projectID, memberID uuid.UUID) error {
	if h.memberRepo == nil {
		return nil
	}
	m, err := h.memberRepo.FindMemberByID(ctx, memberID)
	if errors.Is(err, projectdom.ErrMemberNotFound) || (err == nil && m.ProjectID != projectID) {
		return apierr.New(apierr.CodeBadRequest, "reporter_id must be a member of this project")
	}
	return err
}

// WithTaskAutofillRepository configures recording which fields a user
// explicitly set at task creation — see taskdom.AutofillRepository. Omitting
// this option means no provenance is recorded, so worker.TaskAutofillConsumer
// would treat those fields as still-blank forever; harmless when Jev isn't
// configured at all, but should be wired whenever it is.
func WithTaskAutofillRepository(repo taskdom.AutofillRepository) TaskHandlerOption {
	return func(h *TaskHandler) {
		h.autofillRepo = repo
	}
}

// --- Task Types -------------------------------------------------------------

// ListTaskTypes handles GET /projects/:projectId/task-types.
func (h *TaskHandler) ListTaskTypes(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	types, err := h.svc.ListTaskTypes(r.Context(), projectID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	resp := make([]dto.TaskTypeResponse, 0, len(types))
	for _, t := range types {
		resp = append(resp, dto.TaskTypeFromEntity(t))
	}
	presenter.OK(w, r, map[string]any{"items": resp})
}

// CreateTaskType handles POST /projects/:projectId/task-types.
func (h *TaskHandler) CreateTaskType(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	var req dto.CreateTaskTypeRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	if req.Name == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "name is required"))
		return
	}

	t, err := h.svc.CreateTaskType(r.Context(), taskdom.CreateTaskTypeInput{
		ProjectID:   projectID,
		Name:        req.Name,
		Icon:        req.Icon,
		Color:       req.Color,
		Description: req.Description,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.TaskTypeFromEntity(t))
}

// UpdateTaskType handles PATCH /projects/:projectId/task-types/:typeId.
func (h *TaskHandler) UpdateTaskType(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	typeID, err := parseTaskTypeID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	var req dto.UpdateTaskTypeRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}

	t, err := h.svc.UpdateTaskType(r.Context(), projectID, typeID, taskdom.UpdateTaskTypeInput{
		Name:        req.Name,
		Icon:        req.Icon.Ptr(),
		Color:       req.Color.Ptr(),
		Description: req.Description.Ptr(),
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.TaskTypeFromEntity(t))
}

// DeleteTaskType handles DELETE /projects/:projectId/task-types/:typeId.
func (h *TaskHandler) DeleteTaskType(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	typeID, err := parseTaskTypeID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := h.svc.DeleteTaskType(r.Context(), projectID, typeID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, map[string]any{"message": "task type deleted"})
}

// SetDefaultTaskType handles PUT /projects/:projectId/task-types/:typeId/set-default.
func (h *TaskHandler) SetDefaultTaskType(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	typeID, err := parseTaskTypeID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	t, err := h.svc.SetDefaultTaskType(r.Context(), projectID, typeID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.TaskTypeFromEntity(t))
}

// --- Task Statuses ----------------------------------------------------------

// ListTaskStatuses handles GET /projects/:projectId/task-statuses.
func (h *TaskHandler) ListTaskStatuses(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	statuses, err := h.svc.ListTaskStatuses(r.Context(), projectID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	resp := make([]dto.TaskStatusResponse, 0, len(statuses))
	for _, s := range statuses {
		resp = append(resp, dto.TaskStatusFromEntity(s))
	}
	presenter.OK(w, r, map[string]any{"items": resp})
}

// CreateTaskStatus handles POST /projects/:projectId/task-statuses.
func (h *TaskHandler) CreateTaskStatus(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	var req dto.CreateTaskStatusRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	if req.Name == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "name is required"))
		return
	}
	if req.Category == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "category is required"))
		return
	}

	s, err := h.svc.CreateTaskStatus(r.Context(), taskdom.CreateTaskStatusInput{
		ProjectID: projectID,
		Name:      req.Name,
		Color:     req.Color,
		Position:  req.Position,
		Category:  req.Category,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.TaskStatusFromEntity(s))
}

// UpdateTaskStatus handles PATCH /projects/:projectId/task-statuses/:statusId.
func (h *TaskHandler) UpdateTaskStatus(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	statusID, err := parseTaskStatusID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	var req dto.UpdateTaskStatusRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}

	s, err := h.svc.UpdateTaskStatus(r.Context(), projectID, statusID, taskdom.UpdateTaskStatusInput{
		Name:     req.Name,
		Color:    req.Color,
		Position: req.Position,
		Category: req.Category,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.TaskStatusFromEntity(s))
}

// DeleteTaskStatus handles DELETE /projects/:projectId/task-statuses/:statusId.
func (h *TaskHandler) DeleteTaskStatus(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	statusID, err := parseTaskStatusID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := h.svc.DeleteTaskStatus(r.Context(), projectID, statusID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, map[string]any{"message": "task status deleted"})
}

// SetDefaultTaskStatus handles PUT /projects/:projectId/task-statuses/:statusId/set-default.
func (h *TaskHandler) SetDefaultTaskStatus(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	statusID, err := parseTaskStatusID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	s, err := h.svc.SetDefaultTaskStatus(r.Context(), projectID, statusID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.TaskStatusFromEntity(s))
}

// ReorderTaskStatuses handles PUT /projects/:projectId/task-statuses/positions.
func (h *TaskHandler) ReorderTaskStatuses(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	var req dto.ReorderTaskStatusesRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	if len(req.StatusIDs) == 0 {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "status_ids must not be empty"))
		return
	}

	if err := h.svc.ReorderTaskStatuses(r.Context(), projectID, req.StatusIDs); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.NoContent(w)
}

// --- Tasks ------------------------------------------------------------------

// parseTaskSort resolves the sort_by query parameter into a TaskSort.
// For custom field sort keys the field definition is looked up via the service
// (ListCustomFieldDefinitions is cached, so this is cheap).
// Note: the public "created" key maps to the DB column created_at in applyTaskSort.
func parseTaskSort(ctx context.Context, svc taskdom.Service, projectID uuid.UUID, sortByRaw string) taskdom.TaskSort {
	sortBy := strings.TrimSpace(sortByRaw)
	switch sortBy {
	case "importance", "title", "story_points", "start_date", "due_date", "created":
		return taskdom.TaskSort{By: sortBy}
	case "", "manual":
		return taskdom.TaskSort{}
	default:
		cfs, err := svc.ListCustomFieldDefinitions(ctx, projectID)
		if err != nil {
			return taskdom.TaskSort{}
		}
		for _, cf := range cfs {
			if cf.FieldKey == sortBy {
				optValues := make([]string, len(cf.Options))
				for i, o := range cf.Options {
					optValues[i] = o.Value
				}
				return taskdom.TaskSort{
					By:     sortBy,
					CFType: string(cf.FieldType),
					CFOpts: optValues,
				}
			}
		}
		return taskdom.TaskSort{}
	}
}

// customFieldFilterParam is the wire shape of one entry in the
// custom_field_filters query parameter (a JSON object keyed by field key).
// Which members are meaningful is determined server-side from the field's
// CustomFieldDefinition — see parseCustomFieldFilters.
type customFieldFilterParam struct {
	Values   []string `json:"values,omitempty"`
	Min      *float64 `json:"min,omitempty"`
	Max      *float64 `json:"max,omitempty"`
	After    *string  `json:"after,omitempty"`
	Before   *string  `json:"before,omitempty"`
	Contains *string  `json:"contains,omitempty"`
}

// parseCustomFieldFilters decodes the custom_field_filters query parameter
// (a JSON object keyed by custom field key) and resolves each entry's
// FieldType against the project's custom field definitions — the field type
// is never trusted from the client, since it determines how the value is
// cast in SQL. Unknown field keys are silently ignored (e.g. a stale saved
// view referencing a since-deleted custom field).
func parseCustomFieldFilters(ctx context.Context, svc taskdom.Service, projectID uuid.UUID, raw string) (map[string]taskdom.CustomFieldFilterQuery, error) {
	var parsed map[string]customFieldFilterParam
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return nil, apierr.New(apierr.CodeBadRequest, "invalid custom_field_filters")
	}
	if len(parsed) == 0 {
		return nil, nil
	}
	cfs, err := svc.ListCustomFieldDefinitions(ctx, projectID)
	if err != nil {
		return nil, err
	}
	cfByKey := make(map[string]*taskdom.CustomFieldDefinition, len(cfs))
	for _, cf := range cfs {
		cfByKey[cf.FieldKey] = cf
	}
	resolved := make(map[string]taskdom.CustomFieldFilterQuery, len(parsed))
	for key, p := range parsed {
		cf, ok := cfByKey[key]
		if !ok {
			continue
		}
		resolved[key] = taskdom.CustomFieldFilterQuery{
			FieldType: string(cf.FieldType),
			Values:    p.Values,
			Min:       p.Min,
			Max:       p.Max,
			After:     p.After,
			Before:    p.Before,
			Contains:  p.Contains,
		}
	}
	return resolved, nil
}

// isValidDateString reports whether s is a valid "YYYY-MM-DD" date, matching
// the format the start_date/due_date columns and their filter query params use.
func isValidDateString(s string) bool {
	_, err := time.Parse("2006-01-02", s)
	return err == nil
}

// parseScheduleFilter reads the calendar window query params: scheduled_from
// and scheduled_to (inclusive "YYYY-MM-DD", either may be omitted) or
// unscheduled=true, with scheduled_by choosing the dates that place a task
// (start_and_due, the default, start_date or due_date). It returns nil when
// neither a window nor unscheduled is asked for; scheduled_by alone filters
// nothing.
func parseScheduleFilter(r *http.Request) (*taskdom.ScheduleFilter, error) {
	q := r.URL.Query()
	f := taskdom.ScheduleFilter{By: strings.TrimSpace(q.Get("scheduled_by"))}
	switch f.By {
	case "", taskdom.ScheduleByStartAndDue, taskdom.ScheduleByStartDate, taskdom.ScheduleByDueDate:
	default:
		return nil, apierr.New(apierr.CodeBadRequest, "invalid scheduled_by")
	}
	if raw := strings.TrimSpace(q.Get("scheduled_from")); raw != "" {
		if !isValidDateString(raw) {
			return nil, apierr.New(apierr.CodeBadRequest, "invalid scheduled_from")
		}
		f.From = &raw
	}
	if raw := strings.TrimSpace(q.Get("scheduled_to")); raw != "" {
		if !isValidDateString(raw) {
			return nil, apierr.New(apierr.CodeBadRequest, "invalid scheduled_to")
		}
		f.To = &raw
	}
	if f.From != nil && f.To != nil && *f.From > *f.To {
		return nil, apierr.New(apierr.CodeBadRequest, "scheduled_from is after scheduled_to")
	}
	switch raw := strings.TrimSpace(q.Get("unscheduled")); raw {
	case "", "false":
	case "true":
		f.Unscheduled = true
	default:
		return nil, apierr.New(apierr.CodeBadRequest, "invalid unscheduled")
	}
	if f.Unscheduled && (f.From != nil || f.To != nil) {
		return nil, apierr.New(apierr.CodeBadRequest, "unscheduled cannot be combined with scheduled_from or scheduled_to")
	}
	if !f.Unscheduled && f.From == nil && f.To == nil {
		return nil, nil
	}
	return &f, nil
}

// importanceRangeParam is the wire shape of one entry in the
// importance_ranges query parameter (a JSON array of inclusive [min,max]
// ranges, OR'd together — see taskdom.TaskFilter.ImportanceRanges).
type importanceRangeParam struct {
	Min int `json:"min"`
	Max int `json:"max"`
}

// parseImportanceRanges decodes the importance_ranges query parameter.
func parseImportanceRanges(raw string) ([]taskdom.IntRange, error) {
	var parsed []importanceRangeParam
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return nil, apierr.New(apierr.CodeBadRequest, "invalid importance_ranges")
	}
	ranges := make([]taskdom.IntRange, 0, len(parsed))
	for _, p := range parsed {
		if p.Min > p.Max {
			return nil, apierr.New(apierr.CodeBadRequest, "invalid importance_ranges: min > max")
		}
		ranges = append(ranges, taskdom.IntRange{Min: p.Min, Max: p.Max})
	}
	return ranges, nil
}

// parseTaskFilter builds a TaskFilter from the filter query params shared by
// ListTasks and CountTasks (everything except the pagination cursor).
func (h *TaskHandler) parseTaskFilter(r *http.Request, projectID uuid.UUID) (taskdom.TaskFilter, error) {
	filter := taskdom.TaskFilter{}

	if raw := r.URL.Query().Get("sprint_id"); raw != "" {
		if strings.EqualFold(strings.TrimSpace(raw), "null") {
			filter.BacklogOnly = true
		} else {
			id, err := uuid.Parse(raw)
			if err != nil {
				return filter, apierr.New(apierr.CodeBadRequest, "invalid sprint_id")
			}
			filter.SprintID = &id
		}
	}
	if ids, err := parseQueryUUIDs(r.URL.Query().Get("sprint_ids")); err != nil {
		return filter, apierr.New(apierr.CodeBadRequest, "invalid sprint_ids")
	} else if len(ids) > 0 {
		filter.SprintIDs = ids
		filter.BacklogOnly = false
		filter.SprintID = nil
	}
	if raw := r.URL.Query().Get("status_id"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			return filter, apierr.New(apierr.CodeBadRequest, "invalid status_id")
		}
		filter.StatusID = &id
	}
	if ids, err := parseQueryUUIDs(r.URL.Query().Get("status_ids")); err != nil {
		return filter, apierr.New(apierr.CodeBadRequest, "invalid status_ids")
	} else if len(ids) > 0 {
		filter.StatusIDs = ids
	}
	if raw := r.URL.Query().Get("assignee_id"); raw != "" {
		if strings.EqualFold(strings.TrimSpace(raw), "null") {
			filter.AssigneeNull = true
		} else {
			id, err := uuid.Parse(raw)
			if err != nil {
				return filter, apierr.New(apierr.CodeBadRequest, "invalid assignee_id")
			}
			filter.AssigneeID = &id
		}
	}
	if ids, err := parseQueryUUIDs(r.URL.Query().Get("assignee_ids")); err != nil {
		return filter, apierr.New(apierr.CodeBadRequest, "invalid assignee_ids")
	} else if len(ids) > 0 {
		filter.AssigneeIDs = ids
	}
	if ids, err := parseQueryUUIDs(r.URL.Query().Get("reporter_ids")); err != nil {
		return filter, apierr.New(apierr.CodeBadRequest, "invalid reporter_ids")
	} else if len(ids) > 0 {
		filter.ReporterIDs = ids
	}
	if ids, err := parseQueryUUIDs(r.URL.Query().Get("task_type_ids")); err != nil {
		return filter, apierr.New(apierr.CodeBadRequest, "invalid task_type_ids")
	} else if len(ids) > 0 {
		filter.TaskTypeIDs = ids
	}
	if raw := r.URL.Query().Get("task_type_id"); raw != "" {
		if strings.EqualFold(strings.TrimSpace(raw), "null") {
			filter.TaskTypeNull = true
		} else {
			id, err := uuid.Parse(raw)
			if err != nil {
				return filter, apierr.New(apierr.CodeBadRequest, "invalid task_type_id")
			}
			filter.TaskTypeIDs = []uuid.UUID{id}
		}
	}
	if raw := r.URL.Query().Get("parent_task_id"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			return filter, apierr.New(apierr.CodeBadRequest, "invalid parent_task_id")
		}
		filter.ParentTaskID = &id
	}
	filter.ExcludeSubtasks = filter.ParentTaskID == nil && r.URL.Query().Get("exclude_subtasks") == "true"
	if raw := r.URL.Query().Get("epic_id"); raw != "" {
		if strings.EqualFold(strings.TrimSpace(raw), "null") {
			filter.EpicNull = true
		} else {
			id, err := uuid.Parse(raw)
			if err != nil {
				return filter, apierr.New(apierr.CodeBadRequest, "invalid epic_id")
			}
			filter.EpicIDs = []uuid.UUID{id}
		}
	}
	if ids, err := parseQueryUUIDs(r.URL.Query().Get("epic_ids")); err != nil {
		return filter, apierr.New(apierr.CodeBadRequest, "invalid epic_ids")
	} else if len(ids) > 0 {
		filter.EpicIDs = ids
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("epic_depth")); raw != "" {
		depth, err := strconv.Atoi(raw)
		if err != nil || depth < 1 || depth > taskdom.MaxEpicDepth {
			return filter, apierr.New(apierr.CodeBadRequest, fmt.Sprintf("invalid epic_depth: must be between 1 and %d", taskdom.MaxEpicDepth))
		}
		filter.EpicDepth = depth
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("search")); raw != "" {
		filter.Search = &raw
		filter.SearchContent = r.URL.Query().Get("search_content") == "true"
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("custom_field_filters")); raw != "" {
		cfFilters, err := parseCustomFieldFilters(r.Context(), h.svc, projectID, raw)
		if err != nil {
			return filter, err
		}
		filter.CustomFieldFilters = cfFilters
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("start_date_after")); raw != "" {
		if !isValidDateString(raw) {
			return filter, apierr.New(apierr.CodeBadRequest, "invalid start_date_after")
		}
		filter.StartDateAfter = &raw
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("start_date_before")); raw != "" {
		if !isValidDateString(raw) {
			return filter, apierr.New(apierr.CodeBadRequest, "invalid start_date_before")
		}
		filter.StartDateBefore = &raw
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("due_date_after")); raw != "" {
		if !isValidDateString(raw) {
			return filter, apierr.New(apierr.CodeBadRequest, "invalid due_date_after")
		}
		filter.DueDateAfter = &raw
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("due_date_before")); raw != "" {
		if !isValidDateString(raw) {
			return filter, apierr.New(apierr.CodeBadRequest, "invalid due_date_before")
		}
		filter.DueDateBefore = &raw
	}
	schedule, err := parseScheduleFilter(r)
	if err != nil {
		return filter, err
	}
	filter.Schedule = schedule
	if raw := strings.TrimSpace(r.URL.Query().Get("story_points_min")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil {
			return filter, apierr.New(apierr.CodeBadRequest, "invalid story_points_min")
		}
		filter.StoryPointsMin = &v
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("story_points_max")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil {
			return filter, apierr.New(apierr.CodeBadRequest, "invalid story_points_max")
		}
		filter.StoryPointsMax = &v
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("importance_ranges")); raw != "" {
		ranges, err := parseImportanceRanges(raw)
		if err != nil {
			return filter, err
		}
		filter.ImportanceRanges = ranges
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("tags")); raw != "" {
		var tags []string
		for _, tag := range strings.Split(raw, ",") {
			if tag = strings.TrimSpace(tag); tag != "" {
				tags = append(tags, tag)
			}
		}
		filter.Tags = tags
	}
	if by := strings.TrimSpace(r.URL.Query().Get("group_by")); by != "" {
		group, err := h.parseTaskGroup(r, projectID, by)
		if err != nil {
			return filter, err
		}
		filter.Group = group
	}
	if by := strings.TrimSpace(r.URL.Query().Get("swimlane_by")); by != "" {
		key := r.URL.Query().Get("swimlane_key")
		// Without a key swimlane_by only shapes the task view, not a filter.
		if key != "" {
			fieldType, err := h.groupFieldType(r.Context(), projectID, by)
			if err != nil {
				return filter, err
			}
			filter.Lane = &taskdom.TaskGroup{By: by, Key: key, FieldType: fieldType}
		}
	}
	return filter, nil
}

// parseTaskGroup builds the TaskGroup a listing is narrowed to from
// group_by=<dimension> and group_key=<group>. A custom field's type is
// resolved from its definition; a key that names no custom field is a bad
// request.
func (h *TaskHandler) parseTaskGroup(r *http.Request, projectID uuid.UUID, by string) (*taskdom.TaskGroup, error) {
	key := r.URL.Query().Get("group_key")
	if key == "" {
		return nil, apierr.New(apierr.CodeBadRequest, "group_key is required with group_by")
	}
	group := &taskdom.TaskGroup{By: by, Key: key}
	fieldType, err := h.groupFieldType(r.Context(), projectID, by)
	if err != nil {
		return nil, err
	}
	group.FieldType = fieldType
	return group, nil
}

// groupFieldType returns the custom field type behind a group_by / column_by
// value, or "" when it names a built-in dimension.
func (h *TaskHandler) groupFieldType(ctx context.Context, projectID uuid.UUID, by string) (string, error) {
	switch by {
	case taskdom.GroupByStatus, taskdom.GroupBySprint, taskdom.GroupByAssignee,
		taskdom.GroupByReporter, taskdom.GroupByType, taskdom.GroupByImportance, taskdom.GroupByTags:
		return "", nil
	}
	cfs, err := h.svc.ListCustomFieldDefinitions(ctx, projectID)
	if err != nil {
		return "", err
	}
	for _, cf := range cfs {
		if cf.FieldKey == by {
			return string(cf.FieldType), nil
		}
	}
	return "", apierr.New(apierr.CodeBadRequest, "unknown group_by")
}

// ListTaskColumns handles GET /projects/:projectId/tasks/columns?column_by=<dim>.
// It lists the columns of a group-by dimension whose columns come from the
// data: tags, assignees, reporters and the values of a free-valued custom
// field. It accepts the same filters as ListTasks (so a view's own filters
// narrow the columns); each column is then listed with ListTasks'
// group_by=<dim>&group_key=<key>, plus the "no value" column every dimension
// has. Dimensions with a fixed set of columns (status, sprint, type,
// importance) are a bad request: the client already holds those.
func (h *TaskHandler) ListTaskColumns(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	by := strings.TrimSpace(r.URL.Query().Get("column_by"))
	if by == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "column_by is required"))
		return
	}
	switch by {
	case taskdom.GroupByStatus, taskdom.GroupBySprint, taskdom.GroupByType, taskdom.GroupByImportance:
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "column_by has a fixed set of columns"))
		return
	}
	if _, err := h.groupFieldType(r.Context(), projectID, by); err != nil {
		presenter.Error(w, r, err)
		return
	}
	filter, err := h.parseTaskFilter(r, projectID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	scopeCtx, err := scopedContext(r, h.listScoper, iam.ActionTasksRead, projectID, "task")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	columns, err := h.svc.ListGroupColumns(scopeCtx, projectID, filter, by)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	truncated := len(columns) > taskdom.MaxGroupColumns
	if truncated {
		columns = columns[:taskdom.MaxGroupColumns]
	}
	out := make([]map[string]any, len(columns))
	for i, c := range columns {
		out[i] = map[string]any{"key": c.Key, "label": c.Label, "count": c.Count}
	}
	presenter.OK(w, r, map[string]any{"columns": out, "truncated": truncated})
}

// ListTags handles GET /projects/:projectId/tasks/tags. It returns every
// distinct tag used by a non-deleted task the caller may read, sorted
// alphabetically, so clients can offer existing tags when editing a task or
// building a tag filter instead of free-typing new ones.
func (h *TaskHandler) ListTags(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	scopeCtx, err := scopedContext(r, h.listScoper, iam.ActionTasksRead, projectID, "task")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	tags, err := h.svc.ListDistinctTags(scopeCtx, projectID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if tags == nil {
		tags = []string{}
	}
	presenter.OK(w, r, map[string]any{"items": tags})
}

// ListTasks handles GET /projects/:projectId/tasks.
// Supported filter query params:
//   - sprint_id=<uuid>|null or sprint_ids=<uuid,uuid>
//   - status_id=<uuid> or status_ids=<uuid,uuid>
//   - assignee_id=<uuid> or assignee_ids=<uuid,uuid>
//   - reporter_ids=<uuid,uuid>
//   - task_type_ids=<uuid,uuid>
//   - parent_task_id=<uuid>
//   - exclude_subtasks=true (omit tasks whose parent is a non-Epic task in the same sprint; ignored with parent_task_id)
//   - epic_ids=<uuid,uuid> (tasks under any of these epics, however deep up
//     to epic_depth; combines with the sprint filters) and/or epic_id=null
//     (tasks under no epic)
//   - epic_depth=<1-5> (levels of subtasks the epic filters walk; default 3)
//   - search=<text> (matches title or "#<task_number>", case-insensitive)
//   - search_content=true (with search: also match description text)
//   - custom_field_filters=<json> (object keyed by custom field key; see
//     customFieldFilterParam for the shape of each entry)
//   - start_date_after=<YYYY-MM-DD>, start_date_before=<YYYY-MM-DD>
//   - due_date_after=<YYYY-MM-DD>, due_date_before=<YYYY-MM-DD>
//   - scheduled_from=<YYYY-MM-DD>, scheduled_to=<YYYY-MM-DD> (tasks placed on
//     at least one day of the window) or unscheduled=true (tasks placed
//     nowhere), with scheduled_by=start_and_due|start_date|due_date choosing
//     the dates that place a task (see taskdom.ScheduleFilter)
//   - story_points_min=<int>, story_points_max=<int>
//   - importance_ranges=<json> (array of {"min":int,"max":int}, OR'd together)
//   - tags=<tag,tag,...> (matches tasks with ANY of these tags)
//   - group_by=<dimension>&group_key=<key> (only the tasks in one group of a
//     group-by dimension; see taskdom.TaskGroup for the keys)
//   - swimlane_by=<dimension>&swimlane_key=<key> (only the tasks in one
//     swimlane of a task view; see GetTaskView)
//   - include=assignees,reporter (embed the people behind assignee_ids /
//     reporter_id in each task as "assignees" / "reporter")
func (h *TaskHandler) ListTasks(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	pageSize, err := parsePageSize(r, 20, 200)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	include, err := parseTaskInclude(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	filter, err := h.parseTaskFilter(r, projectID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if cursorRaw := r.URL.Query().Get("cursor"); cursorRaw != "" {
		filter.CursorAfter = &cursorRaw
	}
	sort := parseTaskSort(r.Context(), h.svc, projectID, r.URL.Query().Get("sort_by"))

	// The page, the total and the sum are all computed over the tasks the
	// caller may read: the scope is applied by the repository in each query.
	scopeCtx, err := scopedContext(r, h.listScoper, iam.ActionTasksRead, projectID, "task")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	var posMap map[uuid.UUID]*sprintdom.ViewTaskPosition
	if raw := r.URL.Query().Get("view_id"); raw != "" {
		viewID, err := uuid.Parse(raw)
		if err != nil {
			presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "invalid view_id"))
			return
		}
		positions, err := h.viewSvc.ListTaskPositions(scopeCtx, projectID, viewID)
		if err != nil {
			presenter.Error(w, r, err)
			return
		}
		posMap = make(map[uuid.UUID]*sprintdom.ViewTaskPosition, len(positions))
		for _, p := range positions {
			cp := p
			posMap[p.TaskID] = cp
		}
		// When no explicit sort_by is requested (manual sort), order by the saved
		// view positions so the first page reflects the user's manual order.
		if sort.By == "" {
			sort.By = "view_position"
			sort.ViewID = &viewID
		}
	}

	// Count without cursor so the total reflects all matching tasks, not just the current page.
	aggFilter := filter
	aggFilter.CursorAfter = nil
	// Optionally sum a numeric field across all matching tasks.
	// Returns null in the response when sum_field is absent or "count".
	sumField := strings.TrimSpace(r.URL.Query().Get("sum_field"))

	var (
		tasks      []*taskdom.Task
		hasMore    bool
		totalCount int64
		fieldSumV  float64
	)
	g, gctx := errgroup.WithContext(scopeCtx)
	g.Go(func() error {
		var err error
		tasks, hasMore, err = h.svc.ListTasks(gctx, projectID, filter, pageSize, sort)
		return err
	})
	g.Go(func() error {
		var err error
		totalCount, err = h.svc.CountTasks(gctx, projectID, aggFilter)
		return err
	})
	if sumField != "" && sumField != "count" {
		g.Go(func() error {
			var err error
			fieldSumV, err = h.svc.SumTaskField(gctx, projectID, aggFilter, sumField)
			return err
		})
	}
	if err := g.Wait(); err != nil {
		presenter.Error(w, r, err)
		return
	}

	var fieldSum *float64
	if sumField != "" && sumField != "count" {
		fieldSum = &fieldSumV
	}

	resp := make([]dto.TaskResponse, 0, len(tasks))
	for _, t := range tasks {
		r := dto.TaskFromEntity(t)
		if pos, ok := posMap[t.ID]; ok {
			r.ViewPosition = &pos.Position
			r.ViewGroupKey = pos.GroupKey
		}
		resp = append(resp, r)
	}
	if include.people {
		if err := h.attachPeople(scopeCtx, tasks, resp); err != nil {
			presenter.Error(w, r, err)
			return
		}
	}

	var nextCursor *string
	if hasMore && len(tasks) > 0 {
		last := tasks[len(tasks)-1]
		s := taskdom.EncodeTaskCursor(last, sort)
		nextCursor = &s
	}
	presenter.OK(w, r, map[string]any{
		"items":       resp,
		"page_size":   pageSize,
		"next_cursor": nextCursor,
		"total_count": totalCount,
		"field_sum":   fieldSum,
	})
}

// ListAssignedToMe handles GET /users/me/tasks. It returns open (non-done)
// tasks assigned to the authenticated user across every project they belong
// to, ordered by importance (most important first) then created_at (oldest
// first), keyset-paginated via the same opaque "cursor" query param used by
// ListTasks. Powers the cross-project "assigned to me" widget on the home page.
func (h *TaskHandler) ListAssignedToMe(w http.ResponseWriter, r *http.Request) {
	accountID, ok := requireAccountID(w, r)
	if !ok {
		return
	}

	pageSize, err := parsePageSize(r, 10, 100)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	include, err := parseTaskInclude(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	cursor := parseCursorParam(r)

	empty := func() {
		presenter.OK(w, r, map[string]any{
			"items":       []dto.TaskResponse{},
			"page_size":   pageSize,
			"next_cursor": nil,
		})
	}

	if h.projectSvc == nil {
		empty()
		return
	}

	projects, _, err := h.projectSvc.ListAccessible(r.Context(), accountID, 1, 10000)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if len(projects) == 0 {
		empty()
		return
	}

	// Resolve the caller's project_members.id in each project — task
	// assignment is stored by member ID, not user ID. Capped so a caller
	// belonging to many projects can't fan out unbounded concurrent lookups.
	g, gctx := errgroup.WithContext(r.Context())
	g.SetLimit(assignedToMeMemberLookupConcurrency)
	var mu sync.Mutex
	var memberIDs []uuid.UUID
	var memberProjects []uuid.UUID
	for _, p := range projects {
		projectID := p.ID
		g.Go(func() error {
			members, listErr := h.projectSvc.ListAllMembers(gctx, projectID)
			if errors.Is(listErr, projectdom.ErrNotFound) {
				// Deleted since ListAccessible: it has no tasks to list, and
				// one project going away must not fail the caller's whole list.
				return nil
			}
			if listErr != nil {
				return listErr
			}
			for _, m := range members {
				if m.AccountID == accountID {
					mu.Lock()
					memberIDs = append(memberIDs, m.ID)
					memberProjects = append(memberProjects, projectID)
					mu.Unlock()
					break
				}
			}
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		presenter.Error(w, r, err)
		return
	}
	if len(memberIDs) == 0 {
		empty()
		return
	}

	// Each project the caller has an assignment in contributes the scope of the
	// tasks they may read there, applied by the repository inside the query.
	// One batched authorizer query instead of one per project.
	listCtx, err := h.projectScopesContext(r, memberProjects)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	tasks, hasMore, err := h.svc.ListAssignedTasks(listCtx, memberIDs, pageSize, cursor)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	resp := make([]dto.TaskResponse, 0, len(tasks))
	for _, t := range tasks {
		resp = append(resp, dto.TaskFromEntity(t))
	}
	if include.people {
		if err := h.attachPeople(r.Context(), tasks, resp); err != nil {
			presenter.Error(w, r, err)
			return
		}
	}

	var nextCursor *string
	if hasMore && len(tasks) > 0 {
		s := taskdom.EncodeTaskCursor(tasks[len(tasks)-1], taskdom.TaskSort{By: "importance"})
		nextCursor = &s
	}
	presenter.OK(w, r, map[string]any{
		"items":       resp,
		"page_size":   pageSize,
		"next_cursor": nextCursor,
	})
}

// ListWaitingTasks handles GET /users/me/waiting-tasks. It returns open
// (non-done) tasks across every project the authenticated user can access,
// ordered by updated_at ascending — the tasks that have been sitting the
// longest without activity. No keyset cursor: the widget shows at most
// page_size items and a has_more flag. Powers the cross-project "waiting
// tasks" widget on the home page.
func (h *TaskHandler) ListWaitingTasks(w http.ResponseWriter, r *http.Request) {
	accountID, ok := requireAccountID(w, r)
	if !ok {
		return
	}

	pageSize, err := parsePageSize(r, 10, 100)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	include, err := parseTaskInclude(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	empty := func() {
		presenter.OK(w, r, map[string]any{
			"items":     []dto.TaskResponse{},
			"page_size": pageSize,
			"has_more":  false,
		})
	}

	if h.projectSvc == nil {
		empty()
		return
	}

	projects, _, err := h.projectSvc.ListAccessible(r.Context(), accountID, 1, 10000)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if len(projects) == 0 {
		empty()
		return
	}
	projectIDs := make([]uuid.UUID, 0, len(projects))
	for _, p := range projects {
		projectIDs = append(projectIDs, p.ID)
	}

	// Each accessible project contributes the scope of the tasks the caller
	// may read there, applied by the repository inside the query. One batched
	// authorizer query instead of one per project.
	listCtx, err := h.projectScopesContext(r, projectIDs)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	tasks, hasMore, err := h.svc.ListWaitingTasks(listCtx, projectIDs, pageSize)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	resp := make([]dto.TaskResponse, 0, len(tasks))
	for _, t := range tasks {
		resp = append(resp, dto.TaskFromEntity(t))
	}
	if include.people {
		if err := h.attachPeople(r.Context(), tasks, resp); err != nil {
			presenter.Error(w, r, err)
			return
		}
	}

	presenter.OK(w, r, map[string]any{
		"items":     resp,
		"page_size": pageSize,
		"has_more":  hasMore,
	})
}

// GetTask handles GET /projects/:projectId/tasks/:taskId.
func (h *TaskHandler) GetTask(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	taskID, err := parseTaskID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	t, err := h.svc.GetTask(r.Context(), projectID, taskID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.TaskFromEntity(t))
}

// GetTaskByNumber handles GET /projects/:projectId/tasks/by-number/:taskNumber.
// It looks up a task by its project-scoped sequential number.
func (h *TaskHandler) GetTaskByNumber(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var taskNumber int64
	if _, err := fmt.Sscanf(chi.URLParam(r, "taskNumber"), "%d", &taskNumber); err != nil || taskNumber < 1 {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "invalid task number"))
		return
	}
	t, err := h.svc.GetTaskByNumber(r.Context(), projectID, taskNumber)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.TaskFromEntity(t))
}

// GetTaskByKey handles GET /tasks/by-key/:taskKey.
// It looks up a task by its project prefix and sequential number (e.g. PRJ-1).
func (h *TaskHandler) GetTaskByKey(w http.ResponseWriter, r *http.Request) {
	prefix, taskNumber, ok := taskdom.ParseTaskKey(chi.URLParam(r, "taskKey"))
	if !ok {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "invalid task key"))
		return
	}
	t, err := h.svc.GetTaskByKey(r.Context(), prefix, taskNumber)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.TaskFromEntity(t))
}

// CreateTask handles POST /projects/:projectId/tasks.
func (h *TaskHandler) CreateTask(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	// Body is buffered (rather than using middleware.BindJSON's streaming
	// decode) so it can be decoded twice: once into the typed DTO as usual,
	// and once into rawFields to see which top-level keys the client
	// actually sent — needed only to disambiguate CreateTaskRequest.
	// Importance (a bare int, so JSON-absent and JSON-`0` otherwise decode
	// identically) for userSetFieldKeys below.
	body, err := io.ReadAll(r.Body)
	if err != nil {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "failed to read request body"))
		return
	}
	var req dto.CreateTaskRequest
	if err := json.Unmarshal(body, &req); err != nil {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, err.Error()))
		return
	}
	var rawFields map[string]json.RawMessage
	_ = json.Unmarshal(body, &rawFields) // best-effort; req above already validated the body decodes

	if req.Description != nil {
		if err := dto.ValidateBlockNoteContent(*req.Description); err != nil {
			presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "description: "+err.Error()))
			return
		}
	}

	// An explicit reporter must be a member of this project; otherwise default
	// it to whoever is creating the task. A caller with no project membership
	// (e.g. an admin) just gets none; any other lookup failure is surfaced.
	reporterID := req.ReporterID
	if reporterID != nil {
		if err := h.checkReporter(r.Context(), projectID, *reporterID); err != nil {
			presenter.Error(w, r, err)
			return
		}
	} else if h.memberRepo != nil {
		id, err := callerMemberID(r, h.memberRepo, projectID)
		switch {
		case err == nil:
			reporterID = &id
		case isNoProjectMembership(err):
		default:
			presenter.Error(w, r, err)
			return
		}
	}

	t, err := h.svc.CreateTask(r.Context(), taskdom.CreateTaskInput{
		ProjectID:      projectID,
		TaskTypeID:     req.TaskTypeID,
		StatusID:       req.StatusID,
		SprintID:       req.SprintID,
		ParentTaskID:   req.ParentTaskID,
		Title:          req.Title,
		Description:    req.NormalizedDescription(),
		Importance:     req.Importance,
		StoryPoints:    req.StoryPoints,
		AssigneeIDs:    req.AssigneeIDs,
		ReporterID:     reporterID,
		CustomFields:   req.CustomFields,
		StartDate:      req.StartDate,
		DueDate:        req.DueDate,
		Tags:           req.Tags,
		AssignmentMode: req.AssignmentMode,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	// Record which fields the user explicitly provided (best-effort), scoped
	// to the fields worker.TaskAutofillConsumer might otherwise fill in —
	// see taskdom.AutofillRepository's doc comment. custom_fields keys are
	// read from the already-decoded map (no absent/explicit-null ambiguity
	// there), but the rest need rawFields: Importance is a bare int (JSON
	// absence and JSON 0 are indistinguishable), Tags is a bare []string
	// (JSON absence and an explicit empty array are indistinguishable), and
	// TaskTypeID/ParentTaskID are pointers that are still nil for both
	// "omitted" and "explicitly set to null" — checking rawFields instead
	// treats an explicit null as user-set too (the user deliberately cleared
	// it), not as something autofill should still try to fill.
	if h.autofillRepo != nil {
		userSetFieldKeys := make([]string, 0, len(req.CustomFields)+5)
		for _, key := range []string{"importance", "task_type_id", "story_points", "tags", "parent_task_id"} {
			if _, ok := rawFields[key]; ok {
				userSetFieldKeys = append(userSetFieldKeys, key)
			}
		}
		for key := range req.CustomFields {
			userSetFieldKeys = append(userSetFieldKeys, "custom:"+key)
		}
		if len(userSetFieldKeys) > 0 {
			if err := h.autofillRepo.RecordUserSetFields(r.Context(), t.ID, userSetFieldKeys); err != nil {
				// Best-effort: a failure here just means autofill might later
				// fill in a field this request explicitly set, not that the
				// request itself failed — but it's worth a log line since it's
				// a silent gap in the "never overwrite a human-set field"
				// guarantee (see taskdom.AutofillRepository's doc comment).
				slog.Warn("task handler: failed to record user-set fields", "task_id", t.ID, "err", err)
			}
		}
	}

	// Record creation activity (best-effort).
	if actorID, ok := middleware.ActorIDFromContext(r.Context()); ok {
		// assignment_mode: TaskAutoAssignConsumer starts a picked agent for the
		// creator only when it was them who chose "auto".
		content, _ := json.Marshal(map[string]any{"title": t.Title, "assignment_mode": t.AssignmentMode})
		_ = h.activitySvc.RecordActivity(r.Context(), taskdom.RecordActivityInput{
			TaskID:       t.ID,
			ProjectID:    projectID,
			ActorID:      &actorID,
			ActivityType: taskdom.ActivityTypeTaskCreated,
			Content:      content,
			Snapshot:     dto.TaskSnapshot(t),
		})

		// Enqueue one assignment event per assignee so the NotificationConsumer
		// can create the in-app notification asynchronously (best-effort).
		for _, memberID := range req.AssigneeIDs {
			_ = events.PublishAssignmentChanged(r.Context(), h.publisher, t.ID, projectID, memberID, nil, actorID, nil)
		}

		h.notifyDescriptionMentions(r.Context(), nil, t, actorID)
	}

	presenter.Created(w, r, dto.TaskFromEntity(t))
}

// UpdateTask handles PATCH /projects/:projectId/tasks/:taskId.
func (h *TaskHandler) UpdateTask(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	taskID, err := parseTaskID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	var req dto.UpdateTaskRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	if req.Description.Set && req.Description.Value != nil {
		if err := dto.ValidateBlockNoteContent(req.Description.Value); err != nil {
			presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "description: "+err.Error()))
			return
		}
	}

	if req.ReporterID.Set && req.ReporterID.Value != nil {
		if err := h.checkReporter(r.Context(), projectID, *req.ReporterID.Value); err != nil {
			presenter.Error(w, r, err)
			return
		}
	}

	ifVersion, err := ifMatchVersion(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	t, err := h.updateTask(r.Context(), projectID, taskID, req, ifVersion, nil)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	presenter.OK(w, r, dto.TaskFromEntity(t))
}

// updateTask applies req to one task and runs everything an update does
// besides the write: user-set field bookkeeping, the task.updated activity
// (which drives realtime, automations and auto-assign), and the assignment and
// mention notifications. PATCH /tasks/{taskId} and the bulk update share it.
// addAssignees, when set, is added to the task's current assignees instead of
// req.AssigneeIDs replacing them.
func (h *TaskHandler) updateTask(ctx context.Context, projectID, taskID uuid.UUID, req dto.UpdateTaskRequest, ifVersion *int64, addAssignees []uuid.UUID) (*taskdom.Task, error) {
	// Fetch old state before mutating so we can record before/after values.
	oldTask, _ := h.svc.GetTask(ctx, projectID, taskID)

	in := taskdom.UpdateTaskInput{
		IfVersion:      ifVersion,
		TaskTypeID:     req.TaskTypeID.Ptr(),
		StatusID:       req.StatusID.Ptr(),
		SprintID:       req.SprintID.Ptr(),
		ParentTaskID:   req.ParentTaskID.Ptr(),
		Title:          req.Title,
		Description:    req.Description.Ptr(),
		Importance:     req.Importance,
		StoryPoints:    req.StoryPoints.Ptr(),
		AssigneeIDs:    req.AssigneeIDs.Ptr(),
		ReporterID:     req.ReporterID.Ptr(),
		CustomFields:   req.CustomFields,
		StartDate:      req.StartDate.Ptr(),
		DueDate:        req.DueDate.Ptr(),
		Tags:           req.Tags,
		AssignmentMode: req.AssignmentMode,
	}
	var t *taskdom.Task
	var err error
	if len(addAssignees) > 0 {
		// Merged under the row lock, so an assignee another save adds
		// meanwhile is kept.
		t, err = h.svc.UpdateTaskAtomic(ctx, projectID, taskID, func(current *taskdom.Task) (taskdom.UpdateTaskInput, bool) {
			merged := mergeAssignees(current.AssigneeIDs, addAssignees)
			in.AssigneeIDs = &merged
			return in, true
		})
		if err == nil && t != nil {
			// The activity and notifications below see the merged list as
			// what this request set.
			req.AssigneeIDs = dto.OptionalUUIDSlice{Set: true, Value: t.AssigneeIDs}
		}
	} else {
		t, err = h.svc.UpdateTask(ctx, projectID, taskID, in)
	}
	if err != nil {
		return nil, err
	}

	// Record which fields this PATCH explicitly touched (best-effort) — see
	// the equivalent block in CreateTask. Unlike there, no rawFields trick is
	// needed: TaskTypeID.Set/StoryPoints.Set/ParentTaskID.Set already
	// distinguish omitted from explicit (the Optional* wrapper types decode
	// that way), and CustomFields/Tags are already *map[string]any/*[]string
	// (nil = omitted). Note CustomFields is merged key by key (see
	// UpdateTaskInput's doc comment); every key submitted is marked user-set
	// here, even one whose value didn't change — an accepted
	// over-approximation since only the create-time snapshot gates the
	// autofill consumer.
	if h.autofillRepo != nil {
		if userSetFieldKeys := userSetFields(req); len(userSetFieldKeys) > 0 {
			if err := h.autofillRepo.RecordUserSetFields(ctx, taskID, userSetFieldKeys); err != nil {
				// Best-effort — see the identical comment in CreateTask.
				slog.Warn("task handler: failed to record user-set fields", "task_id", taskID, "err", err)
			}
		}
	}

	h.publishTaskUpdate(ctx, projectID, oldTask, t, req)

	return t, nil
}

// updateTaskInput is the change a PATCH body asks for.
func updateTaskInput(req dto.UpdateTaskRequest, ifVersion *int64) taskdom.UpdateTaskInput {
	return taskdom.UpdateTaskInput{
		IfVersion:      ifVersion,
		TaskTypeID:     req.TaskTypeID.Ptr(),
		StatusID:       req.StatusID.Ptr(),
		SprintID:       req.SprintID.Ptr(),
		ParentTaskID:   req.ParentTaskID.Ptr(),
		Title:          req.Title,
		Description:    req.Description.Ptr(),
		Importance:     req.Importance,
		StoryPoints:    req.StoryPoints.Ptr(),
		AssigneeIDs:    req.AssigneeIDs.Ptr(),
		ReporterID:     req.ReporterID.Ptr(),
		CustomFields:   req.CustomFields,
		StartDate:      req.StartDate.Ptr(),
		DueDate:        req.DueDate.Ptr(),
		Tags:           req.Tags,
		AssignmentMode: req.AssignmentMode,
	}
}

// userSetFields lists the autofillable fields a PATCH body sets explicitly.
func userSetFields(req dto.UpdateTaskRequest) []string {
	var userSetFieldKeys []string
	if req.TaskTypeID.Set {
		userSetFieldKeys = append(userSetFieldKeys, "task_type_id")
	}
	if req.Importance != nil {
		userSetFieldKeys = append(userSetFieldKeys, "importance")
	}
	if req.StoryPoints.Set {
		userSetFieldKeys = append(userSetFieldKeys, "story_points")
	}
	if req.ParentTaskID.Set {
		userSetFieldKeys = append(userSetFieldKeys, "parent_task_id")
	}
	if req.Tags != nil {
		userSetFieldKeys = append(userSetFieldKeys, "tags")
	}
	if req.CustomFields != nil {
		for key := range *req.CustomFields {
			userSetFieldKeys = append(userSetFieldKeys, "custom:"+key)
		}
	}
	return userSetFieldKeys
}

// publishTaskUpdate records the activity of one applied update and sends what
// follows from it: assignment events and mention notifications.
func (h *TaskHandler) publishTaskUpdate(ctx context.Context, projectID uuid.UUID, oldTask, t *taskdom.Task, req dto.UpdateTaskRequest) {
	if t == nil {
		return
	}
	taskID := t.ID
	// Record update activity (best-effort).
	if actorID, ok := middleware.ActorIDFromContext(ctx); ok && oldTask != nil {
		changes := h.taskChangedFields(ctx, oldTask, req)
		if len(changes) > 0 {
			content, _ := json.Marshal(map[string]any{"changes": changes})
			_ = h.activitySvc.RecordActivity(ctx, taskdom.RecordActivityInput{
				TaskID:       taskID,
				ProjectID:    projectID,
				ActorID:      &actorID,
				ActivityType: taskdom.ActivityTypeTaskUpdated,
				Content:      content,
				Snapshot:     dto.TaskSnapshot(t),
			})
		}

		// Enqueue an assignment event for each newly-added assignee so the
		// NotificationConsumer can create the in-app notification
		// asynchronously. Members already assigned before this update don't
		// get a duplicate event — only genuinely new assignments notify.
		if req.AssigneeIDs.Set {
			oldSet := make(map[uuid.UUID]struct{}, len(oldTask.AssigneeIDs))
			for _, id := range oldTask.AssigneeIDs {
				oldSet[id] = struct{}{}
			}
			for _, memberID := range req.AssigneeIDs.Value {
				if _, alreadyAssigned := oldSet[memberID]; alreadyAssigned {
					continue
				}
				_ = events.PublishAssignmentChanged(ctx, h.publisher, taskID, projectID, memberID, nil, actorID, nil)
			}
		}

		if req.Description.Set && req.Description.Value != nil {
			h.notifyDescriptionMentions(ctx, oldTask.Description, t, actorID)
		}
	}
}

// notifyDescriptionMentions notifies each user @mentioned in t's description
// who was not in oldDescription, which is nil for a new task (in-app and plugin
// event — see notificationSvc.NotifyTaskDescriptionMentioned's doc comment).
func (h *TaskHandler) notifyDescriptionMentions(ctx context.Context, oldDescription json.RawMessage, t *taskdom.Task, actorID uuid.UUID) {
	if h.notificationSvc == nil {
		return
	}
	for _, mentionedID := range newlyMentionedUserIDs(oldDescription, t.Description) {
		h.notificationSvc.NotifyTaskDescriptionMentioned(ctx, mentionedID, actorID, t.ProjectID, t.ID)
	}
}

// mergeAssignees returns current with each of added that it lacks appended.
func mergeAssignees(current, added []uuid.UUID) []uuid.UUID {
	out := append([]uuid.UUID{}, current...)
	for _, id := range added {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// taskChangedFields compares the old task snapshot against the patch request
// and returns a FieldChange for each field that actually changed.  Old and New
// values are populated so activity consumers can render before/after messages.
// Status and type names are resolved via the service; for ID-only references
// (assignee, reporter, sprint, parent) the UUID string is stored.
func (h *TaskHandler) taskChangedFields(ctx context.Context, old *taskdom.Task, req dto.UpdateTaskRequest) []taskdom.FieldChange {
	var changes []taskdom.FieldChange

	if req.Title != "" && req.Title != old.Title {
		changes = append(changes, taskdom.FieldChange{Field: "title", Old: old.Title, New: req.Title})
	}

	if req.StatusID.Set {
		oldName := h.resolveStatusName(ctx, old.StatusID)
		newName := h.resolveStatusName(ctx, req.StatusID.Value)
		if fmt.Sprint(oldName) != fmt.Sprint(newName) {
			changes = append(changes, taskdom.FieldChange{Field: "status", Old: oldName, New: newName})
		}
	}

	if req.TaskTypeID.Set {
		oldName := h.resolveTaskTypeName(ctx, old.TaskTypeID)
		newName := h.resolveTaskTypeName(ctx, req.TaskTypeID.Value)
		if fmt.Sprint(oldName) != fmt.Sprint(newName) {
			changes = append(changes, taskdom.FieldChange{Field: "task_type", Old: oldName, New: newName})
		}
	}

	if req.Importance != nil && *req.Importance != old.Importance {
		changes = append(changes, taskdom.FieldChange{Field: "importance", Old: old.Importance, New: *req.Importance})
	}

	if req.StoryPoints.Set {
		oldVal := intPtrToStr(old.StoryPoints)
		newVal := intPtrToStr(req.StoryPoints.Value)
		if oldVal != newVal {
			changes = append(changes, taskdom.FieldChange{Field: "story_points", Old: old.StoryPoints, New: req.StoryPoints.Value})
		}
	}

	if req.AssigneeIDs.Set {
		oldVal := uuidSliceToStrs(old.AssigneeIDs)
		newVal := uuidSliceToStrs(req.AssigneeIDs.Value)
		if !equalStrSets(oldVal, newVal) {
			changes = append(changes, taskdom.FieldChange{Field: "assignee", Old: oldVal, New: newVal})
		}
	}

	// Tracked even when AssigneeIDs doesn't itself change (e.g. switching an
	// already-unassigned task into Auto mode): without this, flipping a task
	// to Auto mode with an empty assignee list produces zero recorded
	// changes, so no task.updated activity gets published to
	// events.StreamActivities, and TaskAutoAssignConsumer — which only
	// reacts to task.created/task.updated stream messages — never even runs
	// to pick an assignee.
	if req.AssignmentMode != nil && *req.AssignmentMode != old.AssignmentMode {
		changes = append(changes, taskdom.FieldChange{Field: "assignment_mode", Old: old.AssignmentMode, New: *req.AssignmentMode})
	}

	if req.ReporterID.Set {
		oldVal := uuidPtrToStr(old.ReporterID)
		newVal := uuidPtrToStr(req.ReporterID.Value)
		if oldVal != newVal {
			changes = append(changes, taskdom.FieldChange{Field: "reporter", Old: oldVal, New: newVal})
		}
	}

	if req.SprintID.Set {
		oldVal := uuidPtrToStr(old.SprintID)
		newVal := uuidPtrToStr(req.SprintID.Value)
		if oldVal != newVal {
			changes = append(changes, taskdom.FieldChange{Field: "sprint", Old: oldVal, New: newVal})
		}
	}

	if req.ParentTaskID.Set {
		oldVal := uuidPtrToStr(old.ParentTaskID)
		newVal := uuidPtrToStr(req.ParentTaskID.Value)
		if oldVal != newVal {
			changes = append(changes, taskdom.FieldChange{Field: "parent_task", Old: oldVal, New: newVal})
		}
	}

	if req.StartDate.Set {
		oldVal := timePtrToStr(old.StartDate)
		newVal := timePtrToStr(req.StartDate.Value)
		if oldVal != newVal {
			changes = append(changes, taskdom.FieldChange{Field: "start_date", Old: oldVal, New: newVal})
		}
	}

	if req.DueDate.Set {
		oldVal := timePtrToStr(old.DueDate)
		newVal := timePtrToStr(req.DueDate.Value)
		if oldVal != newVal {
			changes = append(changes, taskdom.FieldChange{Field: "due_date", Old: oldVal, New: newVal})
		}
	}

	if req.Description.Set && string(req.Description.Value) != string(old.Description) {
		changes = append(changes, taskdom.FieldChange{Field: "description", Old: old.Description, New: req.Description.Value})
	}

	if req.Tags != nil {
		changes = append(changes, taskdom.FieldChange{Field: "tags", Old: old.Tags, New: req.Tags})
	}

	if req.CustomFields != nil {
		// custom_fields is merged key by key, so only the submitted keys can change.
		for key, v := range *req.CustomFields {
			oldJSON, oldErr := json.Marshal(old.CustomFields[key])
			newJSON, newErr := json.Marshal(v)
			if oldErr != nil || newErr != nil || string(oldJSON) != string(newJSON) {
				changes = append(changes, taskdom.FieldChange{Field: "custom_fields"})
				break
			}
		}
	}

	return changes
}

// resolveStatusName looks up a status by ID and returns its name, falling back
// to the UUID string if the lookup fails.  Returns nil for a nil ID.
func (h *TaskHandler) resolveStatusName(ctx context.Context, id *uuid.UUID) any {
	if id == nil {
		return nil
	}
	if s, err := h.svc.GetTaskStatus(ctx, *id); err == nil {
		return s.Name
	}
	return id.String()
}

// resolveTaskTypeName looks up a task type by ID and returns its name, falling
// back to the UUID string if the lookup fails.  Returns nil for a nil ID.
func (h *TaskHandler) resolveTaskTypeName(ctx context.Context, id *uuid.UUID) any {
	if id == nil {
		return nil
	}
	if t, err := h.svc.GetTaskType(ctx, *id); err == nil {
		return t.Name
	}
	return id.String()
}

// uuidPtrToStr converts a *uuid.UUID to a string (empty string for nil).
func uuidPtrToStr(id *uuid.UUID) string {
	if id == nil {
		return ""
	}
	return id.String()
}

// uuidSliceToStrs converts a UUID slice to a sorted string slice, for
// order-insensitive set comparison and stable activity-log rendering.
func uuidSliceToStrs(ids []uuid.UUID) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = id.String()
	}
	sort.Strings(out)
	return out
}

// equalStrSets reports whether a and b (both already sorted) contain the same elements.
func equalStrSets(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// timePtrToStr formats a *time.Time as a date string (empty string for nil).
func timePtrToStr(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format("2006-01-02")
}

// intPtrToStr converts a *int to a string (empty string for nil).
func intPtrToStr(n *int) string {
	if n == nil {
		return ""
	}
	return fmt.Sprintf("%d", *n)
}

// DeleteTask handles DELETE /projects/:projectId/tasks/:taskId.
func (h *TaskHandler) DeleteTask(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	taskID, err := parseTaskID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := h.deleteTask(r.Context(), projectID, taskID); err != nil {
		presenter.Error(w, r, err)
		return
	}

	presenter.OK(w, r, map[string]any{"message": "task deleted"})
}

// deleteTask deletes one task and records the task.deleted activity
// (best-effort). DELETE /tasks/{taskId} and the bulk delete share it.
func (h *TaskHandler) deleteTask(ctx context.Context, projectID, taskID uuid.UUID) error {
	if err := h.svc.DeleteTask(ctx, projectID, taskID); err != nil {
		return err
	}
	h.recordTaskDeleted(ctx, projectID, taskID)
	return nil
}

// recordTaskDeleted records the activity of one deletion (best-effort).
func (h *TaskHandler) recordTaskDeleted(ctx context.Context, projectID, taskID uuid.UUID) {
	if actorID, ok := middleware.ActorIDFromContext(ctx); ok {
		_ = h.activitySvc.RecordActivity(ctx, taskdom.RecordActivityInput{
			TaskID:       taskID,
			ProjectID:    projectID,
			ActorID:      &actorID,
			ActivityType: taskdom.ActivityTypeTaskDeleted,
			Content:      json.RawMessage(`{}`),
		})
	}
}

// BulkUpdateTasks handles POST /projects/:projectId/tasks/bulk-update: one
// change applied to every task named in task_ids, each exactly as PATCH
// /tasks/{taskId} would apply it (validation, activity, notifications). The
// route's gate has already authorized every task, so a task fails here only
// for a reason of its own (it is blocked by an open task, an epic cannot get a
// parent, it was deleted meanwhile); the others are still changed, and the
// response lists both.
func (h *TaskHandler) BulkUpdateTasks(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.BulkUpdateTasksRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	ids, err := bulkTaskIDs(req.TaskIDs)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if req.AssigneeIDs.Set && len(req.AddAssigneeIDs) > 0 {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "set either assignee_ids or add_assignee_ids, not both"))
		return
	}
	update := req.TaskUpdate()
	if !bulkUpdateChangesAnything(update, req.AddAssigneeIDs) {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "no change to apply"))
		return
	}

	results, err := h.svc.UpdateTasks(r.Context(), projectID, ids, updateTaskInput(update, nil), req.AddAssigneeIDs)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	resp := dto.BulkUpdateTasksResponse{Updated: []dto.TaskResponse{}, Failed: []dto.BulkTaskFailure{}}
	var updated []uuid.UUID
	// Every task changes to the same status and type: look their names up once.
	batch := *h
	batch.svc = &batchNames{Service: h.svc}
	for _, res := range results {
		if res.Err != nil {
			resp.Failed = append(resp.Failed, bulkFailure(r, res.TaskID, res.Err))
			continue
		}
		applied := update
		if len(req.AddAssigneeIDs) > 0 {
			applied.AssigneeIDs = dto.OptionalUUIDSlice{Set: true, Value: res.After.AssigneeIDs}
		}
		batch.publishTaskUpdate(r.Context(), projectID, res.Before, res.After, applied)
		updated = append(updated, res.TaskID)
		resp.Updated = append(resp.Updated, dto.TaskFromEntity(res.After))
	}
	if h.autofillRepo != nil {
		if keys := userSetFields(update); len(keys) > 0 {
			if err := h.autofillRepo.RecordUserSetFieldsForTasks(r.Context(), updated, keys); err != nil {
				slog.Warn("task handler: failed to record user-set fields", "tasks", len(updated), "err", err)
			}
		}
	}
	presenter.OK(w, r, resp)
}

// BulkDeleteTasks handles POST /projects/:projectId/tasks/bulk-delete: deletes
// every task named in task_ids as DELETE /tasks/{taskId} would, and lists the
// ones it deleted and the ones it could not.
func (h *TaskHandler) BulkDeleteTasks(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.BulkDeleteTasksRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	ids, err := bulkTaskIDs(req.TaskIDs)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	deleted, err := h.svc.DeleteTasks(r.Context(), projectID, ids)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	resp := dto.BulkDeleteTasksResponse{Deleted: []uuid.UUID{}, Failed: []dto.BulkTaskFailure{}}
	gone := make(map[uuid.UUID]bool, len(deleted))
	for _, id := range deleted {
		gone[id] = true
	}
	for _, id := range ids {
		if !gone[id] {
			resp.Failed = append(resp.Failed, bulkFailure(r, id, taskdom.ErrTaskNotFound))
			continue
		}
		h.recordTaskDeleted(r.Context(), projectID, id)
		resp.Deleted = append(resp.Deleted, id)
	}
	presenter.OK(w, r, resp)
}

// bulkTaskIDs checks a bulk request's task ids (one at least, at most
// taskdom.MaxBulkTasks) and returns them without repeats, in request order.
func bulkTaskIDs(ids []uuid.UUID) ([]uuid.UUID, error) {
	if len(ids) == 0 {
		return nil, apierr.New(apierr.CodeBadRequest, "task_ids is required")
	}
	if len(ids) > taskdom.MaxBulkTasks {
		return nil, apierr.New(apierr.CodeBadRequest, fmt.Sprintf("at most %d tasks per request", taskdom.MaxBulkTasks))
	}
	seen := make(map[uuid.UUID]struct{}, len(ids))
	out := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out, nil
}

// bulkUpdateChangesAnything reports whether a bulk update sets any field.
func bulkUpdateChangesAnything(u dto.UpdateTaskRequest, add []uuid.UUID) bool {
	return u.TaskTypeID.Set || u.StatusID.Set || u.SprintID.Set || u.ParentTaskID.Set ||
		u.Importance != nil || u.StoryPoints.Set || u.AssigneeIDs.Set || len(add) > 0 ||
		u.CustomFields != nil || u.StartDate.Set || u.DueDate.Set
}

// bulkFailure describes why one task of a bulk request was not changed, as a
// single request for it would have answered.
func bulkFailure(r *http.Request, id uuid.UUID, err error) dto.BulkTaskFailure {
	code, msg, details := presenter.ErrorFields(r, err)
	return dto.BulkTaskFailure{TaskID: id, ErrorCode: code, Error: msg, ErrorDetails: details}
}

// --- helpers ----------------------------------------------------------------

func parseTaskTypeID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "typeId"))
	if err != nil {
		return uuid.Nil, apierr.New(apierr.CodeBadRequest, "invalid task type id")
	}
	return id, nil
}

func parseTaskStatusID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "statusId"))
	if err != nil {
		return uuid.Nil, apierr.New(apierr.CodeBadRequest, "invalid task status id")
	}
	return id, nil
}

func parseTaskID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "taskId"))
	if err != nil {
		return uuid.Nil, apierr.New(apierr.CodeBadRequest, "invalid task id")
	}
	return id, nil
}

func parseQueryUUIDs(raw string) ([]uuid.UUID, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	parts := strings.Split(raw, ",")
	ids := make([]uuid.UUID, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		id, err := uuid.Parse(part)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// --- Custom Field Definitions -----------------------------------------------

// ListCustomFieldDefinitions handles GET /projects/:projectId/custom-fields.
func (h *TaskHandler) ListCustomFieldDefinitions(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	fields, err := h.svc.ListCustomFieldDefinitions(r.Context(), projectID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	resp := make([]dto.CustomFieldDefinitionResponse, 0, len(fields))
	for _, f := range fields {
		resp = append(resp, dto.CustomFieldDefinitionFromEntity(f))
	}
	presenter.OK(w, r, map[string]any{"items": resp})
}

// GetCustomFieldDefinition handles GET /projects/:projectId/custom-fields/:fieldId.
func (h *TaskHandler) GetCustomFieldDefinition(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	fieldID, err := parseCustomFieldID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	f, err := h.svc.GetCustomFieldDefinition(r.Context(), projectID, fieldID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.CustomFieldDefinitionFromEntity(f))
}

// CreateCustomFieldDefinition handles POST /projects/:projectId/custom-fields.
func (h *TaskHandler) CreateCustomFieldDefinition(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	var req dto.CreateCustomFieldDefinitionRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	if req.FieldKey == "" || req.DisplayName == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "field_key and display_name are required"))
		return
	}
	if req.FieldType == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "field_type is required"))
		return
	}

	f, err := h.svc.CreateCustomFieldDefinition(r.Context(), taskdom.CreateCustomFieldDefinitionInput{
		ProjectID:   projectID,
		FieldKey:    req.FieldKey,
		DisplayName: req.DisplayName,
		FieldType:   req.FieldType,
		Options:     req.CustomFieldOptionsToDomain(),
		IsRequired:  req.IsRequired,
		UseInSearch: req.UseInSearch,
		Rows:        req.Rows,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.CustomFieldDefinitionFromEntity(f))
}

// UpdateCustomFieldDefinition handles PATCH /projects/:projectId/custom-fields/:fieldId.
func (h *TaskHandler) UpdateCustomFieldDefinition(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	fieldID, err := parseCustomFieldID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	var req dto.UpdateCustomFieldDefinitionRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}

	f, err := h.svc.UpdateCustomFieldDefinition(r.Context(), projectID, fieldID, taskdom.UpdateCustomFieldDefinitionInput{
		DisplayName: req.DisplayName,
		FieldType:   req.FieldType,
		Options:     req.CustomFieldOptionsToDomain(),
		IsRequired:  req.IsRequired,
		UseInSearch: req.UseInSearch,
		Rows:        req.Rows,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.CustomFieldDefinitionFromEntity(f))
}

// DeleteCustomFieldDefinition handles DELETE /projects/:projectId/custom-fields/:fieldId.
func (h *TaskHandler) DeleteCustomFieldDefinition(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	fieldID, err := parseCustomFieldID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := h.svc.DeleteCustomFieldDefinition(r.Context(), projectID, fieldID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, map[string]any{"message": "custom field deleted"})
}

func parseCustomFieldID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "fieldId"))
	if err != nil {
		return uuid.Nil, apierr.New(apierr.CodeBadRequest, "invalid custom field id")
	}
	return id, nil
}

// --- Activities / Comments --------------------------------------------------

// parseCommentID parses the :commentId path parameter.
func parseCommentID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "commentId"))
	if err != nil {
		return uuid.Nil, apierr.New(apierr.CodeBadRequest, "invalid comment id")
	}
	return id, nil
}

// ListTaskActivities handles GET /projects/:projectId/tasks/:taskId/activities —
// one cursor-paginated page of the timeline, newest first (page_size 1-100,
// default 30; cursor from the previous page's next_cursor).
func (h *TaskHandler) ListTaskActivities(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	taskID, err := parseTaskID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	pageSize, err := parsePageSize(r, 30, 100)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	cursor := parseCursorParam(r)
	activities, next, err := h.activitySvc.ListActivities(r.Context(), projectID, taskID, cursor, pageSize)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	resp := make([]dto.ActivityResponse, 0, len(activities))
	for _, a := range activities {
		resp = append(resp, h.toActivityResponse(r.Context(), a))
	}
	presenter.OK(w, r, map[string]any{"items": resp, "next_cursor": next})
}

// AddComment handles POST /projects/:projectId/tasks/:taskId/activities/comments.
func (h *TaskHandler) AddComment(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	taskID, err := parseTaskID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	actorID, ok := middleware.ActorIDFromContext(r.Context())
	if !ok {
		presenter.Error(w, r, apierr.New(apierr.CodeUnauthenticated, "unauthenticated"))
		return
	}

	var req dto.AddCommentRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	if len(req.Content) == 0 {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "content is required"))
		return
	}

	a, err := h.activitySvc.AddComment(r.Context(), taskdom.AddCommentInput{
		TaskID:    taskID,
		ProjectID: projectID,
		ActorID:   actorID,
		Content:   req.Content,
	})
	if err != nil {
		presenter.Error(w, r, membershipRequiredError(err))
		return
	}
	presenter.Created(w, r, h.toActivityResponse(r.Context(), a))
}

// UpdateComment handles PATCH /projects/:projectId/tasks/:taskId/activities/comments/:commentId.
func (h *TaskHandler) UpdateComment(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	taskID, err := parseTaskID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	commentID, err := parseCommentID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	actorID, ok := middleware.ActorIDFromContext(r.Context())
	if !ok {
		presenter.Error(w, r, apierr.New(apierr.CodeUnauthenticated, "unauthenticated"))
		return
	}

	var req dto.UpdateCommentRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	if len(req.Content) == 0 {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "content is required"))
		return
	}

	a, err := h.activitySvc.UpdateComment(r.Context(), commentID, projectID, taskID, actorID, req.Content)
	if err != nil {
		presenter.Error(w, r, membershipRequiredError(err))
		return
	}
	presenter.OK(w, r, h.toActivityResponse(r.Context(), a))
}

// DeleteComment handles DELETE /projects/:projectId/tasks/:taskId/activities/comments/:commentId.
func (h *TaskHandler) DeleteComment(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	taskID, err := parseTaskID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	commentID, err := parseCommentID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	actorID, ok := middleware.ActorIDFromContext(r.Context())
	if !ok {
		presenter.Error(w, r, apierr.New(apierr.CodeUnauthenticated, "unauthenticated"))
		return
	}

	if err := h.activitySvc.DeleteComment(r.Context(), commentID, projectID, taskID, actorID); err != nil {
		presenter.Error(w, r, membershipRequiredError(err))
		return
	}
	presenter.NoContent(w)
}

// --- Task Links -------------------------------------------------------------

// ListTaskLinks handles GET /projects/:projectId/tasks/:taskId/links.
func (h *TaskHandler) ListTaskLinks(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	taskID, err := parseTaskID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	pageSize, err := parsePageSize(r, 30, 100)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	cursor := parseCursorParam(r)
	scopeCtx, err := scopedContext(r, h.listScoper, iam.ActionTasksRead, projectID, "task")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	links, hasMore, total, err := h.svc.ListTaskLinks(scopeCtx, projectID, taskID, cursor, pageSize)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	resp := make([]dto.TaskLinkResponse, 0, len(links))
	for _, l := range links {
		resp = append(resp, dto.TaskLinkFromEntity(l))
	}
	var nextCursor *string
	if hasMore && len(links) > 0 {
		c := taskdom.EncodeLinkCursor(links[len(links)-1])
		nextCursor = &c
	}
	presenter.OK(w, r, map[string]any{"items": resp, "page_size": pageSize, "next_cursor": nextCursor, "total_count": total})
}

// ListProjectTaskLinks handles GET /projects/:projectId/task-links: one page
// of the project's links of the required link_type, oldest first. A link is
// listed only when the caller may read both of its tasks, so a client can
// draw the links between the tasks it shows (the Gantt view's dependency
// arrows) with one request instead of one per task.
func (h *TaskHandler) ListProjectTaskLinks(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	linkType := taskdom.LinkType(r.URL.Query().Get("link_type"))
	if !taskdom.ValidLinkTypes[linkType] {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "link_type must be one of: blocks, relates_to, duplicates"))
		return
	}
	pageSize, err := parsePageSize(r, 100, 500)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	scopeCtx, err := scopedContext(r, h.listScoper, iam.ActionTasksRead, projectID, "task")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	links, hasMore, err := h.svc.ListProjectTaskLinks(scopeCtx, projectID, linkType, parseCursorParam(r), pageSize)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	resp := make([]dto.ProjectTaskLinkResponse, 0, len(links))
	for _, l := range links {
		resp = append(resp, dto.ProjectTaskLinkFromEntity(l))
	}
	var nextCursor *string
	if hasMore && len(links) > 0 {
		c := taskdom.EncodeLinkCursor(links[len(links)-1])
		nextCursor = &c
	}
	presenter.OK(w, r, map[string]any{"items": resp, "page_size": pageSize, "next_cursor": nextCursor})
}

// CreateTaskLink handles POST /projects/:projectId/tasks/:taskId/links.
func (h *TaskHandler) CreateTaskLink(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	taskID, err := parseTaskID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	var req dto.CreateTaskLinkRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	if req.TargetTaskID == uuid.Nil {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "target_task_id is required"))
		return
	}
	if !taskdom.ValidLinkTypes[req.LinkType] {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "invalid link_type"))
		return
	}

	actorID, _ := middleware.ActorIDFromContext(r.Context())
	var createdBy *uuid.UUID
	if actorID != uuid.Nil {
		createdBy = &actorID
	}

	link, err := h.svc.CreateTaskLink(r.Context(), taskdom.CreateTaskLinkInput{
		ProjectID:    projectID,
		SourceTaskID: taskID,
		TargetTaskID: req.TargetTaskID,
		LinkType:     req.LinkType,
		CreatedBy:    createdBy,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	// Record link creation activity (best-effort).
	if actorID, ok := middleware.ActorIDFromContext(r.Context()); ok {
		content, _ := json.Marshal(map[string]any{
			"target_task_id": req.TargetTaskID,
			"link_type":      req.LinkType,
		})
		_ = h.activitySvc.RecordActivity(r.Context(), taskdom.RecordActivityInput{
			TaskID:       taskID,
			ProjectID:    projectID,
			ActorID:      &actorID,
			ActivityType: taskdom.ActivityTypeTaskLinkAdded,
			Content:      content,
		})
	}

	presenter.Created(w, r, dto.TaskLinkFromEntity(link))
}

// DeleteTaskLink handles DELETE /projects/:projectId/tasks/:taskId/links/:linkId.
func (h *TaskHandler) DeleteTaskLink(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	taskID, err := parseTaskID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	linkID, err := parseLinkID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	if err := h.svc.DeleteTaskLink(r.Context(), projectID, taskID, linkID); err != nil {
		presenter.Error(w, r, err)
		return
	}

	// Record link deletion activity (best-effort).
	if actorID, ok := middleware.ActorIDFromContext(r.Context()); ok {
		content, _ := json.Marshal(map[string]any{"link_id": linkID})
		_ = h.activitySvc.RecordActivity(r.Context(), taskdom.RecordActivityInput{
			TaskID:       taskID,
			ProjectID:    projectID,
			ActorID:      &actorID,
			ActivityType: taskdom.ActivityTypeTaskLinkRemoved,
			Content:      content,
		})
	}

	presenter.NoContent(w)
}

// parseLinkID parses the :linkId path parameter.
func parseLinkID(r *http.Request) (uuid.UUID, error) {
	raw := chi.URLParam(r, "linkId")
	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, apierr.New(apierr.CodeBadRequest, "invalid link id")
	}
	return id, nil
}

// CountTasks handles GET /projects/:projectId/tasks/count. It accepts the same
// filter query params as ListTasks and returns only the number of matching
// tasks the caller may read, so callers that need a count don't fetch a page.
func (h *TaskHandler) CountTasks(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	filter, err := h.parseTaskFilter(r, projectID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	scopeCtx, err := scopedContext(r, h.listScoper, iam.ActionTasksRead, projectID, "task")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	total, err := h.svc.CountTasks(scopeCtx, projectID, filter)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, map[string]any{"total_count": total})
}

// taskInclude is the set of related records a task list request asked to have
// embedded in each task (include=assignees,reporter).
type taskInclude struct{ people bool }

// parseTaskInclude reads the include query param: a comma-separated list of
// "assignees" and/or "reporter". Both embed the people behind the task's
// assignee_ids / reporter_id.
func parseTaskInclude(r *http.Request) (taskInclude, error) {
	var inc taskInclude
	for _, part := range strings.Split(r.URL.Query().Get("include"), ",") {
		switch strings.TrimSpace(part) {
		case "":
		case "assignees", "reporter":
			inc.people = true
		default:
			return inc, apierr.New(apierr.CodeBadRequest, "include must be a comma-separated list of: assignees, reporter")
		}
	}
	return inc, nil
}

// maxMembersPerLookup is how many member ids one members query is given.
const maxMembersPerLookup = 100

// attachPeople embeds the assignees and reporter of each task in resp (which
// parallels tasks), resolving them with one batched members lookup per
// project instead of a call per task. A person who is no longer a member is
// simply left out; the ids stay in assignee_ids / reporter_id.
func (h *TaskHandler) attachPeople(ctx context.Context, tasks []*taskdom.Task, resp []dto.TaskResponse) error {
	if h.projectSvc == nil {
		return apierr.New(apierr.CodeInternalError, "member resolver not available")
	}
	idsByProject := map[uuid.UUID]map[uuid.UUID]struct{}{}
	add := func(project, member uuid.UUID) {
		if idsByProject[project] == nil {
			idsByProject[project] = map[uuid.UUID]struct{}{}
		}
		idsByProject[project][member] = struct{}{}
	}
	for _, t := range tasks {
		for _, id := range t.AssigneeIDs {
			add(t.ProjectID, id)
		}
		if t.ReporterID != nil {
			add(t.ProjectID, *t.ReporterID)
		}
	}
	people := map[uuid.UUID]dto.ProjectMemberResponse{}
	for project, set := range idsByProject {
		ids := make([]uuid.UUID, 0, len(set))
		for id := range set {
			ids = append(ids, id)
		}
		for start := 0; start < len(ids); start += maxMembersPerLookup {
			end := min(start+maxMembersPerLookup, len(ids))
			members, _, err := h.projectSvc.ListMembers(ctx, project, maxMembersPerLookup, nil,
				projectdom.MemberFilter{AccountIDs: ids[start:end], SkipRoles: true})
			if err != nil {
				return err
			}
			for _, m := range members {
				r := memberResponse(ctx, h.avatarSvc, m)
				r.Roles = []dto.RoleSummaryResponse{}
				r.Description = ""
				people[m.ID] = r
			}
		}
	}
	for i, t := range tasks {
		for _, id := range t.AssigneeIDs {
			if p, ok := people[id]; ok {
				resp[i].Assignees = append(resp[i].Assignees, p)
			}
		}
		if t.ReporterID != nil {
			if p, ok := people[*t.ReporterID]; ok {
				resp[i].Reporter = &p
			}
		}
	}
	return nil
}

// batchNames remembers the status and type names a bulk update's activity
// entries are written with.
type batchNames struct {
	taskdom.Service
	statuses map[uuid.UUID]*taskdom.TaskStatus
	types    map[uuid.UUID]*taskdom.TaskType
}

func (b *batchNames) GetTaskStatus(ctx context.Context, id uuid.UUID) (*taskdom.TaskStatus, error) {
	if s, ok := b.statuses[id]; ok {
		return s, nil
	}
	s, err := b.Service.GetTaskStatus(ctx, id)
	if err == nil {
		if b.statuses == nil {
			b.statuses = map[uuid.UUID]*taskdom.TaskStatus{}
		}
		b.statuses[id] = s
	}
	return s, err
}

func (b *batchNames) GetTaskType(ctx context.Context, id uuid.UUID) (*taskdom.TaskType, error) {
	if t, ok := b.types[id]; ok {
		return t, nil
	}
	t, err := b.Service.GetTaskType(ctx, id)
	if err == nil {
		if b.types == nil {
			b.types = map[uuid.UUID]*taskdom.TaskType{}
		}
		b.types[id] = t
	}
	return t, err
}
