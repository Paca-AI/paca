package postgres

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

	auditdom "github.com/Paca-AI/api/internal/domain/audit"
)

func auditEntry(actor *uuid.UUID, resource string, outcome auditdom.Outcome, at time.Time) *auditdom.Entry {
	return &auditdom.Entry{
		OccurredAt: at, ActorAccountID: actor, ActorKind: "user", AuthMethod: "session",
		Action: resource + ":update", Resource: resource, HTTPMethod: "PATCH", Route: "/api/v1/admin/" + resource,
		Status: 200, Outcome: outcome, IP: "10.0.0.1", Request: json.RawMessage(`{"name":"x"}`),
	}
}

func TestAuditLog_ListFiltersAndPages(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newIAMFx(t, db)
	repo := NewAuditRepository(db)
	ctx := context.Background()
	alice, bob := fx.user(false), fx.user(false)
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	// Two entries share a timestamp, so the id tiebreak is exercised.
	seed := []*auditdom.Entry{
		auditEntry(&alice, "roles", auditdom.OutcomeSuccess, base),
		auditEntry(&alice, "users.roles", auditdom.OutcomeDenied, base.Add(time.Minute)),
		auditEntry(&bob, "users", auditdom.OutcomeSuccess, base.Add(time.Minute)),
		auditEntry(&bob, "settings", auditdom.OutcomeFailed, base.Add(2*time.Minute)),
		auditEntry(nil, "usersx", auditdom.OutcomeSuccess, base.Add(3*time.Minute)),
	}
	for i, e := range seed {
		if err := repo.Create(ctx, e); err != nil {
			t.Fatalf("create %d: %v", i, err)
		}
	}

	// Keyset paging walks every row once, newest first.
	seen := map[uuid.UUID]bool{}
	var after *auditdom.Cursor
	var last time.Time
	for pages := 0; ; pages++ {
		if pages > 5 {
			t.Fatal("paging did not terminate")
		}
		page, more, err := repo.List(ctx, auditdom.Filter{}, after, 2)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range page {
			if seen[e.ID] {
				t.Fatalf("row %s returned twice", e.ID)
			}
			if !last.IsZero() && e.OccurredAt.After(last) {
				t.Fatalf("not newest-first")
			}
			seen[e.ID], last = true, e.OccurredAt
		}
		if !more {
			break
		}
		tail := page[len(page)-1]
		after = &auditdom.Cursor{OccurredAt: tail.OccurredAt, ID: tail.ID}
	}
	if len(seen) != len(seed) {
		t.Fatalf("paged over %d rows, want %d", len(seen), len(seed))
	}

	count := func(f auditdom.Filter) int {
		t.Helper()
		got, _, err := repo.List(ctx, f, nil, 50)
		if err != nil {
			t.Fatal(err)
		}
		return len(got)
	}
	if n := count(auditdom.Filter{ActorAccountID: &alice}); n != 2 {
		t.Errorf("actor filter: %d, want 2", n)
	}
	// "users" covers "users.roles" but not the unrelated "usersx".
	if n := count(auditdom.Filter{Resource: "users"}); n != 2 {
		t.Errorf("resource filter: %d, want 2", n)
	}
	// The value is a literal prefix: "%" and "_" are not wildcards.
	if n := count(auditdom.Filter{Resource: "user_"}); n != 0 {
		t.Errorf(`resource "user_" matched %d rows, want 0`, n)
	}
	if n := count(auditdom.Filter{Resource: "%"}); n != 0 {
		t.Errorf(`resource "%%" matched %d rows, want 0`, n)
	}
	if n := count(auditdom.Filter{Outcome: auditdom.OutcomeDenied}); n != 1 {
		t.Errorf("outcome filter: %d, want 1", n)
	}
	from, to := base.Add(time.Minute), base.Add(2*time.Minute)
	if n := count(auditdom.Filter{From: &from, To: &to}); n != 2 {
		t.Errorf("from is inclusive and to exclusive: %d, want 2", n)
	}

	// The actor's name is joined, and survives the account being soft-deleted.
	pgExec(t, db, `UPDATE accounts SET deleted_at = now() WHERE id = $1`, alice)
	got, _, err := repo.List(ctx, auditdom.Filter{ActorAccountID: &alice}, nil, 1)
	if err != nil || len(got) != 1 || got[0].ActorName == "" || string(got[0].Request) == "" {
		t.Fatalf("expected a named entry with its request, got %+v, %v", got, err)
	}
}

func TestAuditLog_IsAppendOnly(t *testing.T) {
	db := newIAMPGTestDB(t)
	repo := NewAuditRepository(db)
	ctx := context.Background()
	if err := repo.Create(ctx, auditEntry(nil, "roles", auditdom.OutcomeSuccess, time.Now())); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`UPDATE audit_log SET outcome = 'failed'`,
		`DELETE FROM audit_log`,
		`TRUNCATE audit_log`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err == nil {
			t.Errorf("%q must be refused", stmt)
		}
	}
	got, _, err := repo.List(ctx, auditdom.Filter{}, nil, 10)
	if err != nil || len(got) != 1 || got[0].Outcome != auditdom.OutcomeSuccess {
		t.Fatalf("the row must be untouched, got %+v, %v", got, err)
	}
}
