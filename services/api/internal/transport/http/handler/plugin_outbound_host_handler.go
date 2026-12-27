package handler

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/apierr"
	plugindom "github.com/Paca-AI/api/internal/domain/plugin"
	"github.com/Paca-AI/api/internal/transport/http/dto"
	"github.com/Paca-AI/api/internal/transport/http/presenter"
)

type outboundHostService interface {
	List(ctx context.Context) ([]plugindom.OutboundHost, error)
	Approve(ctx context.Context, pluginID uuid.UUID, host string) error
	Delete(ctx context.Context, pluginID uuid.UUID, host string) error
}

// PluginOutboundHostHandler serves the hosts plugins may call beyond the ones
// their manifests name.
type PluginOutboundHostHandler struct{ svc outboundHostService }

// NewPluginOutboundHostHandler creates a PluginOutboundHostHandler.
func NewPluginOutboundHostHandler(svc outboundHostService) *PluginOutboundHostHandler {
	return &PluginOutboundHostHandler{svc: svc}
}

// List handles GET /api/v1/admin/plugins/outbound-hosts.
func (h *PluginOutboundHostHandler) List(w http.ResponseWriter, r *http.Request) {
	hosts, err := h.svc.List(r.Context())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	items := make([]dto.PluginOutboundHostResponse, len(hosts))
	for i, host := range hosts {
		items[i] = dto.PluginOutboundHostResponse{
			PluginID:    host.PluginID.String(),
			PluginName:  host.PluginName,
			Host:        host.Host,
			Reason:      host.Reason,
			Status:      host.Status,
			RequestedAt: host.RequestedAt.UTC().Format(time.RFC3339),
		}
	}
	presenter.OK(w, r, dto.PluginOutboundHostListResponse{Hosts: items})
}

// Approve handles PUT /api/v1/admin/plugins/{pluginId}/outbound-hosts/{host}.
func (h *PluginOutboundHostHandler) Approve(w http.ResponseWriter, r *http.Request) {
	h.change(w, r, h.svc.Approve)
}

// Delete handles DELETE /api/v1/admin/plugins/{pluginId}/outbound-hosts/{host}.
func (h *PluginOutboundHostHandler) Delete(w http.ResponseWriter, r *http.Request) {
	h.change(w, r, h.svc.Delete)
}

func (h *PluginOutboundHostHandler) change(w http.ResponseWriter, r *http.Request, apply func(context.Context, uuid.UUID, string) error) {
	id, err := parsePluginID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	switch err := apply(r.Context(), id, chi.URLParam(r, "host")); {
	case errors.Is(err, plugindom.ErrOutboundHostInvalid):
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "enter a host name such as gitlab.example.com, without a scheme, port or path"))
	case errors.Is(err, plugindom.ErrOutboundHostNotFound):
		presenter.Error(w, r, apierr.New(apierr.CodePluginOutboundHostNotFound, "outbound host not found"))
	case errors.Is(err, plugindom.ErrNotFound):
		presenter.Error(w, r, apierr.New(apierr.CodePluginNotFound, "plugin not found"))
	case err != nil:
		presenter.Error(w, r, err)
	default:
		presenter.OK(w, r, nil)
	}
}
