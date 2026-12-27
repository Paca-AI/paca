// Package auth is the CLI's OAuth 2.1 client: discovery, dynamic client
// registration, the authorization code flow with PKCE over a loopback
// redirect, refresh and revocation.
package auth

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/Paca-AI/paca/apps/cli/internal/config"
)

// ErrOAuthDisabled means the server has no OAuth authorization server.
var ErrOAuthDisabled = errors.New("this server does not have OAuth turned on (OAUTH_ENABLED); sign in with an API key: paca auth login --with-api-key")

// ErrGrantRevoked means the refresh token no longer works: sign in again.
var ErrGrantRevoked = errors.New("the sign-in has expired or was revoked")

// UserScopes and AgentScopes are what a user and an agent sign-in ask for.
var (
	UserScopes  = []string{"mcp", "offline_access"}
	AgentScopes = []string{"agent", "offline_access"}
)

// loginTimeout bounds how long a sign-in waits for the browser.
const loginTimeout = 10 * time.Minute

// HTTPClient talks to the authorization server.
var HTTPClient = &http.Client{Timeout: 30 * time.Second}

// Metadata is the part of the server's OAuth metadata the CLI uses.
type Metadata struct {
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	RegistrationEndpoint  string `json:"registration_endpoint"`
	RevocationEndpoint    string `json:"revocation_endpoint"`
	// Resource is what tokens are issued for (PUBLIC_URL/mcp).
	Resource string `json:"-"`
}

// Discover reads the server's OAuth metadata.
func Discover(ctx context.Context, server string) (*Metadata, error) {
	m := &Metadata{}
	if err := getJSON(ctx, server+"/.well-known/oauth-authorization-server", m); err != nil {
		return nil, err
	}
	var pr struct {
		Resource string `json:"resource"`
	}
	if err := getJSON(ctx, server+"/.well-known/oauth-protected-resource", &pr); err != nil {
		return nil, err
	}
	if m.AuthorizationEndpoint == "" || m.TokenEndpoint == "" || m.RegistrationEndpoint == "" || pr.Resource == "" {
		return nil, ErrOAuthDisabled
	}
	m.Resource = pr.Resource
	return m, nil
}

func getJSON(ctx context.Context, target string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	res, err := HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode == http.StatusNotFound {
		return ErrOAuthDisabled
	}
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %s", target, res.Status)
	}
	// A server without OAuth may answer this path with the web app's HTML.
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(out); err != nil {
		return ErrOAuthDisabled
	}
	return nil
}

// LoginOptions configures one sign-in.
type LoginOptions struct {
	Server string
	Scopes []string
	// Extra is added to the authorize request (the agent_id of an agent sign-in).
	Extra      url.Values
	ClientName string
	// NoBrowser only prints the URL.
	NoBrowser bool
	// In is where a pasted redirect URL is read from.
	In  io.Reader
	Out io.Writer
	// OpenBrowser is replaced by tests.
	OpenBrowser func(string) error
}

// Login runs the authorization code flow and returns the new grant.
func Login(ctx context.Context, opts LoginOptions) (*config.Credential, error) {
	meta, err := Discover(ctx, opts.Server)
	if err != nil {
		return nil, err
	}

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen for the sign-in redirect: %w", err)
	}
	redirectURI := "http://" + listener.Addr().String() + "/callback"

	clientID, err := register(ctx, meta, opts, redirectURI)
	if err != nil {
		_ = listener.Close()
		return nil, err
	}

	state, verifier := randomString(), randomString()
	challenge := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {clientID},
		"redirect_uri":          {redirectURI},
		"scope":                 {strings.Join(opts.Scopes, " ")},
		"state":                 {state},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"code_challenge_method": {"S256"},
		"resource":              {meta.Resource},
	}
	for k, v := range opts.Extra {
		q[k] = v
	}
	authorizeURL := meta.AuthorizationEndpoint + "?" + q.Encode()

	answers := make(chan url.Values, 1)
	deliver := func(v url.Values) {
		select {
		case answers <- v:
		default:
		}
	}
	srv := &http.Server{
		ReadHeaderTimeout: 10 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Another state is another sign-in, or a page guessing the port.
			if r.URL.Path != "/callback" || r.URL.Query().Get("state") != state {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			msg := "Signed in to Paca. You can close this window."
			if r.URL.Query().Get("error") != "" {
				msg = "Sign-in was not completed. You can close this window."
			}
			_, _ = io.WriteString(w, msg)
			deliver(r.URL.Query())
		}),
	}
	go func() { _ = srv.Serve(listener) }()
	defer func() {
		shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()

	_, _ = fmt.Fprintf(opts.Out, "Open this URL to sign in:\n\n  %s\n\n", authorizeURL)
	if !opts.NoBrowser {
		open := opts.OpenBrowser
		if open == nil {
			open = OpenBrowser
		}
		if err := open(authorizeURL); err != nil {
			_, _ = fmt.Fprintln(opts.Out, "Could not open a browser; open the URL yourself.")
		}
	}
	if opts.In != nil {
		_, _ = fmt.Fprintln(opts.Out, "If the browser is on another computer, it will fail to load a 127.0.0.1 page after you approve.\nPaste that page's address here and press Enter.")
		go readPasted(opts.In, state, deliver)
	}

	ctx, cancel := context.WithTimeout(ctx, loginTimeout)
	defer cancel()
	var answer url.Values
	select {
	case answer = <-answers:
	case <-ctx.Done():
		return nil, errors.New("timed out waiting for the sign-in")
	}
	if e := answer.Get("error"); e != "" {
		return nil, fmt.Errorf("sign-in refused: %s %s", e, answer.Get("error_description"))
	}

	cred, err := token(ctx, meta.TokenEndpoint, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {answer.Get("code")},
		"redirect_uri":  {redirectURI},
		"client_id":     {clientID},
		"code_verifier": {verifier},
	})
	if err != nil {
		return nil, err
	}
	cred.ClientID, cred.TokenURL, cred.RevokeURL = clientID, meta.TokenEndpoint, meta.RevocationEndpoint
	return cred, nil
}

// readPasted reads redirect URLs typed into the terminal until one belongs to
// this sign-in.
func readPasted(in io.Reader, state string, deliver func(url.Values)) {
	scanner := bufio.NewScanner(in)
	for scanner.Scan() {
		u, err := url.Parse(strings.TrimSpace(scanner.Text()))
		if err == nil && u.Query().Get("state") == state {
			deliver(u.Query())
			return
		}
	}
}

func register(ctx context.Context, meta *Metadata, opts LoginOptions, redirectURI string) (string, error) {
	name := opts.ClientName
	if name == "" {
		name = "Paca CLI"
		if host, err := os.Hostname(); err == nil {
			name += " on " + host
		}
	}
	if r := []rune(name); len(r) > 100 {
		name = string(r[:100])
	}
	body, err := json.Marshal(map[string]any{
		"client_name":                name,
		"redirect_uris":              []string{redirectURI},
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
		"scope":                      strings.Join(opts.Scopes, " "),
	})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, meta.RegistrationEndpoint, strings.NewReader(string(body)))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := HTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = res.Body.Close() }()
	var out struct {
		ClientID string `json:"client_id"`
		oauthError
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&out); err != nil {
		return "", fmt.Errorf("register with the server: %s", res.Status)
	}
	if res.StatusCode != http.StatusCreated || out.ClientID == "" {
		if strings.Contains(out.Description, "unsupported scope") {
			return "", errors.New("this server is too old for this sign-in; upgrade Paca")
		}
		return "", fmt.Errorf("register with the server: %s %s", res.Status, out.Description)
	}
	return out.ClientID, nil
}

type oauthError struct {
	Code        string `json:"error"`
	Description string `json:"error_description"`
}

func token(ctx context.Context, endpoint string, form url.Values) (*config.Credential, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	var out struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
		oauthError
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&out); err != nil {
		return nil, fmt.Errorf("token request: %s", res.Status)
	}
	if out.Code == "invalid_grant" {
		return nil, ErrGrantRevoked
	}
	if res.StatusCode != http.StatusOK || out.AccessToken == "" {
		return nil, fmt.Errorf("token request: %s %s %s", res.Status, out.Code, out.Description)
	}
	return &config.Credential{
		Type:         config.TypeOAuth,
		AccessToken:  out.AccessToken,
		RefreshToken: out.RefreshToken,
		ExpiresAt:    time.Now().Add(time.Duration(out.ExpiresIn) * time.Second).UTC(),
	}, nil
}

// Refresh exchanges the refresh token for a new pair. The old pair stops
// working, so the caller must store the result (see config.Update).
func Refresh(ctx context.Context, cred *config.Credential) (*config.Credential, error) {
	if cred.RefreshToken == "" {
		return nil, ErrGrantRevoked
	}
	next, err := token(ctx, cred.TokenURL, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {cred.RefreshToken},
		"client_id":     {cred.ClientID},
	})
	if err != nil {
		return nil, err
	}
	next.ClientID, next.TokenURL, next.RevokeURL = cred.ClientID, cred.TokenURL, cred.RevokeURL
	return next, nil
}

// Revoke ends the grant at the server.
func Revoke(ctx context.Context, cred *config.Credential) error {
	if cred.RevokeURL == "" {
		return nil
	}
	tok := cred.RefreshToken
	if tok == "" {
		tok = cred.AccessToken
	}
	form := url.Values{"token": {tok}, "client_id": {cred.ClientID}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cred.RevokeURL, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := HTTPClient.Do(req)
	if err != nil {
		return err
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("revoke: %s", res.Status)
	}
	return nil
}

func randomString() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // never fails (crypto/rand, Go 1.24+)
	return base64.RawURLEncoding.EncodeToString(b)
}

// OpenBrowser opens target in the user's browser. PACA_BROWSER names a
// program to use instead of the system's.
func OpenBrowser(target string) error {
	if custom := os.Getenv("PACA_BROWSER"); custom != "" {
		return start(custom, target)
	}
	switch runtime.GOOS {
	case "darwin":
		return start("open", target)
	case "windows":
		return start("rundll32", "url.dll,FileProtocolHandler", target)
	default:
		if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
			return errors.New("no display")
		}
		return start("xdg-open", target)
	}
}

func start(name string, args ...string) error {
	cmd := exec.Command(name, args...) // #nosec G204 -- the browser opener, with the sign-in URL as one argument
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
