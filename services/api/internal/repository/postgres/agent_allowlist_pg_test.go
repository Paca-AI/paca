package postgres

import (
	"context"
	"testing"

	"github.com/google/uuid"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
)

func TestAgentAllowlist_RoundTripAndFilter(t *testing.T) {
	f := newScopeFx(t)
	ctx := context.Background()
	repo := NewAgentRepository(f.db)
	id := f.fx.agent(nil, false)

	check := func(ids *[]uuid.UUID, wantInP bool) {
		t.Helper()
		if err := repo.SetAllowedProjectIDs(ctx, id, ids); err != nil {
			t.Fatal(err)
		}
		a, err := repo.FindAgentByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if (a.AllowedProjectIDs == nil) != (ids == nil) || a.AllowsProject(f.p) != wantInP {
			t.Fatalf("stored %v, read %v", ids, a.AllowedProjectIDs)
		}
		page, _, err := repo.ListGlobalAgents(ctx, agentdom.AgentFilter{AllowedInProject: &f.p, IDs: []uuid.UUID{id}}, nil, 5)
		if err != nil {
			t.Fatal(err)
		}
		if (len(page) == 1) != wantInP {
			t.Fatalf("filter with %v returned %d agents", ids, len(page))
		}
	}

	check(nil, true)
	check(&[]uuid.UUID{}, false)
	check(&[]uuid.UUID{uuid.New()}, false)
	check(&[]uuid.UUID{uuid.New(), f.p}, true)
}
