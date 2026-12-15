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

func TestResolveAvatarURL_PresignsEveryCallWithoutServerCache(t *testing.T) {
	store := &avatarPresignStore{fakeStore: &fakeStore{}}
	svc := New(&fakeRepo{}, fakeTaskChecker{}, fakeDocChecker{}, store, "paca")

	empty := ""
	if got, err := svc.ResolveAvatarURL(context.Background(), &empty); err != nil || got != nil {
		t.Fatalf("empty key = %v, %v; want nil, nil", got, err)
	}
	if got, err := svc.ResolveAvatarURL(context.Background(), nil); err != nil || got != nil {
		t.Fatalf("nil key = %v, %v; want nil, nil", got, err)
	}
	if store.calls != 0 {
		t.Fatalf("nil/empty keys should not presign, calls = %d", store.calls)
	}

	key := "avatars/users/u1/full.png"
	first, err := svc.ResolveAvatarURL(context.Background(), &key)
	if err != nil {
		t.Fatalf("ResolveAvatarURL: %v", err)
	}
	second, err := svc.ResolveAvatarURL(context.Background(), &key)
	if err != nil {
		t.Fatalf("ResolveAvatarURL second call: %v", err)
	}
	if first == nil || second == nil || *first == *second {
		t.Fatalf("expected fresh presigned URL per call, got %v and %v", first, second)
	}
	if store.calls != 2 {
		t.Fatalf("PresignGetObject calls = %d, want 2", store.calls)
	}

	store.err = errors.New("storage down")
	if _, err := svc.ResolveAvatarURL(context.Background(), &key); err == nil {
		t.Fatal("expected presign error")
	}
}
