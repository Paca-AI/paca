package attachmentsvc

import (
	"context"
	"fmt"
	"time"
)

const (
	// avatarURLRefreshAfter is shorter than avatarURLTTL so a cached URL is
	// still valid when a fresh one is minted for the next response.
	avatarURLRefreshAfter    = 45 * time.Minute
	maxAvatarURLCacheEntries = 1024
)

type cachedAvatarURL struct {
	url       string
	expiresAt time.Time
}

// ResolveAvatarURL returns a presigned GET URL for key, or nil if key is nil
// or empty (no avatar set). URL signing is cached per bucket/key so repeated
// API responses return the same URL until shortly before its signature
// expires; an upload creates a new key and therefore a new cache entry.
func (s *Service) ResolveAvatarURL(ctx context.Context, key *string) (*string, error) {
	if key == nil || *key == "" {
		return nil, nil
	}
	now := s.nowTime()
	cacheKey := s.bucket + "\x00" + *key

	s.avatarCacheMu.Lock()
	defer s.avatarCacheMu.Unlock()
	if s.avatarURLCache == nil {
		s.avatarURLCache = make(map[string]cachedAvatarURL)
	}
	if cached, ok := s.avatarURLCache[cacheKey]; ok && now.Before(cached.expiresAt) {
		url := cached.url
		return &url, nil
	}

	url, err := s.store.PresignGetObject(ctx, s.bucket, *key, avatarURLTTL, "")
	if err != nil {
		return nil, fmt.Errorf("attachment svc: presign avatar url: %w", err)
	}

	if len(s.avatarURLCache) >= maxAvatarURLCacheEntries {
		for entryKey, entry := range s.avatarURLCache {
			if !now.Before(entry.expiresAt) {
				delete(s.avatarURLCache, entryKey)
			}
		}
		if len(s.avatarURLCache) >= maxAvatarURLCacheEntries {
			for entryKey := range s.avatarURLCache {
				delete(s.avatarURLCache, entryKey)
				break
			}
		}
	}
	s.avatarURLCache[cacheKey] = cachedAvatarURL{
		url:       url,
		expiresAt: now.Add(avatarURLRefreshAfter),
	}
	return &url, nil
}

func (s *Service) nowTime() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}
