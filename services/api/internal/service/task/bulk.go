package tasksvc

import (
	"context"
	"errors"
	"slices"

	"github.com/google/uuid"

	projectdom "github.com/Paca-AI/api/internal/domain/project"
	sprintdom "github.com/Paca-AI/api/internal/domain/sprint"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
)

// DeleteTasks implements taskdom.Service.
func (s *Service) DeleteTasks(ctx context.Context, projectID uuid.UUID, ids []uuid.UUID) ([]uuid.UUID, error) {
	return s.repo.DeleteTasks(ctx, projectID, ids)
}

// UpdateTasks implements taskdom.Service. Each task goes through the same
// rules as a single update; what they look up (the new status, sprint,
// assignees, ...) is read once for the whole batch.
func (s *Service) UpdateTasks(ctx context.Context, projectID uuid.UUID, ids []uuid.UUID, in taskdom.UpdateTaskInput, addAssignees []uuid.UUID) ([]taskdom.BulkResult, error) {
	repo := &batchRepo{Repository: s.repo, ids: ids}
	batch := *s
	batch.repo = repo
	if s.members != nil {
		batch.members = &batchMembers{next: s.members}
	}
	if s.sprints != nil {
		batch.sprints = &batchSprints{next: s.sprints}
	}

	before := make(map[uuid.UUID]*taskdom.Task, len(ids))
	after := make(map[uuid.UUID]*taskdom.Task, len(ids))
	failed, err := s.repo.UpdateTasksAtomic(ctx, ids, func(current *taskdom.Task) (*taskdom.Task, error) {
		if current.ProjectID != projectID {
			return nil, taskdom.ErrTaskNotFound
		}
		old := *current
		change := in
		if len(addAssignees) > 0 {
			merged := slices.Clone(current.AssigneeIDs)
			for _, id := range addAssignees {
				if !slices.Contains(merged, id) {
					merged = append(merged, id)
				}
			}
			change.AssigneeIDs = &merged
		}
		if _, err := batch.applyTaskUpdate(ctx, current, change); err != nil {
			return nil, err
		}
		// A blocker finished earlier in this batch no longer blocks the rest.
		if change.StatusID != nil && *change.StatusID != nil {
			if st, err := repo.FindTaskStatusByID(ctx, **change.StatusID); err == nil && st.Category == taskdom.StatusCategoryDone {
				repo.done = append(repo.done, current.TaskNumber)
			}
		}
		before[current.ID], after[current.ID] = &old, current
		return current, nil
	})
	if err != nil {
		return nil, err
	}
	out := make([]taskdom.BulkResult, len(ids))
	for i, id := range ids {
		if err := failed[id]; err != nil {
			out[i] = taskdom.BulkResult{TaskID: id, Err: err}
			continue
		}
		out[i] = taskdom.BulkResult{TaskID: id, Before: before[id], After: after[id]}
	}
	return out, nil
}

// lookup is one remembered answer, found or not.
type lookup[T any] struct {
	value T
	err   error
}

func remember[K comparable, T any](m *map[K]lookup[T], key K, load func() (T, error)) (T, error) {
	if got, ok := (*m)[key]; ok {
		return got.value, got.err
	}
	v, err := load()
	// Only an answer is remembered, not a failure to get one.
	if err == nil || errors.Is(err, taskdom.ErrTypeNotFound) || errors.Is(err, taskdom.ErrStatusNotFound) ||
		errors.Is(err, taskdom.ErrTaskNotFound) || errors.Is(err, projectdom.ErrMemberNotFound) ||
		errors.Is(err, sprintdom.ErrSprintNotFound) {
		if *m == nil {
			*m = map[K]lookup[T]{}
		}
		(*m)[key] = lookup[T]{v, err}
	}
	return v, err
}

// batchRepo remembers, for one bulk update, what every task's rules read.
type batchRepo struct {
	taskdom.Repository
	ids  []uuid.UUID
	done []int64 // numbers of the tasks this batch has moved to done

	types    map[uuid.UUID]lookup[*taskdom.TaskType]
	statuses map[uuid.UUID]lookup[*taskdom.TaskStatus]
	tasks    map[uuid.UUID]lookup[*taskdom.Task]
	enforces map[uuid.UUID]lookup[bool]
	blockers map[uuid.UUID][]int64
}

func (r *batchRepo) FindTaskTypeByID(ctx context.Context, id uuid.UUID) (*taskdom.TaskType, error) {
	return remember(&r.types, id, func() (*taskdom.TaskType, error) { return r.Repository.FindTaskTypeByID(ctx, id) })
}

func (r *batchRepo) FindTaskStatusByID(ctx context.Context, id uuid.UUID) (*taskdom.TaskStatus, error) {
	return remember(&r.statuses, id, func() (*taskdom.TaskStatus, error) { return r.Repository.FindTaskStatusByID(ctx, id) })
}

// FindTaskByID serves the parent checks: the new parent and its ancestors are
// the same for every task.
func (r *batchRepo) FindTaskByID(ctx context.Context, id uuid.UUID) (*taskdom.Task, error) {
	return remember(&r.tasks, id, func() (*taskdom.Task, error) { return r.Repository.FindTaskByID(ctx, id) })
}

func (r *batchRepo) ProjectEnforcesBlockingLinks(ctx context.Context, projectID uuid.UUID) (bool, error) {
	return remember(&r.enforces, projectID, func() (bool, error) { return r.Repository.ProjectEnforcesBlockingLinks(ctx, projectID) })
}

func (r *batchRepo) ListOpenBlockerNumbers(ctx context.Context, taskID uuid.UUID) ([]int64, error) {
	if r.blockers == nil {
		all, err := r.ListOpenBlockerNumbersByTask(ctx, r.ids)
		if err != nil {
			return nil, err
		}
		r.blockers = all
	}
	var open []int64
	for _, n := range r.blockers[taskID] {
		if !slices.Contains(r.done, n) {
			open = append(open, n)
		}
	}
	return open, nil
}

type batchMembers struct {
	next  memberFinder
	found map[uuid.UUID]lookup[*projectdom.ProjectMember]
}

func (b *batchMembers) FindMemberByID(ctx context.Context, id uuid.UUID) (*projectdom.ProjectMember, error) {
	return remember(&b.found, id, func() (*projectdom.ProjectMember, error) { return b.next.FindMemberByID(ctx, id) })
}

type batchSprints struct {
	next  sprintFinder
	found map[uuid.UUID]lookup[*sprintdom.Sprint]
}

func (b *batchSprints) FindSprintByID(ctx context.Context, id uuid.UUID) (*sprintdom.Sprint, error) {
	return remember(&b.found, id, func() (*sprintdom.Sprint, error) { return b.next.FindSprintByID(ctx, id) })
}
