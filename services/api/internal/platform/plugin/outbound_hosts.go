package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"

	plugindom "github.com/Paca-AI/api/internal/domain/plugin"
)

// OutboundHosts is the registry of hosts plugins may call beyond the ones their
// manifests name. Satisfied by *pluginsvc.OutboundHostService.
type OutboundHosts interface {
	ApprovedHosts(ctx context.Context, pluginID uuid.UUID) ([]string, error)
	// Request records that the plugin asks for host, and returns its status.
	Request(ctx context.Context, pluginID uuid.UUID, host, reason string) (string, error)
}

// outboundDomains is the fetch allowlist p may use: its manifest's, without the
// wildcards ("*" and "*.example.com") no administrator approved.
func outboundDomains(p plugindom.Plugin) []string {
	if p.Manifest.Backend == nil {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(p.Manifest.Backend.AllowedOutboundDomains), func(entry string) bool {
		switch entry := strings.TrimSpace(entry); {
		case entry == "*":
			return !slices.Contains(p.GrantedConfigKeys, plugindom.CapabilityAnyHost)
		case strings.HasPrefix(entry, "*."):
			return !slices.Contains(p.GrantedConfigKeys, plugindom.WildcardCapability(entry))
		}
		return false
	})
}

// fetchAllowlist is outboundDomains plus the hosts an administrator approved for
// p after it was installed. Those are read on every request, so an approval or a
// revocation applies at once, on every replica.
func (r *Runtime) fetchAllowlist(ctx context.Context, p plugindom.Plugin) []string {
	allowed := outboundDomains(p)
	if r.services.OutboundHosts == nil {
		return allowed
	}
	approved, err := r.services.OutboundHosts.ApprovedHosts(ctx, p.ID)
	if err != nil {
		// Fail closed: the manifest's hosts keep working, the others do not.
		r.log.Error("plugin: read approved outbound hosts", "plugin", p.Name, "error", err)
		return allowed
	}
	return append(allowed, approved...)
}

// matchesWildcard reports whether a "*.example.com" entry of allowed covers
// host, which must be canonical (netguard.CanonicalHost).
func matchesWildcard(allowed []string, host string) bool {
	return slices.ContainsFunc(allowed, func(entry string) bool {
		suffix, ok := plugindom.WildcardSuffix(entry)
		return ok && strings.HasSuffix(host, suffix)
	})
}

// registerOutboundHostRequestFunction registers paca.outbound_host_request,
// with which a plugin asks to call a host its manifest does not name.
//
//	Request:  {"host":"gitlab.example.com","reason":"..."}
//	Response: {"status":"pending"|"approved"} or {"error":"<msg>"}
func (r *Runtime) registerOutboundHostRequestFunction(b wazero.HostModuleBuilder, p plugindom.Plugin) {
	b.NewFunctionBuilder().
		WithGoModuleFunction(api.GoModuleFunc(func(ctx context.Context, m api.Module, stack []uint64) {
			reply := func(status, errText string) {
				ptrLen := writeJSONResult(ctx, m, struct {
					Status string `json:"status,omitempty"`
					Error  string `json:"error,omitempty"`
				}{status, errText})
				m.Memory().WriteUint32Le(uint32(stack[2]), uint32(ptrLen[0]))
				m.Memory().WriteUint32Le(uint32(stack[3]), uint32(ptrLen[1]))
			}

			reqBytes, err := readFromMemory(m, stack[0], stack[1])
			if err != nil {
				reply("", "outbound_host_request: read request: "+err.Error())
				return
			}
			var req struct {
				Host   string `json:"host"`
				Reason string `json:"reason"`
			}
			if err := json.Unmarshal(reqBytes, &req); err != nil {
				reply("", "outbound_host_request: decode request: "+err.Error())
				return
			}
			host, ok := plugindom.ParseOutboundHost(req.Host)
			if !ok {
				reply("", "outbound_host_request: "+plugindom.ErrOutboundHostInvalid.Error())
				return
			}
			// Nothing to ask for when the manifest already covers the host.
			if allowed := outboundDomains(p); manifestNamesHost(allowed, host) ||
				manifestAllowsAnyHost(allowed) || matchesWildcard(allowed, host) {
				reply(plugindom.OutboundHostApproved, "")
				return
			}
			if r.services.OutboundHosts == nil {
				reply("", "outbound_host_request: not available")
				return
			}
			status, err := r.services.OutboundHosts.Request(ctx, p.ID, host, req.Reason)
			switch {
			case errors.Is(err, plugindom.ErrOutboundHostLimit):
				reply("", "outbound_host_request: "+err.Error())
			case err != nil:
				r.log.Error("plugin: request outbound host", "plugin", p.Name, "error", err)
				reply("", "outbound_host_request: failed to record the request")
			default:
				reply(status, "")
			}
		}), []api.ValueType{api.ValueTypeI64, api.ValueTypeI64, api.ValueTypeI64, api.ValueTypeI64}, nil).
		Export("outbound_host_request")
}
