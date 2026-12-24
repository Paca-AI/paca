package postgres

import (
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"

	projectdom "github.com/Paca-AI/api/internal/domain/project"
)

func TestProjectShortlist_PG(t *testing.T) {
	f := newProjectGroupFx(t)
	repo := NewProjectShortlistRepository(f.db)
	ctx := t.Context()
	me, someone := f.user(false), f.user(false)

	names := []string{"a", "b", "c", "d", "e", "f"}
	ids := map[string]uuid.UUID{}
	for _, name := range names {
		ids[name] = f.projectIn(name, nil)
		f.member(ids[name], me, false)
	}
	open := func(name string) {
		t.Helper()
		if err := repo.RecordOpened(ctx, me, ids[name]); err != nil {
			t.Fatal(err)
		}
	}
	star := func(name string, starred bool) {
		t.Helper()
		if err := repo.SetStarred(ctx, me, ids[name], starred); err != nil {
			t.Fatal(err)
		}
	}
	check := func(what string, account uuid.UUID, all bool, wantStarred, wantRecent []string) {
		t.Helper()
		starred, recent, err := repo.List(ctx, account, all)
		if err != nil {
			t.Fatal(err)
		}
		name := func(ps []*projectdom.Project) []string {
			out := []string{}
			for _, p := range ps {
				out = append(out, p.Name)
			}
			return out
		}
		if s, r := name(starred), name(recent); !slices.Equal(s, wantStarred) || !slices.Equal(r, wantRecent) {
			t.Errorf("%s: starred %v, recent %v; want %v, %v", what, s, r, wantStarred, wantRecent)
		}
	}

	for _, name := range names {
		open(name)
	}
	check("the last three", me, false, []string{}, []string{"f", "e", "d"})
	open("a")
	star("f", true)
	star("b", true)
	star("b", true)
	check("a starred project is not repeated", me, false, []string{"b", "f"}, []string{"a", "e", "d"})
	star("f", false)
	check("unstarred, and recent again", me, false, []string{"b"}, []string{"a", "f", "e"})
	check("someone else", someone, true, []string{}, []string{})

	pgExec(t, f.db, `UPDATE project_members SET deleted_at = NOW() WHERE account_id = $1 AND project_id IN ($2, $3)`, me, ids["b"], ids["a"])
	check("projects one was removed from", me, false, []string{}, []string{"f", "e", "d"})
	check("still seen with projects:read everywhere", me, true, []string{"b"}, []string{"a", "f", "e"})

	pgExec(t, f.db, `UPDATE projects SET deleted_at = NOW() WHERE id IN ($1, $2)`, ids["b"], ids["f"])
	check("deleted projects", me, true, []string{}, []string{"a", "e", "d"})
	for _, id := range []uuid.UUID{ids["b"], uuid.New()} {
		if err := repo.SetStarred(ctx, me, id, true); !errors.Is(err, projectdom.ErrNotFound) {
			t.Errorf("star: %v", err)
		}
		if err := repo.RecordOpened(ctx, me, id); !errors.Is(err, projectdom.ErrNotFound) {
			t.Errorf("open: %v", err)
		}
	}
}
