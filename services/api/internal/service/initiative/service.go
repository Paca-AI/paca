// Package initiativesvc implements the initiative use cases.
package initiativesvc

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	initiativedom "github.com/Paca-AI/api/internal/domain/initiative"
)

// Service implements initiativedom.Service.
type Service struct {
	repo initiativedom.Repository
}

var _ initiativedom.Service = (*Service)(nil)

// New returns a Service over repo.
func New(repo initiativedom.Repository) *Service {
	return &Service{repo: repo}
}

// List returns one page, newest first, and the cursor of the next ("" when
// this is the last).
func (s *Service) List(ctx context.Context, filter initiativedom.Filter, cursor string, limit int) ([]*initiativedom.Initiative, string, error) {
	for _, st := range filter.Statuses {
		if !initiativedom.ValidStatuses[st] {
			return nil, "", initiativedom.ErrStatusInvalid
		}
	}
	after, err := decodeCursor(cursor)
	if err != nil {
		return nil, "", err
	}
	items, hasMore, err := s.repo.List(ctx, filter, after, limit)
	if err != nil {
		return nil, "", err
	}
	next := ""
	if hasMore && len(items) > 0 {
		last := items[len(items)-1]
		next = initiativedom.Cursor{At: last.CreatedAt, ID: last.ID}.Encode()
	}
	return items, next, nil
}

// Get returns one live initiative.
func (s *Service) Get(ctx context.Context, id uuid.UUID) (*initiativedom.Initiative, error) {
	return s.repo.FindByID(ctx, id)
}

// Create validates and stores a new initiative.
func (s *Service) Create(ctx context.Context, in initiativedom.CreateInput) (*initiativedom.Initiative, error) {
	now := time.Now().UTC()
	item := &initiativedom.Initiative{
		ID:          uuid.New(),
		Title:       strings.TrimSpace(in.Title),
		Description: in.Description,
		Status:      in.Status,
		Importance:  in.Importance,
		StartDate:   day(in.StartDate),
		TargetDate:  day(in.TargetDate),
		CreatedBy:   in.CreatedBy,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if item.Status == "" {
		item.Status = initiativedom.StatusProposed
	}
	if in.OwnerID != nil {
		item.Owner = &initiativedom.Owner{ID: *in.OwnerID}
	}
	applyMetric(&item.Metric, in.Metric, now)
	if err := validate(item); err != nil {
		return nil, err
	}
	if in.OwnerID != nil {
		if err := s.checkOwner(ctx, *in.OwnerID); err != nil {
			return nil, err
		}
	}
	if err := s.repo.Create(ctx, item); err != nil {
		return nil, err
	}
	return s.repo.FindByID(ctx, item.ID)
}

// Update changes the fields set in in.
func (s *Service) Update(ctx context.Context, id uuid.UUID, in initiativedom.UpdateInput) (*initiativedom.Initiative, error) {
	current, err := s.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	// The owner is looked up only when it changes, so a deactivated owner does
	// not block unrelated edits. It happens before the row is locked.
	if in.OwnerID != nil && *in.OwnerID != nil && (current.Owner == nil || current.Owner.ID != **in.OwnerID) {
		if err := s.checkOwner(ctx, **in.OwnerID); err != nil {
			return nil, err
		}
	}
	err = s.repo.Update(ctx, id, func(item *initiativedom.Initiative) error {
		applyUpdate(item, in, time.Now().UTC())
		return validate(item)
	})
	if err != nil {
		return nil, err
	}
	return s.repo.FindByID(ctx, id)
}

// applyUpdate merges the fields set in in into item.
func applyUpdate(item *initiativedom.Initiative, in initiativedom.UpdateInput, now time.Time) {
	if in.Title != nil {
		item.Title = strings.TrimSpace(*in.Title)
	}
	if in.Description != nil {
		item.Description = *in.Description
	}
	if in.Status != nil {
		item.Status = *in.Status
	}
	if in.Importance != nil {
		item.Importance = *in.Importance
	}
	if in.OwnerID != nil {
		item.Owner = nil
		if *in.OwnerID != nil {
			item.Owner = &initiativedom.Owner{ID: **in.OwnerID}
		}
	}
	if in.StartDate != nil {
		item.StartDate = day(*in.StartDate)
	}
	if in.TargetDate != nil {
		item.TargetDate = day(*in.TargetDate)
	}
	if in.ClearMetric {
		item.Metric = initiativedom.Metric{}
	}
	applyMetric(&item.Metric, in.Metric, now)
	item.UpdatedAt = now
}

// Delete soft-deletes an initiative.
func (s *Service) Delete(ctx context.Context, id uuid.UUID) error {
	return s.repo.Delete(ctx, id)
}

// ProjectIDs returns the participating projects of the initiatives.
func (s *Service) ProjectIDs(ctx context.Context, ids []uuid.UUID) ([]uuid.UUID, error) {
	return s.repo.ProjectIDs(ctx, ids)
}

// Work returns the work progress of each initiative.
func (s *Service) Work(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]initiativedom.Work, error) {
	return s.repo.Work(ctx, ids)
}

// AddProject makes a project participate.
func (s *Service) AddProject(ctx context.Context, id, projectID uuid.UUID, by *uuid.UUID) error {
	if _, err := s.repo.FindByID(ctx, id); err != nil {
		return err
	}
	return s.repo.AddProject(ctx, id, projectID, by)
}

// RemoveProject drops a project and the links to its tasks.
func (s *Service) RemoveProject(ctx context.Context, id, projectID uuid.UUID) error {
	if _, err := s.repo.FindByID(ctx, id); err != nil {
		return err
	}
	return s.repo.RemoveProject(ctx, id, projectID)
}

// AddTask links a task of projectID.
func (s *Service) AddTask(ctx context.Context, id, projectID, taskID uuid.UUID, by *uuid.UUID) error {
	if _, err := s.repo.FindByID(ctx, id); err != nil {
		return err
	}
	return s.repo.AddTask(ctx, id, projectID, taskID, by)
}

// RemoveTask unlinks a task.
func (s *Service) RemoveTask(ctx context.Context, id, taskID uuid.UUID) error {
	if _, err := s.repo.FindByID(ctx, id); err != nil {
		return err
	}
	return s.repo.RemoveTask(ctx, id, taskID)
}

// ListForTask returns initiatives linked to this task or a readable ancestor.
func (s *Service) ListForTask(ctx context.Context, projectID, taskID uuid.UUID) ([]initiativedom.TaskInitiative, error) {
	return s.repo.ListForTask(ctx, projectID, taskID)
}

// ListTasks returns one page of the directly linked tasks.
func (s *Service) ListTasks(ctx context.Context, id uuid.UUID, cursor string, limit int) ([]*initiativedom.LinkedTask, string, error) {
	after, err := decodeCursor(cursor)
	if err != nil {
		return nil, "", err
	}
	if _, err := s.repo.FindByID(ctx, id); err != nil {
		return nil, "", err
	}
	items, hasMore, err := s.repo.ListTasks(ctx, id, after, limit)
	if err != nil {
		return nil, "", err
	}
	next := ""
	if hasMore && len(items) > 0 {
		last := items[len(items)-1]
		next = initiativedom.Cursor{At: last.LinkedAt, ID: last.Task.ID}.Encode()
	}
	return items, next, nil
}

func decodeCursor(s string) (*initiativedom.Cursor, error) {
	if s == "" {
		return nil, nil
	}
	c, err := initiativedom.DecodeCursor(s)
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// validate checks the merged initiative.
func validate(in *initiativedom.Initiative) error {
	if n := utf8.RuneCountInString(in.Title); n == 0 || n > initiativedom.MaxTitleLength {
		return initiativedom.ErrTitleInvalid
	}
	if !initiativedom.ValidStatuses[in.Status] {
		return initiativedom.ErrStatusInvalid
	}
	if in.StartDate != nil && in.TargetDate != nil && in.StartDate.After(*in.TargetDate) {
		return initiativedom.ErrDatesInvalid
	}
	if tooLong(in.Metric.Name, initiativedom.MaxMetricNameLength) || tooLong(in.Metric.Unit, initiativedom.MaxMetricUnitLength) {
		return initiativedom.ErrMetricInvalid
	}
	return nil
}

// checkOwner requires id to be a live account.
func (s *Service) checkOwner(ctx context.Context, id uuid.UUID) error {
	ok, err := s.repo.OwnerExists(ctx, id)
	if err != nil {
		return err
	}
	if !ok {
		return initiativedom.ErrOwnerInvalid
	}
	return nil
}

func tooLong(s *string, max int) bool {
	return s != nil && utf8.RuneCountInString(*s) > max
}

// applyMetric merges p into m. Entering the current value records when, even
// if it is the same number: it says the value was checked.
func applyMetric(m *initiativedom.Metric, p initiativedom.MetricPatch, now time.Time) {
	if p.Name != nil {
		m.Name = blankToNil(*p.Name)
	}
	if p.Unit != nil {
		m.Unit = blankToNil(*p.Unit)
	}
	if p.Baseline != nil {
		m.Baseline = *p.Baseline
	}
	if p.Target != nil {
		m.Target = *p.Target
	}
	if p.Current != nil {
		m.Current = *p.Current
		if m.Current == nil {
			m.UpdatedAt = nil
		} else {
			m.UpdatedAt = &now
		}
	}
}

func blankToNil(s *string) *string {
	if s == nil {
		return nil
	}
	v := strings.TrimSpace(*s)
	if v == "" {
		return nil
	}
	return &v
}

// day drops the time of day: initiative dates are calendar days.
func day(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	y, m, d := t.UTC().Date()
	v := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	return &v
}
