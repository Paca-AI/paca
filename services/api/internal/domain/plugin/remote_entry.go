package plugindom

import (
	"fmt"
	"net"
	"net/url"
	"path"
	"strings"
)

// Folders the gateway serves installed plugin bundles from.
const (
	frontendBundlePath = "/plugins/"
	mcpBundlePath      = "/plugins-mcp/"
)

// validateRemoteEntryURL checks a manifest remoteEntryUrl. The web app and the
// MCP server both execute whatever it points at, so it may only be:
//
//   - a path under bundlePath, where the gateway serves installed bundles. Any
//     other same-origin path (the plugin proxy, uploaded files) is refused;
//   - an https:// URL (a plugin's own CDN);
//   - an http:// URL on the developer's own machine, or one whose path is under
//     bundlePath (a self-hosted gateway without TLS).
func validateRemoteEntryURL(raw, bundlePath string) error {
	// Browsers drop tabs and newlines and read "\" as "/", which would turn an
	// innocent looking path into another host.
	if strings.ContainsFunc(raw, func(r rune) bool { return r <= ' ' || r == 0x7f || r == '\\' }) {
		return fmt.Errorf("must not contain spaces, control characters or backslashes")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("is not a valid URL")
	}
	// An encoded "/" or "." could be decoded into a different path on the way.
	underBundlePath := !strings.Contains(u.EscapedPath(), "%") &&
		strings.HasPrefix(u.Path, bundlePath) && path.Clean(u.Path) == u.Path

	switch {
	case u.Scheme == "" && u.Host == "" && !strings.HasPrefix(raw, "//"):
		if underBundlePath {
			return nil
		}
	case u.User != nil || u.Host == "":
	case u.Scheme == "https":
		return nil
	case u.Scheme == "http":
		if underBundlePath || isLoopbackHost(u.Hostname()) {
			return nil
		}
	}
	return fmt.Errorf("%q must be a path under %s, an https:// URL, or an http://localhost URL", raw, bundlePath)
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// validateRemoteEntries checks every URL in the manifest that gets executed.
func (m PluginManifest) validateRemoteEntries() error {
	if m.Frontend != nil && m.Frontend.RemoteEntryURL != "" {
		if err := validateRemoteEntryURL(m.Frontend.RemoteEntryURL, frontendBundlePath); err != nil {
			return fmt.Errorf("frontend.remoteEntryUrl %w", err)
		}
	}
	if m.MCP != nil && m.MCP.RemoteEntryURL != "" {
		if err := validateRemoteEntryURL(m.MCP.RemoteEntryURL, mcpBundlePath); err != nil {
			return fmt.Errorf("mcp.remoteEntryUrl %w", err)
		}
	}
	return nil
}
