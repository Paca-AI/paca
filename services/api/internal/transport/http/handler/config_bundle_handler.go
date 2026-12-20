package handler

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/apierr"
	bundledom "github.com/Paca-AI/api/internal/domain/configbundle"
	configbundlesvc "github.com/Paca-AI/api/internal/service/configbundle"
	"github.com/Paca-AI/api/internal/transport/http/dto"
	"github.com/Paca-AI/api/internal/transport/http/middleware"
	"github.com/Paca-AI/api/internal/transport/http/presenter"
)

// ConfigBundleHandler serves the project configuration-bundle endpoints:
// exporting Agents and Automations as a paca.config/v1 file, and previewing or applying one.
type ConfigBundleHandler struct {
	svc *configbundlesvc.Service
}

// NewConfigBundleHandler builds the handler on the bundle service.
func NewConfigBundleHandler(svc *configbundlesvc.Service) *ConfigBundleHandler {
	return &ConfigBundleHandler{svc: svc}
}

// ExportAgents handles POST /projects/:projectId/config-bundles/export.
func (h *ConfigBundleHandler) ExportAgents(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.ConfigBundleExportRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	b, err := h.svc.ExportBundle(r.Context(), projectID, configbundlesvc.ExportOptions{
		AgentIDs: req.AgentIDs, AutomationIDs: req.AutomationIDs,
	})
	if err != nil {
		presenter.Error(w, r, bundleError(err))
		return
	}
	presenter.OK(w, r, b)
}

// PreviewBundle handles POST /projects/:projectId/config-bundles/preview.
// It validates the bundle and reports what an apply would do; it never
// writes.
func (h *ConfigBundleHandler) PreviewBundle(w http.ResponseWriter, r *http.Request) {
	projectID, req, ok := h.decodeImport(w, r)
	if !ok {
		return
	}
	p, err := h.svc.Preview(r.Context(), projectID, []byte(req.Bundle), importOptions(r, req))
	if err != nil {
		presenter.Error(w, r, bundleError(err))
		return
	}
	presenter.OK(w, r, p)
}

// ApplyBundle handles POST /projects/:projectId/config-bundles/apply. It
// re-runs the preview and writes the whole bundle in one transaction.
func (h *ConfigBundleHandler) ApplyBundle(w http.ResponseWriter, r *http.Request) {
	projectID, req, ok := h.decodeImport(w, r)
	if !ok {
		return
	}
	res, err := h.svc.Apply(r.Context(), projectID, []byte(req.Bundle), importOptions(r, req))
	if err != nil {
		presenter.Error(w, r, bundleError(err))
		return
	}
	presenter.OK(w, r, res)
}

func (h *ConfigBundleHandler) decodeImport(w http.ResponseWriter, r *http.Request) (projectID uuid.UUID, req dto.ConfigBundleImportRequest, ok bool) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return projectID, req, false
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return projectID, req, false
	}
	if req.Bundle == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "bundle is required"))
		return projectID, req, false
	}
	return projectID, req, true
}

func importOptions(r *http.Request, req dto.ConfigBundleImportRequest) configbundlesvc.ImportOptions {
	actorID, _ := middleware.ActorIDFromContext(r.Context())
	opts := configbundlesvc.ImportOptions{
		HandleOverrides:      req.HandleOverrides,
		RoleIDs:              req.RoleIDs,
		DefaultEnvironmentID: req.DefaultEnvironmentID,
	}
	if actorID != uuid.Nil {
		opts.ActorID = &actorID
	}
	return opts
}

// bundleError turns a bundle validation failure into a 400 with the field
// paths, and leaves any other error for the presenter's usual mapping.
func bundleError(err error) error {
	var be *bundledom.Error
	if errors.As(err, &be) {
		return apierr.New(apierr.CodeBadRequest, be.Error())
	}
	var bes bundledom.Errors
	if errors.As(err, &bes) {
		return apierr.New(apierr.CodeBadRequest, bes.Error())
	}
	if errors.Is(err, configbundlesvc.ErrNotReady) {
		return apierr.New(apierr.CodeBadRequest, err.Error())
	}
	return err
}
