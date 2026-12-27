package bridge

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
)

// maxRedirects matches net/http's own default, which a custom CheckRedirect
// replaces.
const maxRedirects = 10

// CheckServerURL reports whether the bridge may connect to server. The
// connection carries the bridge token, task prompts and the agent's output,
// so plaintext (http, ws) is only accepted for this machine itself, unless
// allowInsecure says otherwise.
func CheckServerURL(server string, allowInsecure bool) error {
	u, err := url.Parse(server)
	if err != nil || u.Hostname() == "" {
		// Not echoing server or err: either may hold user info.
		return errors.New("server must be a URL with a host, e.g. https://paca.example.com")
	}
	switch u.Scheme {
	case "https", "wss":
		return nil
	case "http", "ws":
		if allowInsecure || isLoopbackHost(u.Hostname()) {
			return nil
		}
		return fmt.Errorf("refusing an unencrypted %s:// connection to %q: the bridge token, prompts and "+
			"agent output would cross the network in plain text. Use https://, or, if you accept that risk, "+
			"pass --allow-insecure (or set PACA_ACP_ALLOW_INSECURE=1)", u.Scheme, u.Hostname())
	default:
		return errors.New("server must use http, https, ws, or wss")
	}
}

// isLoopbackHost is deliberately narrow: only the spellings net/http never
// hands to an HTTP_PROXY, so the plaintext bytes stay on this machine.
func isLoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// dialClient applies the same rule to redirects, so a server can't send the
// handshake (and the token after it) somewhere unencrypted.
func dialClient(allowInsecure bool) *http.Client {
	return &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxRedirects {
			return fmt.Errorf("stopped after %d redirects", maxRedirects)
		}
		return CheckServerURL(req.URL.String(), allowInsecure)
	}}
}
