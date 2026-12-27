package plugindom

import (
	"context"
	"errors"
	"net"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/net/publicsuffix"
)

// outboundCapabilityPrefix precedes a wildcard entry of
// backend.allowedOutboundDomains.
const outboundCapabilityPrefix = "outbound:"

// WildcardCapability names the access to the hosts a wildcard entry
// ("*.example.com") of backend.allowedOutboundDomains covers.
func WildcardCapability(entry string) string {
	return outboundCapabilityPrefix + strings.ToLower(strings.TrimSpace(entry))
}

var hostLabel = regexp.MustCompile(`^[a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?$`)

// ParseOutboundHost returns raw in the form paca.fetch compares hosts in: a
// lower-case ASCII host name, with no scheme, port or path. IP literals,
// wildcards and non-ASCII names (write those in punycode) are refused.
func ParseOutboundHost(raw string) (string, bool) {
	// The ASCII test comes first: lower-casing maps some other letters, such as
	// the Kelvin sign, onto ASCII ones.
	raw = strings.TrimSpace(raw)
	for i := 0; i < len(raw); i++ {
		if raw[i] >= 0x80 {
			return "", false
		}
	}
	host := strings.ToLower(raw)
	if len(host) > 253 || net.ParseIP(host) != nil {
		return "", false
	}
	labels := strings.Split(host, ".")
	for _, label := range labels {
		if !hostLabel.MatchString(label) {
			return "", false
		}
	}
	// A numeric last label is how shortened IPv4 literals ("127.1") look.
	if strings.Trim(labels[len(labels)-1], "0123456789") == "" {
		return "", false
	}
	return host, true
}

// WildcardSuffix returns the suffix a wildcard entry covers, ".example.com" for
// "*.example.com". The wildcard must be the whole first label, and what follows
// it a name with at least one dot that is not a registry suffix such as "co.uk".
func WildcardSuffix(entry string) (string, bool) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(entry), "*.")
	if !ok {
		return "", false
	}
	host, ok := ParseOutboundHost(rest)
	if !ok || !strings.Contains(host, ".") {
		return "", false
	}
	// Suffixes a company runs for its customers ("blob.core.windows.net") are
	// allowed: they are what a plugin needs a wildcard for.
	if suffix, icann := publicsuffix.PublicSuffix(host); icann && suffix == host {
		return "", false
	}
	return "." + host, true
}

// Statuses of an OutboundHost.
const (
	OutboundHostPending  = "pending"
	OutboundHostApproved = "approved"
)

// Errors of the outbound host registry.
var (
	ErrOutboundHostInvalid  = errors.New("not a host name")
	ErrOutboundHostNotFound = errors.New("outbound host not found")
	ErrOutboundHostLimit    = errors.New("too many outbound hosts are waiting for approval")
)

// OutboundHost is a host a plugin may call, or asks to call, beyond the ones its
// manifest names: typically a server whose address is only known once the plugin
// is set up, such as a self-hosted GitLab.
type OutboundHost struct {
	PluginID    uuid.UUID
	PluginName  string
	Host        string
	Reason      string
	Status      string
	RequestedAt time.Time
	ApprovedAt  *time.Time
}

// OutboundHostRepository stores OutboundHost records.
type OutboundHostRepository interface {
	// List returns every record, pending ones first.
	List(ctx context.Context) ([]OutboundHost, error)
	ApprovedHosts(ctx context.Context, pluginID uuid.UUID) ([]string, error)
	// Request records a pending host unless the plugin already has a record for
	// it or has limit pending ones, and returns the record's status.
	Request(ctx context.Context, pluginID uuid.UUID, host, reason string, limit int) (string, error)
	// Approve approves a host, adding it if the plugin never asked for it.
	Approve(ctx context.Context, pluginID uuid.UUID, host string) error
	Delete(ctx context.Context, pluginID uuid.UUID, host string) error
}
