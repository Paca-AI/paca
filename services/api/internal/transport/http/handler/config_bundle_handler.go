package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/apierr"
	bundledom "github.com/Paca-AI/api/internal/domain/configbundle"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
	configbundlesvc "github.com/Paca-AI/api/internal/service/configbundle"
	"github.com/Paca-AI/api/internal/transport/http/dto"
	"github.com/Paca-AI/api/internal/transport/http/middleware"
	"github.com/Paca-AI/api/internal/transport/http/presenter"
)

type configBundleAuthorizer interface {
	ListScoper
	Authorize(ctx context.Context, p iam.Principal, action, resource string, opts ...iam.AuthzOption) (iam.Result, error)
}

// ConfigBundleHandler serves the project configuration-bundle endpoints:
// exporting Agents and Automations as a paca.config/v1 file, and previewing or applying one.
type ConfigBundleHandler struct {
	svc   *configbundlesvc.Service
	authz configBundleAuthorizer
}

// NewConfigBundleHandler builds the handler on the bundle service.
func NewConfigBundleHandler(svc *configbundlesvc.Service) *ConfigBundleHandler {
	return &ConfigBundleHandler{svc: svc}
}

// WithAuthorizer lets the handler limit an export to what the caller may read,
// and require workflow write only when an applied bundle contains an
// Automation, so agent-only bundles keep working for roles without workflow
// permissions.
func (h *ConfigBundleHandler) WithAuthorizer(a configBundleAuthorizer) *ConfigBundleHandler {
	h.authz = a
	return h
}

func (h *ConfigBundleHandler) allowed(r *http.Request, projectID uuid.UUID, action iam.Action) (bool, error) {
	if h.authz == nil {
		return false, nil
	}
	p, err := middleware.IAMPrincipalFrom(r)
	if err != nil {
		return false, err
	}
	res, err := h.authz.Authorize(r.Context(), p, string(action), "project/"+projectID.String())
	if err != nil {
		return false, err
	}
	return res.Allowed, nil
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
	if h.authz == nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "authorization not configured"))
		return
	}
	// The route gate authorizes what the request names. What travels along
	// with it (dependent automations, the agents those target) is limited to
	// what the caller may read by these scopes, inside the queries.
	ctx, err := scopedContexts(r, h.authz, projectID,
		scopedRead{iam.ActionWorkflowsRead, "workflow"},
		scopedRead{iam.ActionAgentsRead, "agent"})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	b, err := h.svc.ExportBundle(ctx, projectID, configbundlesvc.ExportOptions{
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
	if bundleContainsAutomation(req.Bundle) {
		allowed, err := h.allowed(r, projectID, iam.ActionWorkflowsWrite)
		if err != nil {
			presenter.Error(w, r, err)
			return
		}
		if !allowed {
			presenter.Error(w, r, apierr.New(apierr.CodeForbidden, "insufficient permissions"))
			return
		}
	}
	res, err := h.svc.Apply(r.Context(), projectID, []byte(req.Bundle), importOptions(r, req))
	if err != nil {
		presenter.Error(w, r, bundleError(err))
		return
	}
	presenter.OK(w, r, res)
}

// PreviewN8nWorkflow handles POST /projects/:projectId/config-bundles/n8n/preview.
// It reports what the workflow would become; it never writes.
func (h *ConfigBundleHandler) PreviewN8nWorkflow(w http.ResponseWriter, r *http.Request) {
	projectID, in, ok := decodeN8nImport(w, r)
	if !ok {
		return
	}
	p, err := h.svc.PreviewN8n(r.Context(), projectID, in)
	if err != nil {
		presenter.Error(w, r, bundleError(err))
		return
	}
	presenter.OK(w, r, p)
}

// ApplyN8nWorkflow handles POST /projects/:projectId/config-bundles/n8n/apply.
// It re-runs the preview and creates one inactive Automation.
func (h *ConfigBundleHandler) ApplyN8nWorkflow(w http.ResponseWriter, r *http.Request) {
	projectID, in, ok := decodeN8nImport(w, r)
	if !ok {
		return
	}
	res, err := h.svc.ApplyN8n(r.Context(), projectID, in)
	if err != nil {
		presenter.Error(w, r, bundleError(err))
		return
	}
	presenter.OK(w, r, res)
}

func decodeN8nImport(w http.ResponseWriter, r *http.Request) (projectID uuid.UUID, in configbundlesvc.N8nImport, ok bool) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return projectID, in, false
	}
	var req dto.N8nImportRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return projectID, in, false
	}
	if req.Workflow == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "workflow is required"))
		return projectID, in, false
	}
	in = configbundlesvc.N8nImport{Workflow: []byte(req.Workflow), Name: req.Name}
	if actorID, _ := middleware.ActorIDFromContext(r.Context()); actorID != uuid.Nil {
		in.ActorID = &actorID
	}
	return projectID, in, true
}

func bundleContainsAutomation(raw string) bool {
	var doc struct {
		Resources []struct {
			Kind string `json:"kind"`
		} `json:"resources"`
	}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		return false
	}
	for _, resource := range doc.Resources {
		if resource.Kind == bundledom.KindAutomation {
			return true
		}
	}
	return false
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
	if errors.Is(err, configbundlesvc.ErrNotReady) || errors.Is(err, configbundlesvc.ErrAgentMemberUnresolved) {
		return apierr.New(apierr.CodeBadRequest, err.Error())
	}
	return err
}
