// Package projectgroupsvc implements the project group use cases.
package projectgroupsvc

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	projectgroupdom "github.com/Paca-AI/api/internal/domain/projectgroup"
	activitysvc "github.com/Paca-AI/api/internal/service/activity"
	projectsvc "github.com/Paca-AI/api/internal/service/project"
)

// ProjectCache drops cached projects; *projectsvc.CachedService implements it.
type ProjectCache interface {
	InvalidateProjects(ctx context.Context, projectIDs ...uuid.UUID)
}

// Service implements projectgroupdom.Service.
type Service struct {
	repo     projectgroupdom.Repository
	projects ProjectCache
	activity activitysvc.Recorder
	access   *projectsvc.GroupAccess
}

var _ projectgroupdom.Service = (*Service)(nil)

// New returns a Service over repo. Deleting a group changes its projects, so it
// also drops them from projects and records the change in activity. access does
// what follows a change of a member's roles.
func New(repo projectgroupdom.Repository, projects ProjectCache, activity activitysvc.Recorder, access *projectsvc.GroupAccess) *Service {
	return &Service{repo: repo, projects: projects, activity: activity, access: access}
}

// List returns the groups viewer sees, by name.
func (s *Service) List(ctx context.Context, viewer projectgroupdom.Viewer) ([]*projectgroupdom.Group, error) {
	return s.repo.List(ctx, viewer)
}

// Get returns one group viewer sees.
func (s *Service) Get(ctx context.Context, viewer projectgroupdom.Viewer, id uuid.UUID) (*projectgroupdom.Group, error) {
	return s.repo.Find(ctx, viewer, id)
}

// Create stores a new, empty group. Two groups may have the same name: telling
// the caller that a name is taken would show them a group they may not see.
func (s *Service) Create(ctx context.Context, name string, by *uuid.UUID) (*projectgroupdom.Group, error) {
	name, err := validName(name)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	g := &projectgroupdom.Group{ID: uuid.New(), Name: name, CreatedBy: by, CreatedAt: now, UpdatedAt: now}
	if err := s.repo.Create(ctx, g); err != nil {
		return nil, err
	}
	return g, nil
}

// Rename changes the group's name.
func (s *Service) Rename(ctx context.Context, id uuid.UUID, name string) error {
	name, err := validName(name)
	if err != nil {
		return err
	}
	return s.repo.Rename(ctx, id, name)
}

// Delete removes the group; its projects stay, without a group.
func (s *Service) Delete(ctx context.Context, id uuid.UUID) error {
	projects, err := s.repo.Delete(ctx, id)
	if err != nil || len(projects) == 0 {
		return err
	}
	// The group is gone; a request cancelled now must not skip the rest.
	ctx = context.WithoutCancel(ctx)
	ids := make([]uuid.UUID, len(projects))
	for i, p := range projects {
		ids[i] = p.ID
	}
	s.projects.InvalidateProjects(ctx, ids...)
	for _, p := range projects {
		s.activity.Record(ctx, projectsvc.GroupChangedEntry(p.ID, p.Name))
	}
	return nil
}

// ListMembers returns a page of the group's members, by name.
func (s *Service) ListMembers(ctx context.Context, id uuid.UUID, search string, limit int, cursorAfter *string) ([]*projectgroupdom.Member, *string, error) {
	return s.repo.ListMembers(ctx, id, search, limit, cursorAfter)
}

// SetMember replaces the roles an account holds in the group, and with them its
// access to every project of the group.
func (s *Service) SetMember(ctx context.Context, in projectgroupdom.SetMemberInput) (m *projectgroupdom.Member, err error) {
	err = s.access.Change(ctx, in.AccountID, func() error {
		m, err = s.repo.SetMember(ctx, in)
		return err
	})
	return m, err
}

func validName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n == 0 || n > projectgroupdom.MaxNameLength {
		return "", projectgroupdom.ErrNameInvalid
	}
	return name, nil
}
