package attachmentsvc

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

type avatarPresignStore struct {
	*fakeStore
	calls int
	err   error
}

func (s *avatarPresignStore) PresignGetObject(_ context.Context, bucket, key string, _ time.Duration, _ string) (string, error) {
	s.calls++
	if s.err != nil {
		return "", s.err
	}
	return fmt.Sprintf("https://storage.test/%s/%s?signature=%d", bucket, key, s.calls), nil
}

func TestResolveAvatarURL_CachesSignedURLUntilRefreshWindow(t *testing.T) {
	clock := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	store := &avatarPresignStore{fakeStore: &fakeStore{}}
	svc := New(&fakeRepo{}, fakeTaskChecker{}, fakeDocChecker{}, store, "paca")
	svc.now = func() time.Time { return clock }

	key := "avatars/users/u1/full.png"
	first, err := svc.ResolveAvatarURL(context.Background(), &key)
	if err != nil {
		t.Fatalf("ResolveAvatarURL: %v", err)
	}
	second, err := svc.ResolveAvatarURL(context.Background(), &key)
	if err != nil {
		t.Fatalf("ResolveAvatarURL second call: %v", err)
	}
	if first == nil || second == nil || *first != *second {
		t.Fatalf("expected cached URL, got %v and %v", first, second)
	}
	if store.calls != 1 {
		t.Fatalf("PresignGetObject calls = %d, want 1", store.calls)
	}

	clock = clock.Add(avatarURLRefreshAfter - time.Minute)
	stillCached, err := svc.ResolveAvatarURL(context.Background(), &key)
	if err != nil {
		t.Fatalf("ResolveAvatarURL before refresh: %v", err)
	}
	if stillCached == nil || *stillCached != *first || store.calls != 1 {
		t.Fatalf("expected cached URL before refresh window, calls = %d", store.calls)
	}

	clock = clock.Add(2 * time.Minute)
	refreshed, err := svc.ResolveAvatarURL(context.Background(), &key)
	if err != nil {
		t.Fatalf("ResolveAvatarURL after refresh window: %v", err)
	}
	if refreshed == nil || *refreshed == *first {
		t.Fatalf("expected a newly presigned URL after refresh window, got %v", refreshed)
	}
	if store.calls != 2 {
		t.Fatalf("PresignGetObject calls = %d, want 2", store.calls)
	}
}

func TestResolveAvatarURL_HandlesEmptyKeysSeparateKeysAndErrors(t *testing.T) {
	clock := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	store := &avatarPresignStore{fakeStore: &fakeStore{}}
	svc := New(&fakeRepo{}, fakeTaskChecker{}, fakeDocChecker{}, store, "paca")
	svc.now = func() time.Time { return clock }

	empty := ""
	if got, err := svc.ResolveAvatarURL(context.Background(), &empty); err != nil || got != nil {
		t.Fatalf("empty key = %v, %v; want nil, nil", got, err)
	}
	if got, err := svc.ResolveAvatarURL(context.Background(), nil); err != nil || got != nil {
		t.Fatalf("nil key = %v, %v; want nil, nil", got, err)
	}

	keyA := "avatars/users/u1/full.png"
	keyB := "avatars/users/u1/thumb.png"
	a, err := svc.ResolveAvatarURL(context.Background(), &keyA)
	if err != nil {
		t.Fatalf("ResolveAvatarURL keyA: %v", err)
	}
	b, err := svc.ResolveAvatarURL(context.Background(), &keyB)
	if err != nil {
		t.Fatalf("ResolveAvatarURL keyB: %v", err)
	}
	if a == nil || b == nil || *a == *b || store.calls != 2 {
		t.Fatalf("distinct keys should presign separately: a=%v b=%v calls=%d", a, b, store.calls)
	}

	store.err = errors.New("storage down")
	keyC := "avatars/projects/p1/full.png"
	if _, err := svc.ResolveAvatarURL(context.Background(), &keyC); err == nil {
		t.Fatal("expected presign error")
	}
	store.err = nil
	if got, err := svc.ResolveAvatarURL(context.Background(), &keyC); err != nil || got == nil {
		t.Fatalf("failed presign should not be cached: got %v, err %v", got, err)
	}
}
