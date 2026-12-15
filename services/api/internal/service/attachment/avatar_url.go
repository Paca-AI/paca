package attachmentsvc

import (
	"context"
	"fmt"
	"time"
)

// avatarURLTTL is how long a presigned avatar GET URL remains valid.
// Generous relative to typical page/query staleTime so a cached page
// never shows a broken image before its next refetch.
const avatarURLTTL = 1 * time.Hour

// ResolveAvatarURL returns a short-lived presigned GET URL for key, or nil if
// key is nil or empty (no avatar set). The frontend keeps one stable URL per
// avatar and swaps it shortly before expiry, so URL signing stays stateless
// on the server and each response can carry a fresh signature.
func (s *Service) ResolveAvatarURL(ctx context.Context, key *string) (*string, error) {
	if key == nil || *key == "" {
		return nil, nil
	}
	url, err := s.store.PresignGetObject(ctx, s.bucket, *key, avatarURLTTL, "")
	if err != nil {
		return nil, fmt.Errorf("attachment svc: presign avatar url: %w", err)
	}
	return &url, nil
}
