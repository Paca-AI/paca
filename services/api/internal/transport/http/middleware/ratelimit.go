package middleware

import (
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Paca-AI/api/internal/apierr"
	domainauth "github.com/Paca-AI/api/internal/domain/auth"
	"github.com/Paca-AI/api/internal/transport/http/presenter"
)

// RateLimit allows each client at most limit requests per window and answers
// the rest with 429. Counts are kept in memory, per API instance: this is an
// abuse brake for unauthenticated endpoints that do work on every call (e.g.
// SSO login, which writes a sign-in attempt to Redis), not a precise quota.
// A rejected request gets a JSON 429, or onLimited when it is non-nil (for
// browser navigations, where a JSON body would be a dead end).
func RateLimit(limit int, window time.Duration, onLimited http.Handler) func(http.Handler) http.Handler {
	l := &fixedWindowLimiter{limit: limit, window: window, counts: map[string]*windowCount{}}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ok, retryAfter := l.allow(ClientIP(r), time.Now())
			if !ok {
				secs := strconv.Itoa(int(retryAfter.Seconds()) + 1)
				w.Header().Set("Retry-After", secs)
				if onLimited != nil {
					onLimited.ServeHTTP(w, r)
					return
				}
				presenter.Error(w, r, apierr.NewWithDetails(apierr.CodeTooManyRequests, "too many requests",
					map[string]string{"retry_after_seconds": secs}))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// trustedProxyHops is the number of reverse proxies in front of the API.
var trustedProxyHops atomic.Int32

func init() { trustedProxyHops.Store(1) }

// SetTrustedProxyHops configures how ClientIP reads X-Forwarded-For; see
// config.Server.TrustedProxyHops.
func SetTrustedProxyHops(n int) { trustedProxyHops.Store(int32(n)) } //nolint:gosec // small config value.

// ClientIP returns the address of the client behind the reverse proxy: the
// X-Forwarded-For entry the outermost trusted proxy appended from its own
// connection, so a client cannot choose it — else the connection's remote
// address.
func ClientIP(r *http.Request) string {
	if hops := int(trustedProxyHops.Load()); hops > 0 {
		if xff := strings.Join(r.Header.Values("X-Forwarded-For"), ","); xff != "" {
			parts := strings.Split(xff, ",")
			// Entries further left than our own proxies were supplied by the
			// client, so only the hops-th from the right is trustworthy. A
			// shorter chain than expected means a proxy was bypassed: fall
			// through to the socket peer rather than believe the header.
			if len(parts) >= hops {
				if ip := strings.TrimSpace(parts[len(parts)-hops]); ip != "" {
					return ip
				}
			}
		}
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

type windowCount struct {
	start time.Time
	n     int
}

type fixedWindowLimiter struct {
	limit  int
	window time.Duration

	mu        sync.Mutex
	counts    map[string]*windowCount
	lastSweep time.Time
}

func (l *fixedWindowLimiter) allow(key string, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	// Drop expired windows now and then so the map cannot grow without
	// bound under a spray of distinct clients.
	if now.Sub(l.lastSweep) >= l.window {
		for k, c := range l.counts {
			if now.Sub(c.start) >= l.window {
				delete(l.counts, k)
			}
		}
		l.lastSweep = now
	}
	c := l.counts[key]
	if c == nil || now.Sub(c.start) >= l.window {
		l.counts[key] = &windowCount{start: now, n: 1}
		return true, 0
	}
	if c.n >= l.limit {
		return false, c.start.Add(l.window).Sub(now)
	}
	c.n++
	return true, 0
}

// WithClientInfo records the caller's address and User-Agent on the request
// context (domainauth.ClientInfo), where sign-in and refresh pick them up to
// label the session.
func WithClientInfo(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ua := r.UserAgent()
		if len(ua) > 512 {
			// Cut on a rune boundary so a multibyte character isn't split.
			ua = strings.ToValidUTF8(ua[:512], "")
		}
		ctx := domainauth.WithClientInfo(r.Context(), domainauth.ClientInfo{IP: ClientIP(r), UserAgent: ua})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
