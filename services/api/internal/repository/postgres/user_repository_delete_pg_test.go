package postgres

import (
	"errors"
	"testing"

	"github.com/google/uuid"

	roledom "github.com/Paca-AI/api/internal/domain/role"
	userdom "github.com/Paca-AI/api/internal/domain/user"
)

func accountDeleted(t *testing.T, f *iamFx, id uuid.UUID) bool {
	t.Helper()
	var deleted bool
	if err := f.db.Get(&deleted, `SELECT deleted_at IS NOT NULL FROM accounts WHERE id = $1`, id); err != nil {
		t.Fatalf("read account: %v", err)
	}
	return deleted
}

func TestUserRepository_DeleteOnlyUsers(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newIAMFx(t, db)
	repo := NewUserRepository(db)

	for kind, id := range map[string]uuid.UUID{
		"agent":           fx.agent(nil, false),
		"service_account": fx.serviceAccount(false),
		"unknown":         uuid.New(),
		"deleted user":    fx.user(true),
	} {
		if err := repo.Delete(t.Context(), id); !errors.Is(err, userdom.ErrNotFound) {
			t.Errorf("%s: got %v, want ErrNotFound", kind, err)
		}
		if kind == "agent" || kind == "service_account" {
			if accountDeleted(t, fx, id) {
				t.Errorf("%s must survive a user deletion", kind)
			}
		}
	}
}

func TestUserRepository_DeleteKeepsAFullAccessUser(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newIAMFx(t, db)
	repo := NewUserRepository(db)

	star := fx.role(rolePolicyStar)
	admin1, admin2 := fx.user(false), fx.user(false)
	fx.attach(star, admin1, nil)
	// Neither can sign in and administer: a service account, and the seeded
	// bot user (password hash "!").
	fx.attach(star, fx.serviceAccount(false), nil)
	bot := fx.user(false)
	pgExec(t, db, `UPDATE users SET password_hash = '!' WHERE id = $1`, bot)
	fx.attach(star, bot, nil)

	if err := repo.Delete(t.Context(), admin1); !errors.Is(err, roledom.ErrLastWildcard) {
		t.Fatalf("deleting the last full-access user: got %v, want ErrLastWildcard", err)
	}
	if accountDeleted(t, fx, admin1) {
		t.Fatal("a refused deletion must roll back")
	}
	if err := repo.Delete(t.Context(), fx.user(false)); err != nil {
		t.Fatalf("deleting a user without full access: %v", err)
	}
	fx.attach(star, admin2, nil)
	if err := repo.Delete(t.Context(), admin1); err != nil {
		t.Fatalf("a second holder remains: %v", err)
	}
	if err := repo.Delete(t.Context(), admin2); !errors.Is(err, roledom.ErrLastWildcard) {
		t.Fatalf("admin2 is now the last one: got %v", err)
	}
}

// Two admins deleting each other at once must not both succeed.
func TestUserRepository_DeleteFullAccessUsersConcurrently(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newIAMFx(t, db)
	repo := NewUserRepository(db)
	star := fx.role(rolePolicyStar)

	for range 10 {
		a, b := fx.user(false), fx.user(false)
		fx.attach(star, a, nil)
		fx.attach(star, b, nil)
		errs := make(chan error, 2)
		for _, id := range []uuid.UUID{a, b} {
			go func() { errs <- repo.Delete(t.Context(), id) }()
		}
		for range 2 {
			if err := <-errs; err != nil && !errors.Is(err, roledom.ErrLastWildcard) {
				t.Fatal(err)
			}
		}
		if accountDeleted(t, fx, a) && accountDeleted(t, fx, b) {
			t.Fatal("both full-access users were deleted")
		}
		// Leave no holder behind for the next round.
		pgExec(t, db, `DELETE FROM role_attachments WHERE account_id IN ($1, $2)`, a, b)
	}
}
