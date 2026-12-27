package cache

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func quotaStore(t *testing.T) (*Store, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return NewStore(client, "t:"), mr
}

func TestStore_SetWithinQuota(t *testing.T) {
	ctx := context.Background()
	s, mr := quotaStore(t)

	set := func(group, member, val string, maxKeys int, maxBytes int64) bool {
		t.Helper()
		ok, err := s.SetWithinQuota(ctx, group, member, val, time.Minute, maxKeys, maxBytes)
		if err != nil {
			t.Fatalf("SetWithinQuota(%s%s): %v", group, member, err)
		}
		return ok
	}
	get := func(key string) (string, bool) {
		t.Helper()
		var v string
		hit, err := s.Get(ctx, key, &v)
		if err != nil {
			t.Fatalf("Get(%s): %v", key, err)
		}
		return v, hit
	}

	if !set("g:", "a", "1", 2, 0) || !set("g:", "b", "2", 2, 0) {
		t.Fatal("writes within the key quota refused")
	}
	if set("g:", "c", "3", 2, 0) {
		t.Fatal("a third key was taken over a quota of 2")
	}
	if !set("g:", "a", "again", 2, 0) {
		t.Fatal("replacing a key at the key quota refused")
	}
	if !set("other:", "c", "3", 2, 0) {
		t.Fatal("one group's quota must not count another's entries")
	}
	if v, _ := get("g:a"); v != "again" {
		t.Fatalf("g:a = %q", v)
	}

	// Over the byte quota: refused, and the older value is not left to be read.
	if set("g:", "a", strings.Repeat("x", 100), 0, 50) {
		t.Fatal("a value over the byte quota was stored")
	}
	if _, hit := get("g:a"); hit {
		t.Fatal("the older value survived a refused write")
	}

	// Deleting frees the slot.
	if err := s.DeleteWithinQuota(ctx, "g:", "b"); err != nil {
		t.Fatalf("DeleteWithinQuota: %v", err)
	}
	if _, hit := get("g:b"); hit {
		t.Fatal("g:b still there after delete")
	}
	if !set("g:", "c", "3", 1, 0) {
		t.Fatal("the slot of a deleted entry was not freed")
	}

	// The index leaves with its entries rather than staying for ever.
	mr.FastForward(2 * time.Minute)
	if keys := mr.Keys(); len(keys) != 0 {
		t.Fatalf("keys left after every entry expired: %v", keys)
	}
}

func TestStore_SetWithinQuota_ExpiredEntriesLeaveTheQuota(t *testing.T) {
	ctx := context.Background()
	s, _ := quotaStore(t)

	if ok, err := s.SetWithinQuota(ctx, "g:", "short", "v", time.Millisecond, 2, 0); err != nil || !ok {
		t.Fatalf("set: %v %v", ok, err)
	}
	// A longer-lived entry keeps the index itself alive.
	if ok, err := s.SetWithinQuota(ctx, "g:", "long", "v", time.Hour, 2, 0); err != nil || !ok {
		t.Fatalf("set: %v %v", ok, err)
	}
	time.Sleep(5 * time.Millisecond)
	if ok, err := s.SetWithinQuota(ctx, "g:", "new", "v", time.Hour, 2, 0); err != nil || !ok {
		t.Fatalf("an expired entry still counted against the quota: %v %v", ok, err)
	}
}
