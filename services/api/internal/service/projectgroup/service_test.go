package projectgroupsvc

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	projectgroupdom "github.com/Paca-AI/api/internal/domain/projectgroup"
	activitysvc "github.com/Paca-AI/api/internal/service/activity"
	projectsvc "github.com/Paca-AI/api/internal/service/project"
)

// fakeRepo records names and answers Delete; methods the tests do not reach
// are nil.
type fakeRepo struct {
	projectgroupdom.Repository
	names     []string
	projects  []projectgroupdom.Project
	deleteErr error
}

func (f *fakeRepo) Create(_ context.Context, g *projectgroupdom.Group) error {
	f.names = append(f.names, g.Name)
	return nil
}

func (f *fakeRepo) Rename(_ context.Context, _ uuid.UUID, name string) error {
	f.names = append(f.names, name)
	return nil
}

func (f *fakeRepo) Delete(context.Context, uuid.UUID) ([]projectgroupdom.Project, error) {
	return f.projects, f.deleteErr
}

// followUp records what is done after a delete, and under which context.
type followUp struct {
	dropped []uuid.UUID
	entries []activitysvc.Entry
	ctxErr  error
}

func (f *followUp) InvalidateProjects(ctx context.Context, ids ...uuid.UUID) {
	f.dropped, f.ctxErr = append(f.dropped, ids...), errors.Join(f.ctxErr, ctx.Err())
}

func (f *followUp) Record(ctx context.Context, e activitysvc.Entry) {
	f.entries, f.ctxErr = append(f.entries, e), errors.Join(f.ctxErr, ctx.Err())
}

func TestNames(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"  Clients ", "Clients"},
		{strings.Repeat("é", projectgroupdom.MaxNameLength), strings.Repeat("é", projectgroupdom.MaxNameLength)},
		{"", ""},
		{" \t ", ""},
		{strings.Repeat("a", projectgroupdom.MaxNameLength+1), ""},
	} {
		repo := &fakeRepo{}
		svc := New(repo, nil, nil, nil)
		_, createErr := svc.Create(t.Context(), tc.in, nil)
		renameErr := svc.Rename(t.Context(), uuid.New(), tc.in)
		if tc.want == "" {
			if !errors.Is(createErr, projectgroupdom.ErrNameInvalid) || !errors.Is(renameErr, projectgroupdom.ErrNameInvalid) || len(repo.names) != 0 {
				t.Errorf("%q: %v, %v, stored %q", tc.in, createErr, renameErr, repo.names)
			}
			continue
		}
		if createErr != nil || renameErr != nil || !slices.Equal(repo.names, []string{tc.want, tc.want}) {
			t.Errorf("%q: %v, %v, stored %q", tc.in, createErr, renameErr, repo.names)
		}
	}
}

// Every project of a deleted group changed, as if it had been moved out: it
// leaves the cache and gets the entry a move gets. A client that is gone by then
// does not stop that.
func TestDelete_FollowsUpOnTheProjects(t *testing.T) {
	a, b := projectgroupdom.Project{ID: uuid.New(), Name: "A"}, projectgroupdom.Project{ID: uuid.New(), Name: "B"}
	repo, after := &fakeRepo{projects: []projectgroupdom.Project{a, b}}, &followUp{}
	svc := New(repo, after, after, nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := svc.Delete(ctx, uuid.New()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(after.dropped, []uuid.UUID{a.ID, b.ID}) || after.ctxErr != nil {
		t.Errorf("dropped %v, %v", after.dropped, after.ctxErr)
	}
	want := []activitysvc.Entry{projectsvc.GroupChangedEntry(a.ID, "A"), projectsvc.GroupChangedEntry(b.ID, "B")}
	if !reflect.DeepEqual(after.entries, want) {
		t.Errorf("entries = %+v, want %+v", after.entries, want)
	}

	*after = followUp{}
	repo.projects, repo.deleteErr = nil, projectgroupdom.ErrNotFound
	if err := svc.Delete(t.Context(), uuid.New()); !errors.Is(err, projectgroupdom.ErrNotFound) || len(after.dropped)+len(after.entries) != 0 {
		t.Errorf("unknown group: %v, %+v", err, after)
	}
}
