package settingssvc

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	oauthdom "github.com/Paca-AI/api/internal/domain/oauth"
	settingsdom "github.com/Paca-AI/api/internal/domain/settings"
)

// maxOAuthRedirectURIs caps the stored redirect URI allowlist.
const maxOAuthRedirectURIs = 50

// SetOAuthRedirectURIAllowlist replaces the OAuth redirect URI allowlist.
// See CompleteImageUpload's comment on why the mutation runs under WithLock.
func (s *Service) SetOAuthRedirectURIAllowlist(ctx context.Context, allowlist *[]string, updatedBy uuid.UUID) (*settingsdom.WorkspaceSettings, error) {
	normalized, err := normalizeRedirectURIAllowlist(allowlist)
	if err != nil {
		return nil, err
	}

	return s.repo.WithLock(ctx, func(ws *settingsdom.WorkspaceSettings) (*settingsdom.WorkspaceSettings, error) {
		ws.OAuthRedirectURIAllowlist = normalized
		ws.UpdatedAt = time.Now().UTC()
		ws.UpdatedBy = &updatedBy
		return ws, nil
	})
}

// normalizeRedirectURIAllowlist trims and de-duplicates entries, rejecting
// anything that is not an exact non-loopback https URI. A nil list means
// "clear the override" and returns nil; an empty, non-nil list returns an
// empty, non-nil slice (loopback clients only).
func normalizeRedirectURIAllowlist(list *[]string) ([]string, error) {
	if list == nil {
		return nil, nil
	}
	if len(*list) > maxOAuthRedirectURIs {
		return nil, fmt.Errorf("%w: at most %d entries", settingsdom.ErrInvalidRedirectURI, maxOAuthRedirectURIs)
	}
	out := make([]string, 0, len(*list))
	for _, raw := range *list {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if err := oauthdom.ValidateRedirectURIAllowlistEntry(raw); err != nil {
			return nil, fmt.Errorf("%w: %v", settingsdom.ErrInvalidRedirectURI, err)
		}
		if !slices.Contains(out, raw) {
			out = append(out, raw)
		}
	}
	return out, nil
}
