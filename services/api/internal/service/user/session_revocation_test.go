package usersvc_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	userdom "github.com/Paca-AI/api/internal/domain/user"
	usersvc "github.com/Paca-AI/api/internal/service/user"
)

type stubSessionRevoker struct {
	revoked []uuid.UUID
	err     error
}

func (r *stubSessionRevoker) RevokeAllSessions(_ context.Context, id uuid.UUID) error {
	r.revoked = append(r.revoked, id)
	return r.err
}

// Every path that takes a password or an account away must end its sessions,
// and a new password must void the password-set links issued before it.
func TestPasswordChangeAndDeletionRevokeSessions(t *testing.T) {
	hash, err := bcrypt.GenerateFromPassword([]byte("oldpassword"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("bcrypt: %v", err)
	}
	id := uuid.New()

	for name, tc := range map[string]struct {
		mustChange  bool
		act         func(*usersvc.Service) error
		voidsTokens bool
	}{
		"change": {voidsTokens: true, act: func(s *usersvc.Service) error {
			return s.ChangeMyPassword(context.Background(), id, "oldpassword", "newpassword123")
		}},
		"admin reset": {voidsTokens: true, act: func(s *usersvc.Service) error {
			return s.ResetPassword(context.Background(), id, "newpassword123")
		}},
		"set with token": {mustChange: true, voidsTokens: true, act: func(s *usersvc.Service) error {
			return s.SetPasswordWithToken(context.Background(), "token", "newpassword123")
		}},
		"delete": {act: func(s *usersvc.Service) error {
			return s.Delete(context.Background(), id)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			sessions := &stubSessionRevoker{}
			tokens := &stubTokenRepo{findActiveByTokenHash: func(context.Context, string) (*userdom.PasswordSetToken, error) {
				return &userdom.PasswordSetToken{ID: uuid.New(), UserID: id}, nil
			}}
			svc := usersvc.New(&stubRepo{findByID: func(context.Context, uuid.UUID) (*userdom.User, error) {
				return &userdom.User{ID: id, PasswordHash: string(hash), MustChangePassword: tc.mustChange}, nil
			}}).WithSessionRevoker(sessions).WithPasswordSetTokenRepo(tokens)

			if err := tc.act(svc); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !slices.Equal(sessions.revoked, []uuid.UUID{id}) {
				t.Errorf("revoked sessions of %v, want %v", sessions.revoked, id)
			}
			if got := slices.Contains(tokens.invalidated, id); got != tc.voidsTokens {
				t.Errorf("password-set links voided = %v, want %v", got, tc.voidsTokens)
			}
		})
	}
}

func TestChangeMyPassword_ReportsFailedRevocation(t *testing.T) {
	hash, err := bcrypt.GenerateFromPassword([]byte("oldpassword"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("bcrypt: %v", err)
	}
	down := errors.New("valkey down")
	svc := usersvc.New(&stubRepo{findByID: func(context.Context, uuid.UUID) (*userdom.User, error) {
		return &userdom.User{ID: uuid.New(), PasswordHash: string(hash)}, nil
	}}).WithSessionRevoker(&stubSessionRevoker{err: down})

	err = svc.ChangeMyPassword(context.Background(), uuid.New(), "oldpassword", "newpassword123")
	if !errors.Is(err, down) {
		t.Fatalf("error = %v, want the revocation failure", err)
	}
}
