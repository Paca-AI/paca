// Package atlassian is a read-only client for the Jira Cloud REST API, which
// the Jira importer reads a project through.
//
// It authenticates with an Atlassian account's email address and API token.
// A classic token works against the site's own address; a token with scopes
// only works through Atlassian's API gateway, so Connect tries the site first
// and falls back to the gateway. Every request goes through netguard (no
// private or internal addresses), redirects are never followed (they would
// carry the credentials to another host), responses are size-limited, and
// rate-limited or briefly unavailable requests are retried after the delay
// Jira asks for.
package atlassian

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Paca-AI/api/internal/platform/netguard"
)

const (
	// gatewayURL is Atlassian's API gateway, the only address that accepts
	// API tokens with scopes.
	gatewayURL = "https://api.atlassian.com"

	requestTimeout = time.Minute
	// maxAttempts bounds how often one request is tried.
	maxAttempts = 6
	// maxRetryWait bounds the delay between attempts, whatever Jira asks.
	maxRetryWait = time.Minute
	// defaultMaxResponseBytes bounds a response body: a page of 100 issues
	// with all their fields stays well below it.
	defaultMaxResponseBytes = 64 << 20
	// maxErrorBodyBytes bounds how much of an error response is read.
	maxErrorBodyBytes = 64 << 10
)

// Errors a caller can test for with errors.Is.
var (
	// ErrInvalidSite: the site is not a Jira Cloud address.
	ErrInvalidSite = errors.New("atlassian: not a Jira Cloud site; use your-site.atlassian.net")
	// ErrMissingCredentials: the email address or API token is empty.
	ErrMissingCredentials = errors.New("atlassian: email address and API token are required")
	// ErrNotConnected: a request was made before a successful Connect.
	ErrNotConnected = errors.New("atlassian: not connected")
	// ErrUnauthorized: Jira refused the credentials (HTTP 401).
	ErrUnauthorized = errors.New("atlassian: the email address or API token was not accepted")
	// ErrForbidden: the account may not do this (HTTP 403).
	ErrForbidden = errors.New("atlassian: the account does not have permission")
	// ErrNotFound: Jira has no such thing, or the account cannot see it (HTTP 404).
	ErrNotFound = errors.New("atlassian: not found")
	// ErrUnavailable: Jira could not be reached, even after retrying.
	ErrUnavailable = errors.New("atlassian: Jira could not be reached")
	// ErrResponseTooLarge: a response exceeded the size limit.
	ErrResponseTooLarge = errors.New("atlassian: response too large")
)

// Error is a response from Jira with an error status.
type Error struct {
	Status   int
	Messages []string // Jira's own messages, if it sent any
}

func (e *Error) Error() string {
	msg := fmt.Sprintf("atlassian: HTTP %d", e.Status)
	if len(e.Messages) > 0 {
		msg += ": " + strings.Join(e.Messages, "; ")
	}
	return msg
}

// Is matches the error to ErrUnauthorized, ErrForbidden or ErrNotFound by its
// status.
func (e *Error) Is(target error) bool {
	switch target {
	case ErrUnauthorized:
		return e.Status == http.StatusUnauthorized
	case ErrForbidden:
		return e.Status == http.StatusForbidden
	case ErrNotFound:
		return e.Status == http.StatusNotFound
	}
	return false
}

// Credentials name a Jira Cloud site and the account that reads it.
type Credentials struct {
	// Site is the site's address, such as "acme.atlassian.net"; a full URL
	// or the bare name "acme" also works.
	Site  string
	Email string
	Token string
}

// Client reads one Jira Cloud site. It is safe for concurrent use once
// Connect has returned.
type Client struct {
	http *http.Client
	// download fetches attachments: it has no overall time limit, since a
	// large file takes long; a download that stalls is stopped instead.
	download *http.Client
	email    string
	token    string
	// site and gateway are the two addresses Connect chooses between; tests
	// point them at a fake server.
	site    string
	gateway string
	// base is what every API path is appended to, set by Connect.
	base string

	maxResponseBytes int64
	downloadIdle     time.Duration
	sleep            func(context.Context, time.Duration) error
}

// New returns a client for the site. It makes no request: call Connect.
func New(creds Credentials) (*Client, error) {
	host, err := NormalizeSite(creds.Site)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(creds.Email) == "" || strings.TrimSpace(creds.Token) == "" {
		return nil, ErrMissingCredentials
	}
	hc := netguard.NewSafeHTTPClient(requestTimeout)
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	dlTransport := netguard.NewSafeHTTPTransport()
	dlTransport.ResponseHeaderTimeout = requestTimeout
	dl := &http.Client{Transport: dlTransport, CheckRedirect: hc.CheckRedirect}
	return &Client{
		http:             hc,
		download:         dl,
		email:            strings.TrimSpace(creds.Email),
		token:            strings.TrimSpace(creds.Token),
		site:             "https://" + host,
		gateway:          gatewayURL,
		maxResponseBytes: defaultMaxResponseBytes,
		downloadIdle:     defaultDownloadIdle,
		sleep:            sleep,
	}, nil
}

var siteHost = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}\.atlassian\.net$`)

// NormalizeSite returns the host name of a Jira Cloud site, given its
// address in any of the forms people paste: "acme", "acme.atlassian.net",
// or a URL of any page on it.
func NormalizeSite(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ErrInvalidSite
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Port() != "" || u.User != nil {
		return "", ErrInvalidSite
	}
	host := strings.ToLower(u.Hostname())
	if !strings.Contains(host, ".") {
		host += ".atlassian.net"
	}
	if !siteHost.MatchString(host) {
		return "", ErrInvalidSite
	}
	return host, nil
}

// Connect checks the credentials and returns the account they belong to. It
// must succeed before any other request.
func (c *Client) Connect(ctx context.Context) (User, error) {
	c.base = c.site
	me, err := c.Myself(ctx)
	if err == nil {
		return me, nil
	}
	c.base = ""
	if !errors.Is(err, ErrUnauthorized) && !errors.Is(err, ErrForbidden) {
		return User{}, err
	}
	// A token with scopes: the site refuses it, the gateway may not.
	cloudID, cerr := c.cloudID(ctx)
	if cerr != nil {
		return User{}, err
	}
	c.base = c.gateway + "/ex/jira/" + cloudID
	if me, err = c.Myself(ctx); err != nil {
		c.base = ""
		return User{}, err
	}
	return me, nil
}

var cloudIDPattern = regexp.MustCompile(`^[0-9a-fA-F-]{36}$`)

// cloudID returns the site's cloud id, which the gateway addresses it by.
// Atlassian publishes it without authentication.
func (c *Client) cloudID(ctx context.Context) (string, error) {
	var info struct {
		CloudID string `json:"cloudId"`
	}
	if err := c.request(ctx, http.MethodGet, c.site+"/_edge/tenant_info", nil, &info, false); err != nil {
		return "", err
	}
	if !cloudIDPattern.MatchString(info.CloudID) {
		return "", fmt.Errorf("atlassian: unexpected cloud id %q", info.CloudID)
	}
	return info.CloudID, nil
}

// get and post call an API path, such as "/rest/api/3/myself", on the
// connected site.
func (c *Client) get(ctx context.Context, path string, query url.Values, out any) error {
	if c.base == "" {
		return ErrNotConnected
	}
	target := c.base + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	return c.request(ctx, http.MethodGet, target, nil, out, true)
}

func (c *Client) post(ctx context.Context, path string, body, out any) error {
	if c.base == "" {
		return ErrNotConnected
	}
	return c.request(ctx, http.MethodPost, c.base+path, body, out, true)
}

// request sends one request, retrying while Jira is rate limiting or briefly
// unavailable, and decodes a successful response into out. Every request this
// package makes is a read, so retrying a POST is safe too.
func (c *Client) request(ctx context.Context, method, target string, body, out any, auth bool) error {
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return fmt.Errorf("atlassian: encode request: %w", err)
		}
	}
	resp, err := c.send(ctx, c.http, method, target, payload, "application/json", auth) //nolint:bodyclose // decode closes it
	if err != nil {
		return err
	}
	return c.decode(resp, out)
}

// send sends one request with hc, retrying while Jira is rate limiting or
// briefly unavailable, and returns the response, whatever its status. The
// caller closes its body.
func (c *Client) send(ctx context.Context, hc *http.Client, method, target string, payload []byte, accept string, auth bool) (*http.Response, error) {
	for attempt := 1; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(payload))
		if err != nil {
			return nil, fmt.Errorf("atlassian: build request: %w", err)
		}
		req.Header.Set("Accept", accept)
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if auth {
			req.SetBasicAuth(c.email, c.token)
		}

		resp, err := hc.Do(req)
		if err != nil {
			// A *url.Error repeats the whole URL, query included.
			if ue, ok := errors.AsType[*url.Error](err); ok {
				err = ue.Err
			}
			if ctx.Err() != nil {
				return nil, fmt.Errorf("atlassian: %s %s: %w", method, redact(target), err)
			}
			if attempt == maxAttempts {
				return nil, fmt.Errorf("%w: %s %s: %w", ErrUnavailable, method, redact(target), err)
			}
			if err := c.sleep(ctx, backoff(attempt)); err != nil {
				return nil, err
			}
			continue
		}
		if wait, retry := retryDelay(resp, attempt); retry && attempt < maxAttempts {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxErrorBodyBytes))
			_ = resp.Body.Close()
			if err := c.sleep(ctx, wait); err != nil {
				return nil, err
			}
			continue
		}
		return resp, nil
	}
}

// statusError reads an error response into an *Error and closes it.
func statusError(resp *http.Response) error {
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
	return &Error{Status: resp.StatusCode, Messages: errorMessages(raw)}
}

// redact drops the query from a URL for an error message.
func redact(target string) string {
	path, _, _ := strings.Cut(target, "?")
	return path
}

func (c *Client) decode(resp *http.Response, out any) error {
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return statusError(resp)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, c.maxResponseBytes+1))
	if err != nil {
		return fmt.Errorf("atlassian: read response: %w", err)
	}
	if int64(len(raw)) > c.maxResponseBytes {
		return ErrResponseTooLarge
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("atlassian: decode response: %w", err)
	}
	return nil
}

// errorMessages reads Jira's error body: {"errorMessages": [...], "errors":
// {"field": "message"}}.
func errorMessages(raw []byte) []string {
	var body struct {
		ErrorMessages []string          `json:"errorMessages"`
		Errors        map[string]string `json:"errors"`
	}
	if json.Unmarshal(raw, &body) != nil {
		return nil
	}
	msgs := body.ErrorMessages
	keys := make([]string, 0, len(body.Errors))
	for k := range body.Errors {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		msgs = append(msgs, k+": "+body.Errors[k])
	}
	return msgs
}

// retryDelay says whether a response is worth retrying, and after how long:
// the delay in its Retry-After header, else an increasing backoff.
func retryDelay(resp *http.Response, attempt int) (time.Duration, bool) {
	switch resp.StatusCode {
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
	default:
		return 0, false
	}
	if header := resp.Header.Get("Retry-After"); header != "" {
		if secs, err := strconv.Atoi(header); err == nil && secs >= 0 {
			return min(time.Duration(secs)*time.Second, maxRetryWait), true
		}
		if at, err := http.ParseTime(header); err == nil {
			return min(max(time.Until(at), 0), maxRetryWait), true
		}
	}
	return backoff(attempt), true
}

// backoff is 1s, 2s, 4s... up to 30s, with up to a quarter more at random so
// that parallel imports do not retry in step.
func backoff(attempt int) time.Duration {
	d := min(time.Second<<(attempt-1), 30*time.Second)
	return d + rand.N(d/4+1) //nolint:gosec // jitter, not security
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
