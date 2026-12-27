package plugin

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/Paca-AI/api/internal/platform/netguard"
)

// maxFetchRedirects matches http.Client's default, which setting CheckRedirect
// replaces.
const maxFetchRedirects = 10

// downloadRedirects lists the API hosts that answer some reads with a signed,
// short-lived URL on separate storage, and where that storage is. Published
// plugins read CI logs this way and declare only the API host, so paca.fetch
// follows these under the conditions in isDownloadRedirect. The key is the host
// issuing the redirect: it, not the plugin, chooses the URL. Add an entry only
// for an API that cannot be made to redirect to a URL of the caller's choosing.
var downloadRedirects = map[string]*regexp.Regexp{
	// GitHub Actions job logs (com.paca.github).
	"api.github.com": regexp.MustCompile(`^productionresultssa[0-9]+\.blob\.core\.windows\.net$`),
	// Bitbucket Pipelines step logs (com.paca.bitbucket).
	"api.bitbucket.org": regexp.MustCompile(`^([a-z0-9.-]+\.)?s3([.-][a-z0-9-]+)?\.amazonaws\.com$`),
}

// downloadRedirectHeaders are the only request headers a download redirect
// keeps: the URL carries its own signature, so nothing that identifies the
// caller or comes from the plugin goes with it.
var downloadRedirectHeaders = []string{"Accept", "Range"}

// withFetchRedirectGuard returns a client that holds every redirect to the
// rules of the first request: isAllowedFetchDomain only sees that one, so
// without this any allowed host could send a plugin's request, headers and body
// to a host its manifest does not declare, or down to plain http.
func withFetchRedirectGuard(client *http.Client, allowed []string, privateHosts *netguard.PrivateHosts) *http.Client {
	guarded := *client
	guarded.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if !isAllowedFetchDomain(req.Context(), req.URL.String(), allowed, privateHosts) {
			if !isDownloadRedirect(req, via) {
				return &redirectRefusedError{target: redactedTarget(req.URL)}
			}
			headers := http.Header{}
			for _, name := range downloadRedirectHeaders {
				if v := req.Header.Values(name); len(v) > 0 {
					headers[name] = slices.Clone(v)
				}
			}
			req.Header = headers
		}
		if client.CheckRedirect != nil {
			return client.CheckRedirect(req, via)
		}
		if len(via) >= maxFetchRedirects {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	return &guarded
}

// isDownloadRedirect reports whether a redirect outside the manifest is one of
// downloadRedirects: a read, issued by a listed API host, to its storage over
// https on the default port and at a public address.
func isDownloadRedirect(req *http.Request, via []*http.Request) bool {
	// The first method decides: a redirected POST arrives here as a GET.
	if len(via) == 0 || (via[0].Method != http.MethodGet && via[0].Method != http.MethodHead) {
		return false
	}
	issuer := via[len(via)-1].URL
	storage := downloadRedirects[strings.ToLower(issuer.Hostname())]
	if storage == nil || !strings.EqualFold(issuer.Scheme, "https") {
		return false
	}
	host := strings.ToLower(req.URL.Hostname())
	if port := req.URL.Port(); (port != "" && port != "443") || !storage.MatchString(host) {
		return false
	}
	// Same scheme and address rules as any fetch, with no private host
	// exception.
	return isAllowedFetchDomain(req.Context(), req.URL.String(), []string{host}, nil)
}

// redirectRefusedError is what a refused redirect fails with. http.Client wraps
// it with the whole Location URL, so paca.fetch reports this message alone.
type redirectRefusedError struct{ target string }

func (e *redirectRefusedError) Error() string {
	return fmt.Sprintf("redirect to %q not permitted by plugin manifest", e.target)
}

// redactedTarget is scheme and host only: a redirect URL may carry a signature.
func redactedTarget(u *url.URL) string {
	return u.Scheme + "://" + u.Host
}
