// Package client calls the Paca HTTP API with one of the CLI's credentials.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Paca-AI/paca/apps/cli/internal/auth"
	"github.com/Paca-AI/paca/apps/cli/internal/config"
)

// oauthPrefix starts every OAuth access token. The API accepts those as a
// Bearer token only, and API keys as X-API-Key.
const oauthPrefix = "ory_at_"

// refreshBefore is how long before expiry an access token is replaced.
const refreshBefore = time.Minute

// ErrNotSignedIn means there is no credential to call with.
var ErrNotSignedIn = errors.New("not signed in: run paca auth login --server <url>")

// noAgentSignIn is ErrNotSignedIn for one agent.
type noAgentSignIn string

func (id noAgentSignIn) Error() string {
	return fmt.Sprintf("not signed in as agent %s: run paca agent login %s", string(id), string(id))
}

func (noAgentSignIn) Is(target error) bool { return target == ErrNotSignedIn }

// Source supplies the credential of each request.
type Source interface {
	// Token returns the current API key or access token.
	Token(ctx context.Context) (string, error)
	// Renew replaces a token the server refused; false when it cannot.
	Renew(ctx context.Context, refused string) (bool, error)
}

// Key is a fixed API key or access token.
type Key string

// Token returns the key.
func (k Key) Token(context.Context) (string, error) { return string(k), nil }

// Renew cannot replace a fixed key.
func (Key) Renew(context.Context, string) (bool, error) { return false, nil }

// Stored is a credential kept in the config file, refreshed as needed.
type Stored struct {
	Server string
	// AgentID selects an agent sign-in; empty means the user's.
	AgentID string

	mu     sync.Mutex
	cached *config.Credential
}

func (s *Stored) pick(f *config.File) (*config.Credential, error) {
	srv := f.Servers[s.Server]
	if s.AgentID != "" {
		// Never fall back to the user: an agent must not act as the person.
		if srv == nil || srv.Agents[s.AgentID] == nil {
			return nil, noAgentSignIn(s.AgentID)
		}
		return srv.Agents[s.AgentID], nil
	}
	if srv == nil || srv.User == nil {
		return nil, ErrNotSignedIn
	}
	return srv.User, nil
}

// Token returns a token that is not about to expire.
func (s *Stored) Token(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cached == nil {
		f, err := config.Load()
		if err != nil {
			return "", err
		}
		if s.cached, err = s.pick(f); err != nil {
			return "", err
		}
	}
	if s.cached.Type == config.TypeAPIKey {
		return s.cached.APIKey, nil
	}
	if time.Until(s.cached.ExpiresAt) < refreshBefore {
		if err := s.refresh(ctx, s.cached.AccessToken); err != nil {
			return "", err
		}
	}
	return s.cached.AccessToken, nil
}

// Renew refreshes after the server refused a token.
func (s *Stored) Renew(ctx context.Context, refused string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cached == nil || s.cached.Type != config.TypeOAuth {
		return false, nil
	}
	if err := s.refresh(ctx, refused); err != nil {
		return false, err
	}
	return true, nil
}

// refresh replaces the token stale, unless another process already has.
func (s *Stored) refresh(ctx context.Context, stale string) error {
	err := config.Update(ctx, func(f *config.File) error {
		cred, err := s.pick(f)
		if err != nil {
			return err
		}
		if cred.AccessToken != stale && time.Until(cred.ExpiresAt) >= refreshBefore {
			s.cached = cred
			return nil
		}
		next, err := auth.Refresh(ctx, cred)
		if err != nil {
			return err
		}
		*cred = *next
		s.cached = cred
		return nil
	})
	if errors.Is(err, auth.ErrGrantRevoked) {
		if s.AgentID != "" {
			return fmt.Errorf("%w: run paca agent login %s", err, s.AgentID)
		}
		return fmt.Errorf("%w: run paca auth login", err)
	}
	return err
}

// Client calls one Paca server.
type Client struct {
	Server string
	Source Source
	HTTP   *http.Client
}

// New returns a client for server (no trailing slash).
func New(server string, source Source) *Client {
	return &Client{Server: server, Source: source, HTTP: &http.Client{Timeout: 5 * time.Minute, CheckRedirect: keepCredentialHome}}
}

// keepCredentialHome drops the credential from a redirect to another host,
// such as a download sent on to object storage. net/http does this for
// Authorization only.
func keepCredentialHome(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	if req.URL.Host != via[0].URL.Host || req.URL.Scheme != via[0].URL.Scheme {
		req.Header.Del("X-API-Key")
		req.Header.Del("Authorization")
	}
	return nil
}

// Request is one API call.
type Request struct {
	Method string
	// Path is under /api/v1 unless it starts with /api/ already.
	Path  string
	Query url.Values
	// Body is sent as JSON; a []byte is sent as it is.
	Body    any
	Headers map[string]string
}

// Response is a successful answer.
type Response struct {
	Status int
	Header http.Header
	// Data is the envelope's data; nil when the body is not JSON.
	Data json.RawMessage
	// Raw is the whole body.
	Raw []byte
}

// APIError is an error answer of the API.
type APIError struct {
	Status  int
	Code    string
	Message string
	Details map[string]string
	Issues  []map[string]any
	Data    json.RawMessage
}

func (e *APIError) Error() string {
	msg := e.Message
	if msg == "" {
		msg = http.StatusText(e.Status)
	}
	out := fmt.Sprintf("%s (%d", msg, e.Status)
	if e.Code != "" {
		out += " " + e.Code
	}
	out += ")"
	for _, issue := range e.Issues {
		raw, _ := json.Marshal(issue)
		out += "\n  " + string(raw)
	}
	for k, v := range e.Details {
		out += fmt.Sprintf("\n  %s: %s", k, v)
	}
	return out
}

// UnreachableError means the server could not be reached.
type UnreachableError struct{ Err error }

func (e *UnreachableError) Error() string { return "cannot reach the Paca server: " + e.Err.Error() }

// Unwrap returns the cause.
func (e *UnreachableError) Unwrap() error { return e.Err }

// URL builds the address of an API path.
func (c *Client) URL(path string, query url.Values) string {
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	if !strings.HasPrefix(path, "/api/") {
		path = "/api/v1" + path
	}
	u := c.Server + path
	if len(query) > 0 {
		sep := "?"
		if strings.Contains(u, "?") {
			sep = "&"
		}
		u += sep + query.Encode()
	}
	return u
}

// SetAuth puts a credential in the header the API expects it in.
func SetAuth(h http.Header, token string) {
	if strings.HasPrefix(token, oauthPrefix) {
		h.Set("Authorization", "Bearer "+token)
		return
	}
	h.Set("X-API-Key", token)
}

// Do sends the request, renewing the credential once if it is refused.
func (c *Client) Do(ctx context.Context, r Request) (*Response, error) {
	var body []byte
	switch b := r.Body.(type) {
	case nil:
	case []byte:
		body = b
	default:
		var err error
		if body, err = json.Marshal(b); err != nil {
			return nil, fmt.Errorf("encode the request: %w", err)
		}
	}
	for renewed := false; ; renewed = true {
		token, err := c.Source.Token(ctx)
		if err != nil {
			return nil, err
		}
		res, err := c.send(ctx, r, body, token)
		var apiErr *APIError
		if !renewed && errors.As(err, &apiErr) && apiErr.Status == http.StatusUnauthorized {
			ok, rerr := c.Source.Renew(ctx, token)
			if rerr != nil {
				return nil, rerr
			}
			if ok {
				continue
			}
		}
		return res, err
	}
}

func (c *Client) send(ctx context.Context, r Request, body []byte, token string) (*Response, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, r.Method, c.URL(r.Path, r.Query), reader)
	if err != nil {
		return nil, err
	}
	SetAuth(req.Header, token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range r.Headers {
		req.Header.Set(k, v)
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return nil, &UnreachableError{err}
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, &UnreachableError{err}
	}

	out := &Response{Status: res.StatusCode, Header: res.Header, Raw: raw}
	var env struct {
		Success   *bool             `json:"success"`
		Data      json.RawMessage   `json:"data"`
		Error     string            `json:"error"`
		ErrorCode string            `json:"error_code"`
		Details   map[string]string `json:"error_details"`
		Issues    []map[string]any  `json:"issues"`
	}
	isJSON := false
	if mt, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type")); mt == "application/json" {
		isJSON = json.Unmarshal(raw, &env) == nil
		if !isJSON {
			// A bare array or other JSON that is not the envelope.
			out.Data = raw
		}
	}
	if isJSON {
		if env.Success != nil {
			out.Data = env.Data
		} else {
			out.Data = raw
		}
	}
	if res.StatusCode >= http.StatusBadRequest {
		msg := env.Error
		if msg == "" && !isJSON {
			msg = strings.TrimSpace(string(raw))
			if len(msg) > 200 {
				msg = msg[:200]
			}
		}
		return out, &APIError{Status: res.StatusCode, Code: env.ErrorCode, Message: msg, Details: env.Details, Issues: env.Issues, Data: env.Data}
	}
	return out, nil
}

// Get reads path into out.
func (c *Client) Get(ctx context.Context, path string, query url.Values, out any) error {
	return c.Call(ctx, Request{Method: http.MethodGet, Path: path, Query: query}, out)
}

// Call sends r and decodes the answer's data into out (when not nil).
func (c *Client) Call(ctx context.Context, r Request, out any) error {
	res, err := c.Do(ctx, r)
	if err != nil {
		return err
	}
	if out == nil || len(res.Data) == 0 {
		return nil
	}
	return json.Unmarshal(res.Data, out)
}
