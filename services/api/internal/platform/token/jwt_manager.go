// Package jwttoken signs and verifies HS256 JWTs using golang-jwt/jwt.
package jwttoken

import (
	"context"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	domainauth "github.com/Paca-AI/api/internal/domain/auth"
)

// Manager handles JWT creation and verification.
type Manager struct {
	secret     []byte
	accessTTL  time.Duration
	refreshTTL time.Duration
	revoked    RevocationCheck
	lastWarn   atomic.Int64 // unix seconds of the last lookup-failure log
}

// RevocationCheck reports whether a user's session family has been revoked.
type RevocationCheck func(ctx context.Context, userID, familyID string) (bool, error)

// WithRevocationCheck installs the lookup IsRevoked consults. Without one no
// family is ever considered revoked.
func (m *Manager) WithRevocationCheck(check RevocationCheck) *Manager {
	m.revoked = check
	return m
}

// IsRevoked reports whether the session family a token belongs to has been
// signed out. A signed access token is otherwise valid until it expires, so
// this is what makes "sign out that device" take effect at once.
//
// A failing lookup counts as not revoked: a cache outage must not sign every
// user out, and the refresh path (which does fail closed) still ends the
// session within one access-token lifetime.
func (m *Manager) IsRevoked(ctx context.Context, userID, familyID string) bool {
	if m.revoked == nil || familyID == "" {
		return false
	}
	revoked, err := m.revoked(ctx, userID, familyID)
	if err != nil {
		// During an outage every request fails; log at most once a minute.
		now := time.Now().Unix()
		if last := m.lastWarn.Load(); now-last >= 60 && m.lastWarn.CompareAndSwap(last, now) {
			slog.Warn("session revocation lookup failed", "error", err)
		}
		return false
	}
	return revoked
}

// New returns a Manager configured with the given secret and token lifetimes.
func New(secret string, accessTTL, refreshTTL time.Duration) *Manager {
	return &Manager{
		secret:     []byte(secret),
		accessTTL:  accessTTL,
		refreshTTL: refreshTTL,
	}
}

// IssueAccess creates a signed access token for the given claims subject.
func (m *Manager) IssueAccess(sub, username, role, familyID string, mustChangePassword bool) (string, error) {
	return m.sign(sub, username, role, familyID, m.accessTTL, "access", false, mustChangePassword, "")
}

// IssueRefresh creates a signed refresh token with the Manager's default TTL.
// The session is treated as persistent (rememberMe=true).
func (m *Manager) IssueRefresh(sub, username, role, familyID string) (string, error) {
	return m.sign(sub, username, role, familyID, m.refreshTTL, "refresh", true, false, "")
}

// IssueRefreshWithTTL creates a signed refresh token with an explicit TTL and
// rememberMe flag. Use this instead of IssueRefresh when the caller needs to
// honour the user's "remember me" preference.
func (m *Manager) IssueRefreshWithTTL(sub, username, role, familyID string, rememberMe bool, ttl time.Duration) (string, error) {
	return m.sign(sub, username, role, familyID, ttl, "refresh", rememberMe, false, "")
}

// IssueAnnotationAccess creates a signed, domainauth.ScopeAnnotation access
// token — same subject/username/role/family/MustChangePassword as
// IssueAccess (permission checks and the fresh-password gate still need
// them), same TTL, only Scope differs.
func (m *Manager) IssueAnnotationAccess(sub, username, role, familyID string, mustChangePassword bool) (string, error) {
	return m.sign(sub, username, role, familyID, m.accessTTL, "access", false, mustChangePassword, domainauth.ScopeAnnotation)
}

// IssueAnnotationRefreshWithTTL is IssueRefreshWithTTL's
// domainauth.ScopeAnnotation counterpart.
func (m *Manager) IssueAnnotationRefreshWithTTL(sub, username, role, familyID string, rememberMe bool, ttl time.Duration) (string, error) {
	return m.sign(sub, username, role, familyID, ttl, "refresh", rememberMe, false, domainauth.ScopeAnnotation)
}

// MFAChallengeKind marks the short-lived token Login hands out once the
// password checked out but a second factor is still owed. It is neither an
// "access" nor a "refresh" token, so every place that authenticates a request
// or rotates a session rejects it; its only use is POST /auth/mfa/verify.
const MFAChallengeKind = "mfa_challenge"

// IssueMFAChallenge creates a signed challenge token for sub that expires
// after ttl. rememberMe carries the user's choice through to the session the
// second step will create.
func (m *Manager) IssueMFAChallenge(sub, username string, rememberMe bool, ttl time.Duration) (string, error) {
	return m.sign(sub, username, "", "", ttl, MFAChallengeKind, rememberMe, false, "")
}

func (m *Manager) sign(sub, username, role, familyID string, ttl time.Duration, kind string, rememberMe bool, mustChangePassword bool, scope string) (string, error) {
	now := time.Now()
	claims := domainauth.Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   sub,
			ID:        uuid.NewString(),
			IssuedAt:  jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(ttl)),
		},
		Username:           username,
		Role:               role,
		Kind:               kind,
		FamilyID:           familyID,
		RememberMe:         rememberMe,
		MustChangePassword: mustChangePassword,
		Scope:              scope,
	}

	t := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := t.SignedString(m.secret)
	if err != nil {
		return "", fmt.Errorf("token: sign: %w", err)
	}
	return signed, nil
}

// Verify parses and validates a token, returning its claims.
func (m *Manager) Verify(tokenStr string) (*domainauth.Claims, error) {
	t, err := jwt.ParseWithClaims(tokenStr, &domainauth.Claims{}, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("token: unexpected signing method: %v", t.Header["alg"])
		}
		return m.secret, nil
	})
	if err != nil {
		return nil, fmt.Errorf("token: verify: %w", err)
	}

	claims, ok := t.Claims.(*domainauth.Claims)
	if !ok || !t.Valid {
		return nil, fmt.Errorf("token: invalid claims")
	}

	return claims, nil
}
