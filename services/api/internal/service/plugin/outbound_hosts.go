package pluginsvc

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	plugindom "github.com/Paca-AI/api/internal/domain/plugin"
)

const (
	// maxPendingOutboundHosts bounds how many hosts one plugin can leave
	// waiting for an administrator.
	maxPendingOutboundHosts = 20
	maxOutboundReasonRunes  = 300
)

// OutboundHostService manages the hosts plugins may call beyond the ones their
// manifests name.
type OutboundHostService struct {
	repo    plugindom.OutboundHostRepository
	plugins plugindom.Repository
}

// NewOutboundHostService creates an OutboundHostService.
func NewOutboundHostService(repo plugindom.OutboundHostRepository, plugins plugindom.Repository) *OutboundHostService {
	return &OutboundHostService{repo: repo, plugins: plugins}
}

// List returns every plugin's requested and approved hosts.
func (s *OutboundHostService) List(ctx context.Context) ([]plugindom.OutboundHost, error) {
	return s.repo.List(ctx)
}

// ApprovedHosts returns the hosts an administrator approved for the plugin.
func (s *OutboundHostService) ApprovedHosts(ctx context.Context, pluginID uuid.UUID) ([]string, error) {
	return s.repo.ApprovedHosts(ctx, pluginID)
}

// Request records that the plugin asks to call host and returns whether it is
// pending or already approved. It grants nothing.
func (s *OutboundHostService) Request(ctx context.Context, pluginID uuid.UUID, host, reason string) (string, error) {
	host, ok := plugindom.ParseOutboundHost(host)
	if !ok {
		return "", plugindom.ErrOutboundHostInvalid
	}
	reason = strings.ToValidUTF8(strings.ReplaceAll(reason, "\x00", ""), "")
	if utf8.RuneCountInString(reason) > maxOutboundReasonRunes {
		reason = string([]rune(reason)[:maxOutboundReasonRunes])
	}
	return s.repo.Request(ctx, pluginID, host, reason, maxPendingOutboundHosts)
}

// Approve lets the plugin call host.
func (s *OutboundHostService) Approve(ctx context.Context, pluginID uuid.UUID, host string) error {
	host, ok := plugindom.ParseOutboundHost(host)
	if !ok {
		return plugindom.ErrOutboundHostInvalid
	}
	if _, err := s.plugins.FindByID(ctx, pluginID); err != nil {
		return err
	}
	return s.repo.Approve(ctx, pluginID, host)
}

// Delete rejects a requested host or revokes an approved one.
func (s *OutboundHostService) Delete(ctx context.Context, pluginID uuid.UUID, host string) error {
	return s.repo.Delete(ctx, pluginID, strings.ToLower(strings.TrimSpace(host)))
}
