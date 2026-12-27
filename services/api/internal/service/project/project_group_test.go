package projectsvc

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	projectdom "github.com/Paca-AI/api/internal/domain/project"
	activitysvc "github.com/Paca-AI/api/internal/service/activity"
)

type recordedEntries []activitysvc.Entry

func (r *recordedEntries) Record(ctx context.Context, e activitysvc.Entry) {
	if ctx.Err() == nil {
		*r = append(*r, e)
	}
}

// hangUpRepo is a repository whose client goes away right after the move, and
// which cannot be read any more either.
type hangUpRepo struct {
	*fakeProjectRepo
	hangUp context.CancelFunc
	moved  *bool
}

func (r hangUpRepo) MoveToGroup(ctx context.Context, id uuid.UUID, groupID *uuid.UUID) (bool, error) {
	defer r.hangUp()
	*r.moved = true
	return r.fakeProjectRepo.MoveToGroup(ctx, id, groupID)
}

func (r hangUpRepo) FindByID(ctx context.Context, id uuid.UUID) (*projectdom.Project, error) {
	if *r.moved {
		return nil, errors.New("no connection")
	}
	return r.fakeProjectRepo.FindByID(ctx, id)
}

func (r hangUpRepo) ListAllMembers(ctx context.Context, id uuid.UUID) ([]*projectdom.ProjectMember, error) {
	if *r.moved {
		return nil, errors.New("no connection")
	}
	return r.fakeProjectRepo.ListAllMembers(ctx, id)
}

func TestMoveToGroup_AlwaysAnnouncesAStoredMove(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	repo := hangUpRepo{newFakeProjectRepo(), cancel, new(bool)}
	project := &projectdom.Project{ID: uuid.New(), Name: "Website"}
	repo.projects[project.ID] = project
	inv, entries, group := &countingInvalidator{}, recordedEntries{}, uuid.New()
	_, err := New(repo, nil, nil).WithActivityRecorder(&entries).WithRoleInvalidator(inv).MoveToGroup(ctx, project.ID, &group)
	if err != nil || len(entries) != 1 || inv.calls != 1 {
		t.Errorf("move: %v, %d entries, %d announcements", err, len(entries), inv.calls)
	}
}

func TestMoveToGroup_RecordsOnlyRealMovesAndNamesNoGroup(t *testing.T) {
	repo := newFakeProjectRepo()
	project := &projectdom.Project{ID: uuid.New(), Name: "Website"}
	repo.projects[project.ID] = project
	var entries recordedEntries
	svc := New(repo, nil, nil).WithActivityRecorder(&entries)

	group := uuid.New()
	got, err := svc.MoveToGroup(t.Context(), project.ID, &group)
	if err != nil || got.ProjectGroupID == nil || *got.ProjectGroupID != group {
		t.Fatalf("move: %+v, %v", got, err)
	}
	if len(entries) != 1 {
		t.Fatalf("entries = %+v, want one", entries)
	}
	e := entries[0]
	payload, _ := e.Payload.(map[string]any)
	changes, _ := payload["changes"].([]string)
	if e.Topic != TopicProjectUpdated || e.ProjectID != project.ID || len(payload) != 2 ||
		payload["name"] != "Website" || len(changes) != 1 || changes[0] != "project_group" {
		t.Errorf("entry = %+v", e)
	}

	if _, err := svc.MoveToGroup(t.Context(), project.ID, &group); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("moving to the same group was recorded: %+v", entries[1:])
	}
	if _, err := svc.MoveToGroup(t.Context(), uuid.New(), &group); !errors.Is(err, projectdom.ErrNotFound) {
		t.Errorf("unknown project: %v", err)
	}
}
