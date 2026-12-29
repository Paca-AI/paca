// Package sso implements SSO / OpenID Connect sign-in: admin management of
// identity providers, and the authorization-code flow (with PKCE, state and
// nonce) that turns a provider's verified identity into a Paca session.
package sso

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"golang.org/x/oauth2"
	"golang.org/x/sync/singleflight"

	domainauth "github.com/Paca-AI/api/internal/domain/auth"
	mfadom "github.com/Paca-AI/api/internal/domain/mfa"
	ssodom "github.com/Paca-AI/api/internal/domain/sso"
	userdom "github.com/Paca-AI/api/internal/domain/user"
	"github.com/Paca-AI/api/internal/platform/netguard"
	"github.com/Paca-AI/api/internal/platform/secret"
)

// CallbackPath returns the path of slug's OIDC redirect URI, relative to the
// deployment's public base URL. It is what an admin registers at the
// provider, so it must not change.
func CallbackPath(slug string) string {
	return "/api/v1/auth/sso/" + slug + "/callback"
}

// DefaultRedirect is where a sign-in lands when it carries no (valid)
// in-app redirect.
const DefaultRedirect = "/home"

// discoveryTTL bounds how long a provider's discovery document and signing
// keys are cached before being fetched again.
const discoveryTTL = time.Hour

var slugRe = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,38}[a-z0-9])?$`)

// SessionIssuer starts a Paca session for an authenticated user — see
// authsvc.Service.IssueSession.
type SessionIssuer interface {
	IssueSession(ctx context.Context, u *userdom.User, rememberMe bool) (*domainauth.TokenPair, error)
}

// UserCreator provisions a new account with the default global role — see
// usersvc.Service.Create.
type UserCreator interface {
	Create(ctx context.Context, in userdom.CreateInput) (*userdom.User, error)
}

// IPChecker enforces the login IP allow-lists on a user the identity provider
// has already vouched for. Nil means SSO sign-in is not IP-restricted.
type IPChecker interface {
	CheckIP(ctx context.Context, u *userdom.User, clientIP string) error
}

// WithIPCheck applies the IP allow-lists to SSO sign-in, so they cannot be
// sidestepped by signing in through the identity provider.
func (s *Service) WithIPCheck(c IPChecker) *Service {
	s.ipCheck = c
	return s
}

// PasswordPolicy reports whether an account may use a password at all
// (SSO-only mode). Nil means every account may.
type PasswordPolicy interface {
	CheckPasswordAllowed(ctx context.Context, u *userdom.User) error
}

// WithPasswordPolicy lets SSO sign-in drop a pending "change your password"
// requirement from an account that SSO-only mode keeps off passwords: it
// could never be met, since such an account cannot set a password.
func (s *Service) WithPasswordPolicy(p PasswordPolicy) *Service {
	s.passwords = p
	return s
}

// Service implements provider management and SSO sign-in.
type Service struct {
	repo         ssodom.Repository
	states       ssodom.StateStore
	users        userdom.Repository
	creator      UserCreator
	sessions     SessionIssuer
	ipCheck      IPChecker
	passwords    PasswordPolicy
	encryptor    *secret.Encryptor
	httpClient   *http.Client
	privateHosts *netguard.PrivateHosts
	log          *slog.Logger

	mu        sync.Mutex
	discovery map[uuid.UUID]*cachedProvider
	inflight  singleflight.Group
}

type cachedProvider struct {
	updatedAt time.Time
	fetchedAt time.Time
	provider  *oidc.Provider
}

// New returns an SSO Service.
func New(repo ssodom.Repository, states ssodom.StateStore, users userdom.Repository, creator UserCreator, sessions SessionIssuer, log *slog.Logger) *Service {
	return &Service{
		repo:       repo,
		states:     states,
		users:      users,
		creator:    creator,
		sessions:   sessions,
		httpClient: providerHTTPClient(nil),
		log:        log,
		discovery:  map[uuid.UUID]*cachedProvider{},
	}
}

// WithEncryptor encrypts client secrets at rest. Without one a client secret
// is refused (secret.ErrNotConfigured).
func (s *Service) WithEncryptor(enc *secret.Encryptor) *Service {
	s.encryptor = enc
	return s
}

// providerHTTPClient returns the client used to reach identity providers.
// Issuer URLs are admin-entered and the discovery document chooses the other
// endpoints, so the server fetching them is an SSRF vector: only public
// addresses are dialed, except for the hosts the operator lists (see
// WithPrivateHosts). The check runs on the resolved address of every
// connection, redirects included.
func providerHTTPClient(hosts *netguard.PrivateHosts) *http.Client {
	return netguard.NewOperatorHostsClient(10*time.Second, hosts)
}

// NewPrivateHosts builds the set for WithPrivateHosts from raw entries
// (SSO_PRIVATE_HOSTS) and returns those it refused. A self-hosted provider may
// be addressed by name or IP, and may sit on loopback, a private range or
// CGNAT, so all of these can be listed; link-local (cloud metadata) and
// unspecified addresses stay blocked even then.
func NewPrivateHosts(entries []string) (*netguard.PrivateHosts, []string) {
	return netguard.NewPrivateHosts(entries,
		netguard.WithAllowCGNAT(true), netguard.WithAllowLoopback(true), netguard.WithAllowIPLiterals(true))
}

// WithPrivateHosts lets the providers listed in hosts resolve to non-public
// addresses.
func (s *Service) WithPrivateHosts(hosts *netguard.PrivateHosts) *Service {
	s.privateHosts = hosts
	s.httpClient = providerHTTPClient(hosts)
	return s
}

// WarnUnreachableProviders logs each enabled provider whose issuer host the
// address guard would refuse, so that an operator whose self-hosted provider
// is not listed learns it at startup rather than from a failed sign-in.
func (s *Service) WarnUnreachableProviders(ctx context.Context) {
	ps, err := s.ListEnabledProviders(ctx)
	if err != nil {
		s.log.Warn("sso: could not check provider addresses", "error", err)
		return
	}
	for _, p := range ps {
		u, err := url.Parse(p.IssuerURL)
		if err != nil {
			continue
		}
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, u.Hostname())
		if err != nil || len(ips) == 0 {
			continue
		}
		if !slices.ContainsFunc(ips, func(ip net.IPAddr) bool { return !s.privateHosts.Blocks(u.Hostname(), ip.IP) }) {
			s.log.Warn("sso: sign-in through this provider is blocked because its issuer is not on a public address; "+
				"if it is yours, add the host to SSO_PRIVATE_HOSTS", "provider", p.Slug, "host", u.Hostname())
		}
	}
}

// discoveryError wraps a failed discovery, pointing at the operator setting
// when the address guard is what refused it.
func discoveryError(err error) error {
	if errors.Is(err, netguard.ErrBlockedAddress) {
		return fmt.Errorf("%w: %v (if this is your own identity provider on a private network, "+
			"the operator must add its host to SSO_PRIVATE_HOSTS)", ssodom.ErrDiscoveryFailed, err)
	}
	return fmt.Errorf("%w: %v", ssodom.ErrDiscoveryFailed, err)
}

// WithHTTPClient overrides the client used to reach providers (tests).
func (s *Service) WithHTTPClient(c *http.Client) *Service {
	s.httpClient = c
	return s
}

// ---------------------------------------------------------------------------
// Provider management
// ---------------------------------------------------------------------------

// ListProviders returns every provider, secrets decrypted.
func (s *Service) ListProviders(ctx context.Context) ([]*ssodom.Provider, error) {
	ps, err := s.repo.ListProviders(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range ps {
		if err := s.decryptSecret(p); err != nil {
			return nil, err
		}
	}
	return ps, nil
}

// ListEnabledProviders returns the providers shown on the login page.
func (s *Service) ListEnabledProviders(ctx context.Context) ([]*ssodom.Provider, error) {
	ps, err := s.repo.ListProviders(ctx)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(ps, func(p *ssodom.Provider) bool { return !p.Enabled }), nil
}

// CreateProvider validates in and stores a new provider. An enabled provider
// must pass issuer discovery first, so a typo'd issuer is caught at save time
// rather than on a user's first sign-in.
func (s *Service) CreateProvider(ctx context.Context, in ssodom.ProviderInput) (*ssodom.Provider, error) {
	now := time.Now().UTC()
	p := &ssodom.Provider{ID: uuid.New(), CreatedAt: now, UpdatedAt: now}
	if err := applyInput(p, in); err != nil {
		return nil, err
	}
	if err := s.checkDiscovery(ctx, p); err != nil {
		return nil, err
	}
	stored, err := s.withEncryptedSecret(p)
	if err != nil {
		return nil, err
	}
	if err := s.repo.CreateProvider(ctx, stored); err != nil {
		return nil, err
	}
	return p, nil
}

// UpdateProvider replaces the provider's editable fields. A nil
// in.ClientSecret keeps the stored secret.
func (s *Service) UpdateProvider(ctx context.Context, id uuid.UUID, in ssodom.ProviderInput) (*ssodom.Provider, error) {
	p, err := s.repo.FindProviderByID(ctx, id)
	if err != nil {
		return nil, err
	}
	kept := p.ClientSecret
	if err := s.decryptSecret(p); err != nil {
		return nil, err
	}
	// The client secret goes to the token endpoint the issuer advertises.
	issuer, hadSecret := p.IssuerURL, p.ClientSecret != ""
	if err := applyInput(p, in); err != nil {
		return nil, err
	}
	if hadSecret && in.ClientSecret == nil && p.IssuerURL != issuer {
		return nil, ssodom.ErrSecretReentryRequired
	}
	p.UpdatedAt = time.Now().UTC()
	if err := s.checkDiscovery(ctx, p); err != nil {
		return nil, err
	}
	// A secret that was not sent stays as stored: encrypting it again needs a
	// key, which an instance holding a plaintext one may not have.
	stored := new(*p)
	stored.ClientSecret = kept
	if in.ClientSecret != nil {
		if stored, err = s.withEncryptedSecret(p); err != nil {
			return nil, err
		}
	}
	if err := s.repo.UpdateProvider(ctx, stored); err != nil {
		return nil, err
	}
	s.forget(p.ID)
	return p, nil
}

// DeleteProvider removes the provider and every account link made through
// it. The accounts themselves stay.
func (s *Service) DeleteProvider(ctx context.Context, id uuid.UUID) error {
	if err := s.repo.DeleteProvider(ctx, id); err != nil {
		return err
	}
	s.forget(id)
	return nil
}

func applyInput(p *ssodom.Provider, in ssodom.ProviderInput) error {
	slug := strings.ToLower(strings.TrimSpace(in.Slug))
	if !slugRe.MatchString(slug) {
		return fmt.Errorf("%w: slug must be 1-40 lowercase letters, digits or dashes", ssodom.ErrInvalidProvider)
	}
	name := strings.TrimSpace(in.DisplayName)
	if name == "" || utf8.RuneCountInString(name) > 100 {
		return fmt.Errorf("%w: display name must be 1-100 characters", ssodom.ErrInvalidProvider)
	}
	// The issuer is an opaque identifier compared exactly against the IdP's
	// discovery document (OIDC Discovery 4.3), so a trailing slash is
	// significant (e.g. authentik) and must be stored as entered.
	issuer := strings.TrimSpace(in.IssuerURL)
	u, err := url.Parse(issuer)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return fmt.Errorf("%w: issuer URL must be an absolute http(s) URL", ssodom.ErrInvalidProvider)
	}
	clientID := strings.TrimSpace(in.ClientID)
	if clientID == "" {
		return fmt.Errorf("%w: client ID is required", ssodom.ErrInvalidProvider)
	}

	scopes := normalizeList(in.Scopes, false)
	if len(scopes) == 0 {
		scopes = slices.Clone(ssodom.DefaultScopes)
	}
	if !slices.Contains(scopes, oidc.ScopeOpenID) {
		scopes = append([]string{oidc.ScopeOpenID}, scopes...)
	}
	domains := normalizeList(in.AllowedDomains, true)
	for _, d := range domains {
		if strings.ContainsAny(d, "@/ ") || !strings.Contains(d, ".") {
			return fmt.Errorf("%w: %q is not an email domain", ssodom.ErrInvalidProvider, d)
		}
	}

	groupClaim := strings.TrimSpace(in.GroupClaim)
	groups := normalizeList(in.AllowedGroups, false)
	if in.GroupPolicyEnabled {
		if !validClaimPath(groupClaim) {
			return fmt.Errorf("%w: group claim must be a claim name or a dotted path such as realm_access.roles", ssodom.ErrInvalidProvider)
		}
		if len(groups) == 0 {
			return fmt.Errorf("%w: at least one allowed group is required when the group policy is enabled", ssodom.ErrInvalidProvider)
		}
	}

	p.Slug = slug
	p.DisplayName = name
	p.IssuerURL = issuer
	p.ClientID = clientID
	if in.ClientSecret != nil {
		p.ClientSecret = strings.TrimSpace(*in.ClientSecret)
	}
	p.Scopes = scopes
	p.Enabled = in.Enabled
	p.AutoProvision = in.AutoProvision
	p.LinkByEmail = in.LinkByEmail
	p.AllowedDomains = domains
	p.GroupPolicyEnabled = in.GroupPolicyEnabled
	p.GroupClaim = groupClaim
	p.AllowedGroups = groups
	return nil
}

// normalizeList trims, drops empties and duplicates, and optionally
// lowercases.
func normalizeList(in []string, lower bool) []string {
	out := make([]string, 0, len(in))
	for _, v := range in {
		v = strings.TrimSpace(v)
		if lower {
			v = strings.ToLower(v)
		}
		if v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

func (s *Service) checkDiscovery(ctx context.Context, p *ssodom.Provider) error {
	if !p.Enabled {
		return nil
	}
	if _, err := oidc.NewProvider(oidc.ClientContext(ctx, s.httpClient), p.IssuerURL); err != nil {
		return discoveryError(err)
	}
	return nil
}

func (s *Service) withEncryptedSecret(p *ssodom.Provider) (*ssodom.Provider, error) {
	stored := *p
	enc, err := s.encryptor.Protect(p.ClientSecret)
	if err != nil {
		return nil, fmt.Errorf("sso svc: encrypt client secret: %w", err)
	}
	stored.ClientSecret = enc
	return &stored, nil
}

func (s *Service) decryptSecret(p *ssodom.Provider) error {
	if s.encryptor == nil || p.ClientSecret == "" {
		return nil
	}
	plain, err := s.encryptor.Decrypt(p.ClientSecret)
	if err != nil {
		return fmt.Errorf("sso svc: decrypt client secret of provider %q: %w", p.Slug, err)
	}
	p.ClientSecret = plain
	return nil
}

// ---------------------------------------------------------------------------
// Sign-in flow
// ---------------------------------------------------------------------------

// BeginLogin starts a sign-in through the enabled provider slug. baseURL is
// the deployment's public origin (the redirect URI is built from it). It
// returns the provider URL to send the browser to and the browser-binding
// value the caller must store in a cookie and hand back to CompleteLogin.
func (s *Service) BeginLogin(ctx context.Context, slug, baseURL string, rememberMe bool, redirect string) (authURL, binding string, err error) {
	p, op, err := s.enabledProvider(ctx, slug)
	if err != nil {
		return "", "", err
	}
	state, err1 := randomToken()
	nonce, err2 := randomToken()
	binding, err3 := randomToken()
	if err := errors.Join(err1, err2, err3); err != nil {
		return "", "", err
	}
	verifier := oauth2.GenerateVerifier()

	if err := s.states.Put(ctx, state, &ssodom.AuthAttempt{
		ProviderID:     p.ID,
		Nonce:          nonce,
		CodeVerifier:   verifier,
		BrowserBinding: binding,
		RememberMe:     rememberMe,
		Redirect:       SafeRedirect(redirect),
	}); err != nil {
		return "", "", err
	}

	cfg := oauthConfig(p, op, baseURL)
	return cfg.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)), binding, nil
}

// CompleteLogin finishes a sign-in at the provider's callback: it checks the
// state against this browser, exchanges the code, verifies the ID token,
// resolves the Paca account and starts a session. It returns the session and
// the in-app path to land on.
func (s *Service) CompleteLogin(ctx context.Context, slug, baseURL, code, state, binding, clientIP string) (*domainauth.TokenPair, string, error) {
	if state == "" || binding == "" {
		return nil, "", ssodom.ErrStateInvalid
	}
	attempt, err := s.states.Take(ctx, state)
	if err != nil {
		return nil, "", err
	}
	if attempt == nil || !constantTimeEqual(attempt.BrowserBinding, binding) {
		return nil, "", ssodom.ErrStateInvalid
	}
	p, op, err := s.enabledProvider(ctx, slug)
	if err != nil {
		return nil, "", err
	}
	if p.ID != attempt.ProviderID {
		return nil, "", ssodom.ErrStateInvalid
	}

	octx := oidc.ClientContext(ctx, s.httpClient)
	tok, err := oauthConfig(p, op, baseURL).Exchange(octx, code, oauth2.VerifierOption(attempt.CodeVerifier))
	if err != nil {
		s.log.Warn("sso: code exchange failed", "provider", p.Slug, "error", err)
		return nil, "", ssodom.ErrExchangeFailed
	}
	rawID, _ := tok.Extra("id_token").(string)
	if rawID == "" {
		s.log.Warn("sso: token response has no id_token", "provider", p.Slug)
		return nil, "", ssodom.ErrExchangeFailed
	}
	idTok, err := op.Verifier(&oidc.Config{ClientID: p.ClientID}).Verify(octx, rawID)
	if err != nil {
		s.log.Warn("sso: id token verification failed", "provider", p.Slug, "error", err)
		return nil, "", ssodom.ErrExchangeFailed
	}
	if !constantTimeEqual(idTok.Nonce, attempt.Nonce) {
		s.log.Warn("sso: id token nonce mismatch", "provider", p.Slug)
		return nil, "", ssodom.ErrExchangeFailed
	}

	var c Claims
	if err := idTok.Claims(&c); err != nil {
		return nil, "", ssodom.ErrExchangeFailed
	}
	c.Subject = idTok.Subject
	// Some providers (e.g. those with a small ID token) put email/name only
	// in the userinfo response.
	if c.Email == "" {
		if ui, err := op.UserInfo(octx, oauth2.StaticTokenSource(tok)); err == nil && ui.Subject == c.Subject {
			var uc Claims
			if ui.Claims(&uc) == nil {
				c.merge(uc)
			}
		}
	}

	// Before any account is looked up, linked or created, so the policy
	// applies to returning and first-time users alike.
	if err := s.checkGroupPolicy(p, idTok); err != nil {
		return nil, "", err
	}

	u, err := s.ResolveUser(ctx, p, c)
	if err != nil {
		return nil, "", err
	}
	if s.ipCheck != nil {
		if err := s.ipCheck.CheckIP(ctx, u, clientIP); err != nil {
			return nil, "", err
		}
	}
	if err := s.dropUnmeetablePasswordChange(ctx, u); err != nil {
		return nil, "", err
	}
	pair, err := s.sessions.IssueSession(ctx, u, attempt.RememberMe)
	if err != nil {
		return nil, "", err
	}
	return pair, SafeRedirect(attempt.Redirect), nil
}

// dropUnmeetablePasswordChange clears u's must-change-password flag when
// SSO-only mode keeps u off passwords. Otherwise the session would be stuck on
// a password change the API refuses (for example, an account an admin created
// with a temporary password, then linked by email on its first SSO sign-in).
func (s *Service) dropUnmeetablePasswordChange(ctx context.Context, u *userdom.User) error {
	if !u.MustChangePassword || s.passwords == nil {
		return nil
	}
	err := s.passwords.CheckPasswordAllowed(ctx, u)
	if err == nil {
		return nil
	}
	if !errors.Is(err, mfadom.ErrPasswordLoginDisabled) {
		return err
	}
	u.MustChangePassword = false
	u.UpdatedAt = time.Now()
	if err := s.users.Update(ctx, u); err != nil {
		return fmt.Errorf("sso svc: clear must-change-password: %w", err)
	}
	return nil
}

// enabledProvider loads an enabled provider and its (cached) discovery
// document. A disabled provider reads as not found.
func (s *Service) enabledProvider(ctx context.Context, slug string) (*ssodom.Provider, *oidc.Provider, error) {
	p, err := s.repo.FindProviderBySlug(ctx, slug)
	if err != nil {
		return nil, nil, err
	}
	if !p.Enabled {
		return nil, nil, ssodom.ErrProviderNotFound
	}
	if err := s.decryptSecret(p); err != nil {
		return nil, nil, err
	}
	op, err := s.discover(ctx, p)
	if err != nil {
		return nil, nil, err
	}
	return p, op, nil
}

func (s *Service) discover(ctx context.Context, p *ssodom.Provider) (*oidc.Provider, error) {
	s.mu.Lock()
	c := s.discovery[p.ID]
	s.mu.Unlock()
	if c != nil && c.updatedAt.Equal(p.UpdatedAt) && time.Since(c.fetchedAt) < discoveryTTL {
		return c.provider, nil
	}
	// Concurrent misses for the same provider version share one fetch.
	key := p.ID.String() + "@" + p.UpdatedAt.Format(time.RFC3339Nano)
	v, err, _ := s.inflight.Do(key, func() (any, error) {
		// The discovery context must outlive this request: go-oidc's key
		// set keeps it for fetching rotated signing keys later.
		op, err := oidc.NewProvider(oidc.ClientContext(context.WithoutCancel(ctx), s.httpClient), p.IssuerURL)
		if err != nil {
			s.log.Warn("sso: issuer discovery failed", "provider", p.Slug, "error", err)
			return nil, discoveryError(err)
		}
		s.mu.Lock()
		s.discovery[p.ID] = &cachedProvider{updatedAt: p.UpdatedAt, fetchedAt: time.Now(), provider: op}
		s.mu.Unlock()
		return op, nil
	})
	if err != nil {
		return nil, err
	}
	return v.(*oidc.Provider), nil
}

func (s *Service) forget(id uuid.UUID) {
	s.mu.Lock()
	delete(s.discovery, id)
	s.mu.Unlock()
}

func oauthConfig(p *ssodom.Provider, op *oidc.Provider, baseURL string) *oauth2.Config {
	return &oauth2.Config{
		ClientID:     p.ClientID,
		ClientSecret: p.ClientSecret,
		Endpoint:     op.Endpoint(),
		RedirectURL:  strings.TrimRight(baseURL, "/") + CallbackPath(p.Slug),
		Scopes:       p.Scopes,
	}
}

// SafeRedirect returns redirect if it is an in-app absolute path, else
// DefaultRedirect — so the post-sign-in redirect can never leave the app
// (an open redirect would turn the SSO flow into a phishing aid).
func SafeRedirect(redirect string) string {
	if redirect == "" || !strings.HasPrefix(redirect, "/") ||
		strings.HasPrefix(redirect, "//") || strings.ContainsAny(redirect, "\\\r\n\t") {
		return DefaultRedirect
	}
	u, err := url.Parse(redirect)
	if err != nil || u.Scheme != "" || u.Host != "" {
		return DefaultRedirect
	}
	return redirect
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("sso svc: random: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
