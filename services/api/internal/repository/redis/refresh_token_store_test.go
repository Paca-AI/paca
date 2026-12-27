package redis

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

func TestRefreshTokenStore_RevokeUser(t *testing.T) {
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	store := NewRefreshTokenStore(client)
	ctx := context.Background()

	newFamily := func() string {
		id, err := uuid.NewV7()
		if err != nil {
			t.Fatalf("new id: %v", err)
		}
		return id.String()
	}
	revoked := func(user, family string) bool {
		t.Helper()
		got, err := store.IsFamilyRevoked(ctx, user, family)
		if err != nil {
			t.Fatalf("IsFamilyRevoked: %v", err)
		}
		return got
	}

	before := newFamily()
	// A session signed in before family ids were UUIDv7.
	legacy := uuid.NewString()
	if revoked("alice", before) || revoked("alice", legacy) {
		t.Fatal("nothing is revoked yet")
	}

	time.Sleep(2 * time.Millisecond)
	if err := store.RevokeUser(ctx, "alice", time.Hour); err != nil {
		t.Fatalf("RevokeUser: %v", err)
	}
	time.Sleep(2 * time.Millisecond)

	if !revoked("alice", before) || !revoked("alice", legacy) {
		t.Error("earlier sessions must be revoked")
	}
	if revoked("alice", newFamily()) {
		t.Error("a later sign-in must work")
	}
	if revoked("bob", before) {
		t.Error("another user's sessions must not be affected")
	}
}
