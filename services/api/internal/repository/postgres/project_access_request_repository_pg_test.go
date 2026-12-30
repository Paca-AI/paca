package postgres

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	notificationdom "github.com/Paca-AI/api/internal/domain/notification"
)

func TestProjectAccessRequests_PG(t *testing.T) {
	f := newProjectGroupFx(t)
	repo := NewProjectAccessRequestRepository(f.db)
	ctx := t.Context()
	project, other := f.projectIn("Secret", nil), f.projectIn("Other", nil)
	ann, bob, member := f.user(false), f.user(false), f.user(false)
	f.member(project, member, false)

	create := func(what string, project, account uuid.UUID, want bool) {
		t.Helper()
		if got, err := repo.Create(ctx, project, account, "let me in"); err != nil || got != want {
			t.Errorf("%s: created = %v, %v; want %v", what, got, err, want)
		}
	}
	list := func(what string, want ...uuid.UUID) {
		t.Helper()
		requests, err := repo.List(ctx, project)
		if err != nil {
			t.Fatal(err)
		}
		got := []uuid.UUID{}
		for _, q := range requests {
			got = append(got, q.AccountID)
			if q.Message != "let me in" || q.Username == "" || q.CreatedAt.IsZero() {
				t.Errorf("%s: incomplete request %+v", what, q)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", what, got, want)
		}
	}

	create("first", project, ann, true)
	create("second person", project, bob, true)
	create("asked already", project, ann, false)
	create("a member", project, member, false)
	create("no such project", uuid.New(), ann, false)
	create("not a person", project, uuid.New(), false)
	create("another project", other, ann, true)
	pgExec(t, f.db, `UPDATE project_access_requests SET created_at = NOW() - INTERVAL '1 hour' WHERE account_id = $1`, bob)
	list("oldest first", bob, ann)

	// Somebody who got in without the request being settled is not listed.
	f.member(project, bob, false)
	list("without members", ann)
	pgExec(t, f.db, `UPDATE project_members SET deleted_at = NOW() WHERE account_id = $1`, bob)
	list("removed again", bob, ann)
	pgExec(t, f.db, `UPDATE accounts SET deleted_at = NOW() WHERE id = $1`, bob)
	list("without deleted accounts", ann)

	for _, want := range []bool{true, false} {
		if got, err := repo.Delete(ctx, project, ann); err != nil || got != want {
			t.Errorf("delete = %v, %v; want %v", got, err, want)
		}
	}
	list("after deleting")
	create("again after a decision", project, ann, true)

	pgExec(t, f.db, `UPDATE projects SET deleted_at = NOW() WHERE id = $1`, project)
	create("deleted project", project, f.user(false), false)
}

// The actor of these notifications is named by account, as they need not be a
// member. Somebody who was turned down gets neither an actor nor the project's
// name.
func TestAccessNotifications_PG(t *testing.T) {
	f := newProjectGroupFx(t)
	repo := NewNotificationRepository(f.db)
	project := f.projectIn("Secret", nil)
	recipient, actor := f.user(false), f.user(false)
	pgExec(t, f.db, `UPDATE accounts SET name = 'Ann Actor' WHERE id = $1`, actor)

	for typ, want := range map[notificationdom.NotificationType]struct {
		actor                *uuid.UUID
		actorName, actorKind string
		project              string
	}{
		notificationdom.NotificationTypeAccessRequested: {&actor, "Ann Actor", "human", "Secret"},
		notificationdom.NotificationTypeAccessApproved:  {&actor, "Ann Actor", "human", "Secret"},
		notificationdom.NotificationTypeAccessDeclined:  {},
	} {
		pgExec(t, f.db, `DELETE FROM notifications`)
		if err := repo.Create(t.Context(), &notificationdom.Notification{
			ID: uuid.New(), RecipientAccountID: recipient, ActorAccountID: want.actor, Type: typ, ProjectID: project, CreatedAt: time.Now(),
		}); err != nil {
			t.Fatal(typ, err)
		}
		items, _, err := repo.ListForUser(t.Context(), recipient, 10, nil)
		if err != nil || len(items) != 1 {
			t.Fatalf("%s: %d items, %v", typ, len(items), err)
		}
		if n := items[0]; n.ActorFullName != want.actorName || (n.ActorUsername == "") != (want.actor == nil) || n.ActorMemberType != want.actorKind || n.ProjectName != want.project || n.ProjectID != project {
			t.Errorf("%s: %+v", typ, n)
		}
		pending, err := repo.LeaseDue(t.Context(), notificationdom.DeliveryChannelRealtime, time.Now().Add(time.Hour), 10, time.Minute)
		if err != nil || len(pending) != 1 {
			t.Fatalf("%s: %d deliveries, %v", typ, len(pending), err)
		}
		if n := pending[0].Notification; n.ActorFullName != want.actorName || n.ProjectName != want.project {
			t.Errorf("%s delivery: %+v", typ, n)
		}
	}
}
