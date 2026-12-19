// Package tasksvc implements task management application services.
package tasksvc

import (
	"context"
	"errors"
	"maps"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/apierr"
	projectdom "github.com/Paca-AI/api/internal/domain/project"
	sprintdom "github.com/Paca-AI/api/internal/domain/sprint"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
	"github.com/Paca-AI/api/internal/events"
	activitysvc "github.com/Paca-AI/api/internal/service/activity"
)

var reservedSystemTypeNames = map[string]bool{
	"Epic": true,
}

// automationStatusChecker is the minimal automation-domain surface the task
// service needs to refuse deleting a status that automation still depends on.
type automationStatusChecker interface {
	StatusUsedByAutomation(ctx context.Context, statusID uuid.UUID) (bool, error)
}

// sprintFinder and memberFinder are the narrow lookups a task write uses to
// check that a referenced sprint or assignee belongs to the task's project.
type sprintFinder interface {
	FindSprintByID(ctx context.Context, id uuid.UUID) (*sprintdom.Sprint, error)
}

type memberFinder interface {
	FindMemberByID(ctx context.Context, memberID uuid.UUID) (*projectdom.ProjectMember, error)
}

// Service is the concrete implementation of taskdom.Service.
type Service struct {
	repo              taskdom.Repository
	sprints           sprintFinder
	members           memberFinder
	automationChecker automationStatusChecker
	activity          activitysvc.Recorder
}

// Activity topics for changes to a project's task schema. They are recorded
// against the project entity: the schema belongs to it, and a deleted type or
// status would otherwise leave nothing to link the entry to.
const (
	TopicTaskTypeCreated       = "project.task_type.created"
	TopicTaskTypeUpdated       = "project.task_type.updated"
	TopicTaskTypeDeleted       = "project.task_type.deleted"
	TopicTaskTypeDefaultSet    = "project.task_type.default_set"
	TopicTaskStatusCreated     = "project.task_status.created"
	TopicTaskStatusUpdated     = "project.task_status.updated"
	TopicTaskStatusDeleted     = "project.task_status.deleted"
	TopicTaskStatusDefaultSet  = "project.task_status.default_set"
	TopicTaskStatusesReordered = "project.task_status.reordered"
	TopicCustomFieldCreated    = "project.custom_field.created"
	TopicCustomFieldUpdated    = "project.custom_field.updated"
	TopicCustomFieldDeleted    = "project.custom_field.deleted"
)

// WithActivityRecorder sets where schema changes are recorded. Without it
// nothing is recorded.
func (s *Service) WithActivityRecorder(rec activitysvc.Recorder) *Service {
	s.activity = rec
	return s
}

// recordSchema fans a task-schema change out to the activity log; the actor
// comes from the request context. name is the type/status/field's name at
// the time, so the entry still reads correctly after it is renamed or gone.
func (s *Service) recordSchema(ctx context.Context, projectID uuid.UUID, topic, name string) {
	s.activity.Record(ctx, activitysvc.Entry{
		ProjectID:  projectID,
		EntityType: events.EntityProject,
		EntityID:   projectID,
		Topic:      topic,
		Payload:    map[string]any{"project_id": projectID.String(), "name": name},
	})
}

// New returns a configured task service.
func New(repo taskdom.Repository) *Service {
	return &Service{repo: repo, activity: activitysvc.Discard}
}

// WithAutomationStatusChecker configures a check that refuses to delete a
// task status still referenced by an automation's node config. Without it,
// DeleteTaskStatus does not guard against this (e.g. in tests).
func (s *Service) WithAutomationStatusChecker(checker automationStatusChecker) *Service {
	s.automationChecker = checker
	return s
}

// WithReferenceLookups configures the sprint and member lookups used to
// refuse a task write that names a sprint or assignee of another project.
// Without them only the task type is checked (e.g. in tests).
func (s *Service) WithReferenceLookups(sprints sprintFinder, members memberFinder) *Service {
	s.sprints = sprints
	s.members = members
	return s
}

// --- Task Types -------------------------------------------------------------

// ListTaskTypes returns all task types for a project.
func (s *Service) ListTaskTypes(ctx context.Context, projectID uuid.UUID) ([]*taskdom.TaskType, error) {
	return s.repo.ListTaskTypes(ctx, projectID)
}

// GetTaskType returns the task type with the given ID.
func (s *Service) GetTaskType(ctx context.Context, id uuid.UUID) (*taskdom.TaskType, error) {
	return s.repo.FindTaskTypeByID(ctx, id)
}

// CreateTaskType creates a new task type for the given project.
func (s *Service) CreateTaskType(ctx context.Context, in taskdom.CreateTaskTypeInput) (*taskdom.TaskType, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, taskdom.ErrTypeNameInvalid
	}
	if reservedSystemTypeNames[name] {
		return nil, taskdom.ErrTypeNameReserved
	}

	now := time.Now()
	t := &taskdom.TaskType{
		ID:          uuid.New(),
		ProjectID:   in.ProjectID,
		Name:        name,
		Icon:        in.Icon,
		Color:       in.Color,
		Description: in.Description,
		CreatedAt:   now,
		UpdatedAt:   now,
	}

	if err := s.repo.CreateTaskType(ctx, t); err != nil {
		return nil, err
	}
	s.recordSchema(ctx, t.ProjectID, TopicTaskTypeCreated, t.Name)
	return t, nil
}

// UpdateTaskType updates the mutable fields of an existing task type.
func (s *Service) UpdateTaskType(ctx context.Context, projectID, id uuid.UUID, in taskdom.UpdateTaskTypeInput) (*taskdom.TaskType, error) {
	t, err := s.repo.FindTaskTypeByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if t.ProjectID != projectID {
		return nil, taskdom.ErrTypeNotFound
	}
	if t.IsSystem {
		return nil, taskdom.ErrTypeIsSystem
	}

	if name := strings.TrimSpace(in.Name); name != "" {
		// Same rule as CreateTaskType: only the system type may be named "Epic".
		if reservedSystemTypeNames[name] {
			return nil, taskdom.ErrTypeNameReserved
		}
		t.Name = name
	}
	if in.Icon != nil {
		t.Icon = *in.Icon
	}
	if in.Color != nil {
		t.Color = *in.Color
	}
	if in.Description != nil {
		t.Description = *in.Description
	}
	t.UpdatedAt = time.Now()

	if err := s.repo.UpdateTaskType(ctx, t); err != nil {
		return nil, err
	}
	s.recordSchema(ctx, t.ProjectID, TopicTaskTypeUpdated, t.Name)
	return t, nil
}

// DeleteTaskType removes a task type by ID.
func (s *Service) DeleteTaskType(ctx context.Context, projectID, id uuid.UUID) error {
	t, err := s.repo.FindTaskTypeByID(ctx, id)
	if err != nil {
		return err
	}
	if t.ProjectID != projectID {
		return taskdom.ErrTypeNotFound
	}
	if t.IsSystem {
		return taskdom.ErrTypeIsSystem
	}
	// New tasks without a type start as the default one, so it has to stay
	// until another type is made the default.
	if t.IsDefault {
		return taskdom.ErrTypeIsDefault
	}
	if err := s.repo.DeleteTaskType(ctx, id); err != nil {
		return err
	}
	s.recordSchema(ctx, projectID, TopicTaskTypeDeleted, t.Name)
	return nil
}

// SetDefaultTaskType marks typeID as the project's default task type,
// clearing the flag on all other types in the same project.
func (s *Service) SetDefaultTaskType(ctx context.Context, projectID, typeID uuid.UUID) (*taskdom.TaskType, error) {
	if err := s.repo.SetDefaultTaskType(ctx, projectID, typeID); err != nil {
		return nil, err
	}
	t, err := s.repo.FindTaskTypeByID(ctx, typeID)
	if err != nil {
		return nil, err
	}
	s.recordSchema(ctx, projectID, TopicTaskTypeDefaultSet, t.Name)
	return t, nil
}

// --- Task Statuses ----------------------------------------------------------

// ListTaskStatuses returns all task statuses for a project.
func (s *Service) ListTaskStatuses(ctx context.Context, projectID uuid.UUID) ([]*taskdom.TaskStatus, error) {
	return s.repo.ListTaskStatuses(ctx, projectID)
}

// GetTaskStatus returns the task status with the given ID.
func (s *Service) GetTaskStatus(ctx context.Context, id uuid.UUID) (*taskdom.TaskStatus, error) {
	return s.repo.FindTaskStatusByID(ctx, id)
}

// CreateTaskStatus creates a new task status for the given project.
func (s *Service) CreateTaskStatus(ctx context.Context, in taskdom.CreateTaskStatusInput) (*taskdom.TaskStatus, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, taskdom.ErrStatusNameInvalid
	}
	if !taskdom.ValidStatusCategories[in.Category] {
		return nil, taskdom.ErrStatusCategoryInvalid
	}

	now := time.Now()
	st := &taskdom.TaskStatus{
		ID:        uuid.New(),
		ProjectID: in.ProjectID,
		Name:      name,
		Color:     in.Color,
		Position:  in.Position,
		Category:  in.Category,
		CreatedAt: now,
		UpdatedAt: now,
	}

	if err := s.repo.CreateTaskStatus(ctx, st); err != nil {
		return nil, err
	}
	s.recordSchema(ctx, st.ProjectID, TopicTaskStatusCreated, st.Name)
	return st, nil
}

// UpdateTaskStatus updates the mutable fields of an existing task status.
func (s *Service) UpdateTaskStatus(ctx context.Context, projectID, id uuid.UUID, in taskdom.UpdateTaskStatusInput) (*taskdom.TaskStatus, error) {
	st, err := s.repo.FindTaskStatusByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if st.ProjectID != projectID {
		return nil, taskdom.ErrStatusNotFound
	}

	if name := strings.TrimSpace(in.Name); name != "" {
		st.Name = name
	}
	if in.Color != nil {
		st.Color = in.Color
	}
	if in.Position != nil {
		st.Position = *in.Position
	}
	if in.Category != nil {
		if !taskdom.ValidStatusCategories[*in.Category] {
			return nil, taskdom.ErrStatusCategoryInvalid
		}
		st.Category = *in.Category
	}
	st.UpdatedAt = time.Now()

	if err := s.repo.UpdateTaskStatus(ctx, st); err != nil {
		return nil, err
	}
	s.recordSchema(ctx, st.ProjectID, TopicTaskStatusUpdated, st.Name)
	return st, nil
}

// DeleteTaskStatus removes a task status by ID.
func (s *Service) DeleteTaskStatus(ctx context.Context, projectID, id uuid.UUID) error {
	st, err := s.repo.FindTaskStatusByID(ctx, id)
	if err != nil {
		return err
	}
	if st.ProjectID != projectID {
		return taskdom.ErrStatusNotFound
	}
	// New tasks without a status start in the default one, so it has to stay
	// until another status is made the default.
	if st.IsDefault {
		return taskdom.ErrStatusIsDefault
	}
	if s.automationChecker != nil {
		used, err := s.automationChecker.StatusUsedByAutomation(ctx, id)
		if err != nil {
			return err
		}
		if used {
			return taskdom.ErrStatusInUseByAutomation
		}
	}
	if err := s.repo.DeleteTaskStatus(ctx, id); err != nil {
		return err
	}
	s.recordSchema(ctx, projectID, TopicTaskStatusDeleted, st.Name)
	return nil
}

// SetDefaultTaskStatus marks statusID as the project's default task status,
// returning the updated status.
func (s *Service) SetDefaultTaskStatus(ctx context.Context, projectID, statusID uuid.UUID) (*taskdom.TaskStatus, error) {
	if err := s.repo.SetDefaultTaskStatus(ctx, projectID, statusID); err != nil {
		return nil, err
	}
	st, err := s.repo.FindTaskStatusByID(ctx, statusID)
	if err != nil {
		return nil, err
	}
	s.recordSchema(ctx, projectID, TopicTaskStatusDefaultSet, st.Name)
	return st, nil
}

// ReorderTaskStatuses persists a new display order for the project's task
// statuses, assigning position = index in statusIDs to each status.
func (s *Service) ReorderTaskStatuses(ctx context.Context, projectID uuid.UUID, statusIDs []uuid.UUID) error {
	if len(statusIDs) == 0 {
		return taskdom.ErrStatusReorderInvalid
	}
	if err := s.repo.ReorderTaskStatuses(ctx, projectID, statusIDs); err != nil {
		return err
	}
	s.recordSchema(ctx, projectID, TopicTaskStatusesReordered, "")
	return nil
}

// isEpicTaskType returns whether typeID belongs to the system Epic type.
func (s *Service) isEpicTaskType(ctx context.Context, typeID *uuid.UUID) (bool, error) {
	if typeID == nil {
		return false, nil
	}
	t, err := s.repo.FindTaskTypeByID(ctx, *typeID)
	if err != nil {
		return false, err
	}
	return t.IsSystem && t.Name == "Epic", nil
}

// wouldCreateCycle reports whether making proposedParentID the parent of taskID
// would introduce a directed cycle in the task hierarchy.
func (s *Service) wouldCreateCycle(ctx context.Context, taskID, proposedParentID uuid.UUID) bool {
	current := proposedParentID
	const maxDepth = 50
	for range maxDepth {
		if current == taskID {
			return true
		}
		t, err := s.repo.FindTaskByID(ctx, current)
		if err != nil || t.ParentTaskID == nil {
			return false
		}
		current = *t.ParentTaskID
	}
	return false
}

// checkParentInProject refuses a parent that is not a live task of projectID.
// Without it a task could hang under a task of another project, and whatever
// reads a task's parent (the epic filter, automations) would then read across
// projects.
func (s *Service) checkParentInProject(ctx context.Context, projectID, parentID uuid.UUID) error {
	parent, err := s.repo.FindTaskByID(ctx, parentID)
	if errors.Is(err, taskdom.ErrTaskNotFound) {
		return taskdom.ErrTaskParentNotInProject
	}
	if err != nil {
		return err
	}
	if parent.ProjectID != projectID {
		return taskdom.ErrTaskParentNotInProject
	}
	return nil
}

// checkRefsInProject refuses a sprint, task type or assignee that is not a live
// entity of projectID. Missing and foreign ids give the same error, so the
// response cannot be used to probe ids that exist elsewhere. Nil/empty
// arguments are skipped.
type taskRefs struct {
	sprintID    *uuid.UUID
	taskTypeID  *uuid.UUID
	statusID    *uuid.UUID
	reporterID  *uuid.UUID
	assigneeIDs []uuid.UUID
}

// checkRefsInProject verifies that optional references supplied on a task write
// belong to projectID, returning ErrTaskRefNotInProject for both missing and
// foreign IDs so callers cannot probe across projects.
func (s *Service) checkRefsInProject(ctx context.Context, projectID uuid.UUID, refs taskRefs) error {
	if refs.taskTypeID != nil {
		tt, err := s.repo.FindTaskTypeByID(ctx, *refs.taskTypeID)
		if errors.Is(err, taskdom.ErrTypeNotFound) {
			return taskdom.ErrTaskRefNotInProject
		}
		if err != nil {
			return err
		}
		if tt.ProjectID != projectID {
			return taskdom.ErrTaskRefNotInProject
		}
	}
	if refs.statusID != nil {
		st, err := s.repo.FindTaskStatusByID(ctx, *refs.statusID)
		if errors.Is(err, taskdom.ErrStatusNotFound) {
			return taskdom.ErrTaskRefNotInProject
		}
		if err != nil {
			return err
		}
		if st.ProjectID != projectID {
			return taskdom.ErrTaskRefNotInProject
		}
	}
	if refs.sprintID != nil && s.sprints != nil {
		sp, err := s.sprints.FindSprintByID(ctx, *refs.sprintID)
		if errors.Is(err, sprintdom.ErrSprintNotFound) {
			return taskdom.ErrTaskRefNotInProject
		}
		if err != nil {
			return err
		}
		if sp.ProjectID != projectID {
			return taskdom.ErrTaskRefNotInProject
		}
	}
	if s.members != nil {
		if refs.reporterID != nil {
			m, err := s.members.FindMemberByID(ctx, *refs.reporterID)
			if errors.Is(err, projectdom.ErrMemberNotFound) {
				return taskdom.ErrTaskRefNotInProject
			}
			if err != nil {
				return err
			}
			if m.ProjectID != projectID {
				return taskdom.ErrTaskRefNotInProject
			}
		}
		for _, id := range refs.assigneeIDs {
			m, err := s.members.FindMemberByID(ctx, id)
			if errors.Is(err, projectdom.ErrMemberNotFound) {
				return taskdom.ErrTaskRefNotInProject
			}
			if err != nil {
				return err
			}
			if m.ProjectID != projectID {
				return taskdom.ErrTaskRefNotInProject
			}
		}
	}
	return nil
}

// checkUpdateRefs applies checkRefsInProject to the references an update
// changes. A value the task already holds is left alone, so a task that
// references a since-removed member, status, or sprint can still be edited.
func (s *Service) checkUpdateRefs(ctx context.Context, t *taskdom.Task, in taskdom.UpdateTaskInput) error {
	var refs taskRefs
	if in.SprintID != nil && *in.SprintID != nil && !sameID(t.SprintID, *in.SprintID) {
		refs.sprintID = *in.SprintID
	}
	if in.TaskTypeID != nil && *in.TaskTypeID != nil && !sameID(t.TaskTypeID, *in.TaskTypeID) {
		refs.taskTypeID = *in.TaskTypeID
	}
	if in.StatusID != nil && *in.StatusID != nil && !sameID(t.StatusID, *in.StatusID) {
		refs.statusID = *in.StatusID
	}
	if in.ReporterID != nil && *in.ReporterID != nil && !sameID(t.ReporterID, *in.ReporterID) {
		refs.reporterID = *in.ReporterID
	}
	if in.AssigneeIDs != nil {
		held := make(map[uuid.UUID]bool, len(t.AssigneeIDs))
		for _, id := range t.AssigneeIDs {
			held[id] = true
		}
		for _, id := range *in.AssigneeIDs {
			if !held[id] {
				refs.assigneeIDs = append(refs.assigneeIDs, id)
			}
		}
	}
	return s.checkRefsInProject(ctx, t.ProjectID, refs)
}

func sameID(current, next *uuid.UUID) bool {
	return current != nil && next != nil && *current == *next
}

// --- Tasks ------------------------------------------------------------------

// ListTasks returns a page of tasks. When filter.CursorAfter is nil, returns from
// the beginning. When set, returns tasks after the cursor position.
// Returns hasMore=true when a next page exists.
func (s *Service) ListTasks(ctx context.Context, projectID uuid.UUID, filter taskdom.TaskFilter, pageSize int, sort taskdom.TaskSort) ([]*taskdom.Task, bool, error) {
	if pageSize < 1 {
		pageSize = 20
	}
	return s.repo.ListTasks(ctx, projectID, filter, pageSize, sort)
}

// CountTasks returns the number of tasks in a project matching the given filter.
func (s *Service) CountTasks(ctx context.Context, projectID uuid.UUID, filter taskdom.TaskFilter) (int64, error) {
	return s.repo.CountTasks(ctx, projectID, filter)
}

// CountOpenTasksByProjects returns the number of non-done tasks across all of
// projectIDs in a single query.
func (s *Service) CountOpenTasksByProjects(ctx context.Context, projectIDs []uuid.UUID) (int64, error) {
	return s.repo.CountOpenTasksByProjects(ctx, projectIDs)
}

// SumTaskField sums a numeric field across all matching tasks, ignoring pagination.
func (s *Service) SumTaskField(ctx context.Context, projectID uuid.UUID, filter taskdom.TaskFilter, fieldKey string) (float64, error) {
	return s.repo.SumTaskField(ctx, projectID, filter, fieldKey)
}

// ListDistinctTags returns every distinct tag value used anywhere in the
// project — see taskdom.Repository.ListDistinctTags.
func (s *Service) ListDistinctTags(ctx context.Context, projectID uuid.UUID) ([]string, error) {
	return s.repo.ListDistinctTags(ctx, projectID)
}

// ListTaskView returns a view's cells. The dimensions' custom field types are
// resolved by the caller, as for ListTasks' group.
func (s *Service) ListTaskView(ctx context.Context, projectID uuid.UUID, q taskdom.ViewQuery) ([]taskdom.ViewCell, error) {
	return s.repo.ListTaskView(ctx, projectID, q)
}

// ListGroupColumns returns the columns of a group-by dimension — see
// taskdom.Repository.ListGroupColumns. by is one of the taskdom.GroupBy*
// dimensions with data-derived columns (tags, assignee, reporter) or the key of
// a custom field; a custom field's type is resolved here, not taken from the
// caller.
func (s *Service) ListGroupColumns(ctx context.Context, projectID uuid.UUID, filter taskdom.TaskFilter, by string) ([]taskdom.GroupColumn, error) {
	fieldType := ""
	switch by {
	case taskdom.GroupByTags, taskdom.GroupByAssignee, taskdom.GroupByReporter:
	case taskdom.GroupByStatus, taskdom.GroupBySprint, taskdom.GroupByType, taskdom.GroupByImportance:
		return nil, apierr.New(apierr.CodeBadRequest, "column_by has a fixed set of columns")
	default:
		cfs, err := s.repo.ListCustomFieldDefinitions(ctx, projectID)
		if err != nil {
			return nil, err
		}
		found := false
		for _, cf := range cfs {
			if cf.FieldKey == by {
				fieldType = string(cf.FieldType)
				found = true
				break
			}
		}
		if !found {
			return nil, taskdom.ErrCustomFieldNotFound
		}
	}
	return s.repo.ListGroupColumns(ctx, projectID, filter, by, fieldType)
}

// ListAssignedTasks returns open tasks assigned to any of memberIDs, across
// their respective projects — see taskdom.Repository.ListAssignedTasks.
func (s *Service) ListAssignedTasks(ctx context.Context, memberIDs []uuid.UUID, limit int, cursorAfter *string) ([]*taskdom.Task, bool, error) {
	if limit < 1 {
		limit = 10
	}
	return s.repo.ListAssignedTasks(ctx, memberIDs, limit, cursorAfter)
}

// ListWaitingTasks returns open tasks in any of projectIDs, least recently
// updated first — see taskdom.Repository.ListWaitingTasks.
func (s *Service) ListWaitingTasks(ctx context.Context, projectIDs []uuid.UUID, limit int) ([]*taskdom.Task, bool, error) {
	if limit < 1 {
		limit = 10
	}
	return s.repo.ListWaitingTasks(ctx, projectIDs, limit)
}

// GetTask returns the task with the given ID, verifying it belongs to projectID.
func (s *Service) GetTask(ctx context.Context, projectID, id uuid.UUID) (*taskdom.Task, error) {
	t, err := s.repo.FindTaskByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if t.ProjectID != projectID {
		return nil, taskdom.ErrTaskNotFound
	}
	return t, nil
}

// GetTaskByNumber returns the task with the given project-scoped sequential number.
func (s *Service) GetTaskByNumber(ctx context.Context, projectID uuid.UUID, taskNumber int64) (*taskdom.Task, error) {
	return s.repo.FindTaskByNumber(ctx, projectID, taskNumber)
}

// GetTaskByKey returns the non-deleted task matching the given project prefix and task number.
func (s *Service) GetTaskByKey(ctx context.Context, prefix string, taskNumber int64) (*taskdom.Task, error) {
	return s.repo.FindTaskByKey(ctx, prefix, taskNumber)
}

// CreateTask creates a new task. When TaskTypeID or StatusID are not provided,
// the project's default task type / status is resolved automatically.
func (s *Service) CreateTask(ctx context.Context, in taskdom.CreateTaskInput) (*taskdom.Task, error) {
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return nil, taskdom.ErrTaskTitleInvalid
	}

	if err := s.checkRefsInProject(ctx, in.ProjectID, taskRefs{
		sprintID:    in.SprintID,
		taskTypeID:  in.TaskTypeID,
		statusID:    in.StatusID,
		reporterID:  in.ReporterID,
		assigneeIDs: in.AssigneeIDs,
	}); err != nil {
		return nil, err
	}

	if in.ParentTaskID != nil {
		if err := s.checkParentInProject(ctx, in.ProjectID, *in.ParentTaskID); err != nil {
			return nil, err
		}
		isEpic, err := s.isEpicTaskType(ctx, in.TaskTypeID)
		if err != nil {
			return nil, err
		}
		if isEpic {
			return nil, taskdom.ErrEpicCannotHaveParent
		}
	}

	taskTypeID := in.TaskTypeID
	if taskTypeID == nil {
		if dt, err := s.repo.FindDefaultTaskType(ctx, in.ProjectID); err != nil {
			return nil, err
		} else if dt != nil {
			taskTypeID = &dt.ID
		}
	}

	statusID := in.StatusID
	if statusID == nil {
		if ds, err := s.repo.FindDefaultTaskStatus(ctx, in.ProjectID); err != nil {
			return nil, err
		} else if ds != nil {
			statusID = &ds.ID
		}
	}

	cf := in.CustomFields
	if cf == nil {
		cf = map[string]any{}
	}
	tags := in.Tags
	if tags == nil {
		tags = []string{}
	}
	assigneeIDs := in.AssigneeIDs
	if assigneeIDs == nil {
		assigneeIDs = []uuid.UUID{}
	}
	assignmentMode := in.AssignmentMode
	if assignmentMode == "" {
		assignmentMode = taskdom.AssignmentModeManual
	} else if !taskdom.ValidAssignmentModes[assignmentMode] {
		return nil, taskdom.ErrTaskAssignmentModeInvalid
	}

	now := time.Now()
	t := &taskdom.Task{
		ID:             uuid.New(),
		ProjectID:      in.ProjectID,
		TaskTypeID:     taskTypeID,
		StatusID:       statusID,
		SprintID:       in.SprintID,
		ParentTaskID:   in.ParentTaskID,
		Title:          title,
		Description:    in.Description,
		Importance:     in.Importance,
		StoryPoints:    in.StoryPoints,
		AssigneeIDs:    assigneeIDs,
		ReporterID:     in.ReporterID,
		CustomFields:   cf,
		StartDate:      in.StartDate,
		DueDate:        in.DueDate,
		Tags:           tags,
		CreatedAt:      now,
		UpdatedAt:      now,
		AssignmentMode: assignmentMode,
	}

	if err := s.repo.CreateTask(ctx, t); err != nil {
		return nil, err
	}
	return t, nil
}

// UpdateTask updates the mutable fields of an existing task.
func (s *Service) UpdateTask(ctx context.Context, projectID, id uuid.UUID, in taskdom.UpdateTaskInput) (*taskdom.Task, error) {
	// The parent/type rules (own parent, cycles, Epic-can't-have-parent) depend
	// on both fields together, so a save touching either must read and check
	// them under the row lock — otherwise two concurrent saves each validate
	// against the old value of the other's field and both write.
	if in.ParentTaskID != nil || in.TaskTypeID != nil || in.IfVersion != nil {
		return s.UpdateTaskAtomic(ctx, projectID, id, func(*taskdom.Task) (taskdom.UpdateTaskInput, bool) {
			return in, true
		})
	}
	t, err := s.repo.FindTaskByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if t.ProjectID != projectID {
		return nil, taskdom.ErrTaskNotFound
	}
	fields, err := s.applyTaskUpdate(ctx, t, in)
	if err != nil {
		return nil, err
	}
	// Write only the submitted fields: t was read without a lock, so writing
	// every column back would revert any field a concurrent save changed.
	var customFieldsPatch map[string]any
	if in.CustomFields != nil {
		customFieldsPatch = *in.CustomFields
	}
	if err := s.repo.UpdateTaskFields(ctx, t, fields, customFieldsPatch); err != nil {
		return nil, err
	}
	// t's untouched fields may be stale; return what is actually stored.
	return s.repo.FindTaskByID(ctx, id)
}

// UpdateTaskAtomic is UpdateTask, but the read decide bases its decision on
// and the resulting write happen inside one DB transaction with the row
// locked for the duration — see taskdom.Repository.UpdateTaskAtomic's doc
// comment. decide returns (in, true) to validate and apply in through the
// same applyTaskUpdate path UpdateTask uses, or ok=false to leave the task
// untouched (no write, no error).
func (s *Service) UpdateTaskAtomic(ctx context.Context, projectID, id uuid.UUID, decide func(current *taskdom.Task) (taskdom.UpdateTaskInput, bool)) (*taskdom.Task, error) {
	return s.repo.UpdateTaskAtomic(ctx, id, func(current *taskdom.Task) (*taskdom.Task, error) {
		if current.ProjectID != projectID {
			return nil, taskdom.ErrTaskNotFound
		}
		in, ok := decide(current)
		if !ok {
			return nil, nil
		}
		if in.IfVersion != nil && current.Version != *in.IfVersion {
			return nil, taskdom.ErrVersionConflict
		}
		if _, err := s.applyTaskUpdate(ctx, current, in); err != nil {
			return nil, err
		}
		return current, nil
	})
}

// checkBlockersBeforeDone refuses moving t into a done-category status while
// a task that blocks it is still open, in projects that opted in via the
// "enforce_blocking_links" project setting. Moves that don't change the
// status, or that target a non-done status, are never checked, so reopening
// or shuffling a blocked task is always allowed. Every status write (HTTP,
// board drag, automation update_task, MCP) goes through applyTaskUpdate, so
// this one check covers all of them.
func (s *Service) checkBlockersBeforeDone(ctx context.Context, t *taskdom.Task, next *uuid.UUID) error {
	if next == nil || (t.StatusID != nil && *t.StatusID == *next) {
		return nil
	}
	// The project setting is read first so projects that haven't opted in
	// pay no extra status lookup and see no change in behaviour at all.
	enforced, err := s.repo.ProjectEnforcesBlockingLinks(ctx, t.ProjectID)
	if err != nil || !enforced {
		return err
	}
	status, err := s.repo.FindTaskStatusByID(ctx, *next)
	if err != nil {
		return err
	}
	if status.Category != taskdom.StatusCategoryDone {
		return nil
	}
	open, err := s.repo.ListOpenBlockerNumbers(ctx, t.ID)
	if err != nil {
		return err
	}
	if len(open) > 0 {
		return &taskdom.BlockedByOpenTasksError{TaskNumbers: open}
	}
	return nil
}

// applyTaskUpdate validates in against t's current state and this task's
// project (parent-cycle/epic-parent constraints) and mutates t in place —
// shared by UpdateTask and UpdateTaskAtomic so both apply identical
// validation no matter how the read that produced t was obtained.
func (s *Service) applyTaskUpdate(ctx context.Context, t *taskdom.Task, in taskdom.UpdateTaskInput) ([]taskdom.TaskField, error) {
	var fields []taskdom.TaskField
	if title := strings.TrimSpace(in.Title); title != "" {
		t.Title = title
		fields = append(fields, taskdom.TaskFieldTitle)
	}

	// Compute the effective parent and type IDs after the update to validate constraints.
	effectiveParentID := t.ParentTaskID
	if in.ParentTaskID != nil {
		effectiveParentID = *in.ParentTaskID
	}
	effectiveTypeID := t.TaskTypeID
	if in.TaskTypeID != nil {
		effectiveTypeID = *in.TaskTypeID
	}
	// Validate parent constraints using the post-update effective values.
	if effectiveParentID != nil {
		if *effectiveParentID == t.ID {
			return nil, taskdom.ErrTaskCannotBeOwnParent
		}
		// Checked only when the parent changes: a row written before this rule
		// may hold a parent that would fail it, and saving its other fields
		// must keep working.
		if t.ParentTaskID == nil || *t.ParentTaskID != *effectiveParentID {
			if err := s.checkParentInProject(ctx, t.ProjectID, *effectiveParentID); err != nil {
				return nil, err
			}
		}
		if s.wouldCreateCycle(ctx, t.ID, *effectiveParentID) {
			return nil, taskdom.ErrTaskParentCycleDetected
		}
		isEpic, err := s.isEpicTaskType(ctx, effectiveTypeID)
		if err != nil {
			return nil, err
		}
		if isEpic {
			return nil, taskdom.ErrEpicCannotHaveParent
		}
	}

	if err := s.checkUpdateRefs(ctx, t, in); err != nil {
		return nil, err
	}

	if in.TaskTypeID != nil {
		t.TaskTypeID = *in.TaskTypeID
		fields = append(fields, taskdom.TaskFieldTaskType)
	}
	if in.StatusID != nil {
		if err := s.checkBlockersBeforeDone(ctx, t, *in.StatusID); err != nil {
			return nil, err
		}
		t.StatusID = *in.StatusID
		fields = append(fields, taskdom.TaskFieldStatus)
	}
	if in.SprintID != nil {
		t.SprintID = *in.SprintID
		fields = append(fields, taskdom.TaskFieldSprint)
	}
	if in.ParentTaskID != nil {
		t.ParentTaskID = *in.ParentTaskID
		fields = append(fields, taskdom.TaskFieldParentTask)
	}
	if in.Description != nil {
		t.Description = *in.Description
		fields = append(fields, taskdom.TaskFieldDescription)
	}
	if in.Importance != nil {
		t.Importance = *in.Importance
		fields = append(fields, taskdom.TaskFieldImportance)
	}
	if in.StoryPoints != nil {
		t.StoryPoints = *in.StoryPoints
		fields = append(fields, taskdom.TaskFieldStoryPoints)
	}
	// A human explicitly changing AssigneeIDs without also (re)stating
	// AssignmentMode in the same request means "I'm picking this myself" —
	// flip out of auto mode so a later empty-assignee event doesn't
	// re-trigger Jev resolution and silently override their pick. The
	// autofill consumer's own assignment writes always resend
	// AssignmentMode: AssignmentModeAuto alongside AssigneeIDs specifically
	// to avoid tripping this (see worker.TaskAutofillConsumer).
	if in.AssigneeIDs != nil {
		t.AssigneeIDs = *in.AssigneeIDs
		fields = append(fields, taskdom.TaskFieldAssignees)
		if in.AssignmentMode == nil && t.AssignmentMode == taskdom.AssignmentModeAuto {
			t.AssignmentMode = taskdom.AssignmentModeManual
			fields = append(fields, taskdom.TaskFieldAssignmentMode)
		}
	}
	if in.AssignmentMode != nil {
		if !taskdom.ValidAssignmentModes[*in.AssignmentMode] {
			return nil, taskdom.ErrTaskAssignmentModeInvalid
		}
		t.AssignmentMode = *in.AssignmentMode
		fields = append(fields, taskdom.TaskFieldAssignmentMode)
	}
	if in.ReporterID != nil {
		t.ReporterID = *in.ReporterID
		fields = append(fields, taskdom.TaskFieldReporter)
	}
	if in.CustomFields != nil {
		// Merge, don't replace: see UpdateTaskInput's doc comment.
		merged := make(map[string]any, len(t.CustomFields)+len(*in.CustomFields))
		maps.Copy(merged, t.CustomFields)
		maps.Copy(merged, *in.CustomFields)
		t.CustomFields = merged
		fields = append(fields, taskdom.TaskFieldCustomFields)
	}
	if in.StartDate != nil {
		t.StartDate = *in.StartDate
		fields = append(fields, taskdom.TaskFieldStartDate)
	}
	if in.DueDate != nil {
		t.DueDate = *in.DueDate
		fields = append(fields, taskdom.TaskFieldDueDate)
	}
	if in.Tags != nil {
		t.Tags = *in.Tags
		fields = append(fields, taskdom.TaskFieldTags)
	}
	t.UpdatedAt = time.Now()
	return fields, nil
}

// DeleteTask soft-deletes a task by ID, verifying it belongs to projectID.
func (s *Service) DeleteTask(ctx context.Context, projectID, id uuid.UUID) error {
	t, err := s.repo.FindTaskByID(ctx, id)
	if err != nil {
		return err
	}
	if t.ProjectID != projectID {
		return taskdom.ErrTaskNotFound
	}
	return s.repo.DeleteTask(ctx, id)
}

// --- Custom Field Definitions -----------------------------------------------

// ListCustomFieldDefinitions returns all custom field definitions for a project.
func (s *Service) ListCustomFieldDefinitions(ctx context.Context, projectID uuid.UUID) ([]*taskdom.CustomFieldDefinition, error) {
	return s.repo.ListCustomFieldDefinitions(ctx, projectID)
}

// GetCustomFieldDefinition returns the custom field definition with the given ID,
// verifying it belongs to projectID.
func (s *Service) GetCustomFieldDefinition(ctx context.Context, projectID, id uuid.UUID) (*taskdom.CustomFieldDefinition, error) {
	f, err := s.repo.FindCustomFieldDefinitionByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if f.ProjectID != projectID {
		return nil, taskdom.ErrCustomFieldNotFound
	}
	return f, nil
}

// CreateCustomFieldDefinition creates a new custom field definition.
func (s *Service) CreateCustomFieldDefinition(ctx context.Context, in taskdom.CreateCustomFieldDefinitionInput) (*taskdom.CustomFieldDefinition, error) {
	fieldKey := strings.TrimSpace(in.FieldKey)
	if fieldKey == "" {
		return nil, taskdom.ErrCustomFieldKeyInvalid
	}
	displayName := strings.TrimSpace(in.DisplayName)
	if displayName == "" {
		return nil, taskdom.ErrCustomFieldNameInvalid
	}
	if !taskdom.ValidFieldTypes[in.FieldType] {
		return nil, taskdom.ErrCustomFieldTypeInvalid
	}

	opts := in.Options
	if opts == nil {
		opts = []taskdom.CustomFieldOption{}
	}

	// rows only applies to long_text; every other type keeps the default.
	rows := taskdom.DefaultLongTextRows
	if in.FieldType == taskdom.FieldTypeLongText {
		rows = taskdom.ClampLongTextRows(in.Rows)
	}

	now := time.Now()
	f := &taskdom.CustomFieldDefinition{
		ID:          uuid.New(),
		ProjectID:   in.ProjectID,
		FieldKey:    fieldKey,
		DisplayName: displayName,
		FieldType:   in.FieldType,
		Options:     opts,
		IsRequired:  in.IsRequired,
		UseInSearch: in.UseInSearch,
		Rows:        rows,
		CreatedAt:   now,
		UpdatedAt:   now,
	}

	if err := s.repo.CreateCustomFieldDefinition(ctx, f); err != nil {
		return nil, err
	}
	s.recordSchema(ctx, f.ProjectID, TopicCustomFieldCreated, f.DisplayName)
	return f, nil
}

// UpdateCustomFieldDefinition updates the mutable fields of a custom field
// definition. The field_key is immutable after creation.
func (s *Service) UpdateCustomFieldDefinition(ctx context.Context, projectID, id uuid.UUID, in taskdom.UpdateCustomFieldDefinitionInput) (*taskdom.CustomFieldDefinition, error) {
	f, err := s.repo.FindCustomFieldDefinitionByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if f.ProjectID != projectID {
		return nil, taskdom.ErrCustomFieldNotFound
	}

	if displayName := strings.TrimSpace(in.DisplayName); displayName != "" {
		f.DisplayName = displayName
	}
	if in.FieldType != nil {
		if !taskdom.ValidFieldTypes[*in.FieldType] {
			return nil, taskdom.ErrCustomFieldTypeInvalid
		}
		f.FieldType = *in.FieldType
	}
	if in.Options != nil {
		f.Options = in.Options
	}
	if in.IsRequired != nil {
		f.IsRequired = *in.IsRequired
	}
	if in.UseInSearch != nil {
		f.UseInSearch = *in.UseInSearch
	}
	if f.FieldType != taskdom.FieldTypeLongText {
		f.Rows = taskdom.DefaultLongTextRows
	} else if in.Rows != nil {
		f.Rows = taskdom.ClampLongTextRows(*in.Rows)
	}
	f.UpdatedAt = time.Now()

	if err := s.repo.UpdateCustomFieldDefinition(ctx, f); err != nil {
		return nil, err
	}
	s.recordSchema(ctx, f.ProjectID, TopicCustomFieldUpdated, f.DisplayName)
	return f, nil
}

// DeleteCustomFieldDefinition removes a custom field definition by ID,
// verifying it belongs to projectID.
func (s *Service) DeleteCustomFieldDefinition(ctx context.Context, projectID, id uuid.UUID) error {
	f, err := s.repo.FindCustomFieldDefinitionByID(ctx, id)
	if err != nil {
		return err
	}
	if f.ProjectID != projectID {
		return taskdom.ErrCustomFieldNotFound
	}
	if err := s.repo.DeleteCustomFieldDefinition(ctx, id); err != nil {
		return err
	}
	s.recordSchema(ctx, projectID, TopicCustomFieldDeleted, f.DisplayName)
	return nil
}
