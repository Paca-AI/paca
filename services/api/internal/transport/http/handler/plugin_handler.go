package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/Paca-AI/api/internal/apierr"
	plugindom "github.com/Paca-AI/api/internal/domain/plugin"
	projectdom "github.com/Paca-AI/api/internal/domain/project"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
	pluginrt "github.com/Paca-AI/api/internal/platform/plugin"
	jwttoken "github.com/Paca-AI/api/internal/platform/token"
	"github.com/Paca-AI/api/internal/transport/http/dto"
	"github.com/Paca-AI/api/internal/transport/http/middleware"
	"github.com/Paca-AI/api/internal/transport/http/presenter"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

type marketplaceFinder interface {
	List(ctx context.Context) (*pluginrt.MarketplaceCatalog, error)
	FindPlugin(ctx context.Context, name string) (*pluginrt.MarketplacePlugin, error)
}

type artifactInstaller interface {
	Install(ctx context.Context, item pluginrt.MarketplacePlugin, checkManifest func(plugindom.PluginManifest) error) (plugindom.PluginManifest, error)
	Uninstall(name string) error
	Backup(ctx context.Context, name string) (restore func() error, discard func(), err error)
}

// PluginHandler handles plugin management endpoints.
type PluginHandler struct {
	svc             plugindom.Service
	runtime         *pluginrt.Runtime
	memberRepo      projectdom.MemberRepository
	tokenManager    *jwttoken.Manager
	apiKeyAuth      middleware.APIKeyAuthenticator
	authorizer      *iam.Authorizer
	marketplace     marketplaceFinder
	installer       artifactInstaller
	migrationRunner *pluginrt.MigrationRunner
	pluginLocks     sync.Map
}

// lockPlugin serializes install, update and upgrade operations targeting the same
// plugin name so concurrent requests cannot interleave artifact writes.
func (h *PluginHandler) lockPlugin(name string) func() {
	v, _ := h.pluginLocks.LoadOrStore(name, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// NewPluginHandler creates a PluginHandler.
func NewPluginHandler(svc plugindom.Service, runtime *pluginrt.Runtime, memberRepo projectdom.MemberRepository) *PluginHandler {
	return &PluginHandler{svc: svc, runtime: runtime, memberRepo: memberRepo}
}

// WithRouteAuth wires authentication/authorization dependencies used for
// per-route plugin middleware policy enforcement.
func (h *PluginHandler) WithRouteAuth(
	tm *jwttoken.Manager,
	apiKeyAuth middleware.APIKeyAuthenticator,
	authorizer *iam.Authorizer,
) *PluginHandler {
	h.tokenManager = tm
	h.apiKeyAuth = apiKeyAuth
	h.authorizer = authorizer
	return h
}

// WithMarketplace wires marketplace dependencies onto the existing handler.
func (h *PluginHandler) WithMarketplace(
	marketplace *pluginrt.MarketplaceClient,
	installer *pluginrt.Installer,
	migrationRunner *pluginrt.MigrationRunner,
) *PluginHandler {
	if marketplace != nil {
		h.marketplace = marketplace
	} else {
		h.marketplace = nil
	}
	if installer != nil {
		h.installer = installer
	} else {
		h.installer = nil
	}
	h.migrationRunner = migrationRunner
	return h
}

// -------------------------------------------------------------------------
// PLUG-BE-10: Plugin management API
// -------------------------------------------------------------------------

// ListPlugins handles GET /api/v1/plugins.
func (h *PluginHandler) ListPlugins(w http.ResponseWriter, r *http.Request) {
	plugins, err := h.svc.ListPlugins(r.Context())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	pluginIDs := make([]uuid.UUID, 0, len(plugins))
	for _, p := range plugins {
		pluginIDs = append(pluginIDs, p.ID)
	}

	settingsByPlugin, err := h.svc.ListExtensionSettingsForPlugins(r.Context(), pluginIDs)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	items := make([]dto.PluginResponse, 0, len(plugins))
	for _, p := range plugins {
		item := dto.PluginResponseFromEntityWithSettings(p, settingsByPlugin[p.ID])
		item.PendingConfigKeys = h.svc.PendingConfigKeys(p.Name, p.Manifest, p.GrantedConfigKeys)
		item.LegacyPermissions = p.Manifest.Backend != nil && h.runtime.UsesLegacyPermissions(r.Context(), p.Name)
		items = append(items, item)
	}
	presenter.OK(w, r, dto.PluginListResponse{Plugins: items})
}

// InstallPlugin handles POST /api/v1/admin/plugins.
func (h *PluginHandler) InstallPlugin(w http.ResponseWriter, r *http.Request) {
	var req dto.InstallPluginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, err.Error()))
		return
	}
	if req.Name == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "plugin name is required"))
		return
	}
	if req.Version == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "version is required"))
		return
	}
	plugin, err := h.svc.InstallPlugin(r.Context(), plugindom.InstallInput{
		Name:     req.Name,
		Version:  req.Version,
		Manifest: req.Manifest,
		Enabled:  req.Enabled,

		ApprovedConfigKeys: req.ApprovedConfigKeys,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	onFailure := func() { _ = h.svc.DeletePlugin(r.Context(), plugin.ID) }
	if !h.runMigrationsAndLoad(w, r, plugin, onFailure) {
		return
	}

	presenter.Created(w, r, dto.PluginResponseFromEntity(plugin))
}

// runMigrationsAndLoad runs any pending migrations for plugin and, if it is
// enabled, loads it into the WASM runtime. On failure it invokes onFailure
// (used by callers to roll back whatever they just persisted), writes the
// error response, and returns false; returns true on success.
func (h *PluginHandler) runMigrationsAndLoad(w http.ResponseWriter, r *http.Request, plugin *plugindom.Plugin, onFailure func()) bool {
	if h.migrationRunner != nil {
		if err := h.migrationRunner.Run(r.Context(), plugin.Name); err != nil {
			onFailure()
			presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "failed to run plugin migrations: "+err.Error()))
			return false
		}
	}

	if plugin.Enabled && h.runtime != nil {
		if err := h.runtime.Load(r.Context(), *plugin); err != nil {
			onFailure()
			presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "failed to load plugin runtime: "+err.Error()))
			return false
		}
	}

	return true
}

// ListMarketplacePlugins handles GET /api/v1/admin/plugins/marketplace.
func (h *PluginHandler) ListMarketplacePlugins(w http.ResponseWriter, r *http.Request) {
	if h.marketplace == nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "marketplace not configured"))
		return
	}

	catalog, err := h.marketplace.List(r.Context())
	if err != nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "failed to fetch marketplace catalog"))
		return
	}

	presenter.OK(w, r, dto.MarketplacePluginListResponseFromCatalog(catalog))
}

// InstallMarketplacePlugin handles POST /api/v1/admin/plugins/marketplace/install.
func (h *PluginHandler) InstallMarketplacePlugin(w http.ResponseWriter, r *http.Request) {
	if h.marketplace == nil || h.installer == nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "marketplace installer not configured"))
		return
	}

	var req dto.InstallMarketplacePluginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, err.Error()))
		return
	}

	unlock := h.lockPlugin(req.Name)
	defer unlock()

	// Refuse a plugin that is already installed before any download.
	// Install writes over the live plugin's folders, and the cleanup below
	// deletes every file under the plugin's name. A repeated request (a
	// double click, a retry, a second tab) would otherwise leave the
	// existing plugin registered with no files. Upgrades go through
	// UpgradeMarketplacePlugin.
	installed, err := h.svc.ListPlugins(r.Context())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if pluginNamed(installed, req.Name) {
		presenter.Error(w, r, apierr.New(apierr.CodePluginNameTaken, "plugin is already installed"))
		return
	}

	entry, err := h.marketplace.FindPlugin(r.Context(), req.Name)
	if err != nil {
		if err == pluginrt.ErrMarketplacePluginNotFound {
			presenter.Error(w, r, apierr.New(apierr.CodePluginNotFound, "plugin not found in marketplace"))
			return
		}
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "failed to resolve marketplace plugin: "+err.Error()))
		return
	}

	// Both checks run before any file is written.
	manifest, err := h.installer.Install(r.Context(), *entry, func(m plugindom.PluginManifest) error {
		if err := h.svc.CheckHostCompatibility(m); err != nil {
			return err
		}
		return h.svc.CheckPermissions(entry.Name, m, nil, req.ApprovedConfigKeys)
	})
	if err != nil {
		presenter.Error(w, r, installArtifactsError(err))
		return
	}

	// Ensure downloaded artifacts are cleaned up if any subsequent step fails.
	pluginName := entry.Name
	success := false
	defer func() {
		if !success {
			if uninstallErr := h.installer.Uninstall(pluginName); uninstallErr != nil {
				slog.Error("failed to clean up plugin artifacts after install failure", "name", pluginName, "error", uninstallErr)
			}
		}
	}()

	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}

	pl, err := h.svc.InstallPlugin(r.Context(), plugindom.InstallInput{
		Name:     entry.Name,
		Version:  entry.Version,
		Manifest: manifest,
		Enabled:  enabled,

		ApprovedConfigKeys: req.ApprovedConfigKeys,
	})
	if err != nil {
		if h.isRegistered(r, pluginName) {
			// A concurrent install of the same plugin registered it after
			// the check above (it then fails here on the plugin's IAM
			// actions or its unique name). The files now belong to that
			// install, so leave them in place.
			success = true
		}
		presenter.Error(w, r, err)
		return
	}

	onFailure := func() { _ = h.svc.DeletePlugin(r.Context(), pl.ID) }
	if !h.runMigrationsAndLoad(w, r, pl, onFailure) {
		return
	}

	success = true
	presenter.Created(w, r, dto.PluginResponseFromEntity(pl))
}

func pluginNamed(plugins []*plugindom.Plugin, name string) bool {
	for _, p := range plugins {
		if p.Name == name {
			return true
		}
	}
	return false
}

// isRegistered reports whether a plugin with this name is in the registry.
// A lookup error fails closed (returns true) so cleanup does not delete
// artifacts that may belong to a concurrent install.
func (h *PluginHandler) isRegistered(r *http.Request, name string) bool {
	plugins, err := h.svc.ListPlugins(r.Context())
	if err != nil {
		slog.Warn("failed to check plugin registry before artifact cleanup; keeping files", "name", name, "error", err)
		return true
	}
	return pluginNamed(plugins, name)
}

// findPlugin returns the installed plugin with this ID.
func (h *PluginHandler) findPlugin(ctx context.Context, id uuid.UUID) (*plugindom.Plugin, error) {
	plugins, err := h.svc.ListPlugins(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range plugins {
		if p.ID == id {
			return p, nil
		}
	}
	return nil, apierr.New(apierr.CodePluginNotFound, "plugin not found")
}

// UpdatePlugin handles PATCH /api/v1/admin/plugins/:pluginId.
func (h *PluginHandler) UpdatePlugin(w http.ResponseWriter, r *http.Request) {
	id, err := parsePluginID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.UpdatePluginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, err.Error()))
		return
	}

	// Updating reads the record, works out the new one and writes all of it
	// back, so two at once could drop a key the other had just granted. Hold the
	// same per-plugin lock as install and upgrade.
	named, err := h.findPlugin(r.Context(), id)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	unlock := h.lockPlugin(named.Name)
	defer unlock()

	// Capture the pre-update state, under the lock, so we can roll the DB record
	// back if migrations or the runtime reload fail below.
	previous, err := h.findPlugin(r.Context(), id)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	plugin, err := h.svc.UpdatePlugin(r.Context(), id, plugindom.UpdateInput{
		Version:  req.Version,
		Manifest: req.Manifest,
		Enabled:  req.Enabled,

		ApprovedConfigKeys: req.ApprovedConfigKeys,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	rollback := func(reason, msg string) {
		if _, rollbackErr := h.svc.UpdatePlugin(r.Context(), id, plugindom.UpdateInput{
			Version:  &previous.Version,
			Manifest: &previous.Manifest,
			Enabled:  &previous.Enabled,

			RestoreGrantedKeys: &previous.GrantedConfigKeys,
		}); rollbackErr != nil {
			slog.Error("plugin update: failed to roll back DB record", "name", previous.Name, "reason", reason, "error", rollbackErr)
		}
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, msg))
	}

	if h.migrationRunner != nil {
		if err := h.migrationRunner.Run(r.Context(), plugin.Name); err != nil {
			rollback("migration failure", "failed to run plugin migrations: "+err.Error())
			return
		}
	}

	if h.runtime != nil {
		if plugin.Enabled {
			if err := h.runtime.Load(r.Context(), *plugin); err != nil {
				// Best-effort: restore the previously-loaded version/state in the
				// runtime so it doesn't keep serving the now-rolled-back plugin.
				if previous.Enabled {
					if rollbackErr := h.runtime.Load(r.Context(), *previous); rollbackErr != nil {
						slog.Error("plugin update: failed to roll back runtime", "name", previous.Name, "error", rollbackErr)
					}
				} else {
					h.runtime.Unload(r.Context(), previous.Name)
				}
				rollback("runtime reload failure", "failed to reload plugin runtime: "+err.Error())
				return
			}
		} else {
			h.runtime.Unload(r.Context(), plugin.Name)
		}
	}

	presenter.OK(w, r, dto.PluginResponseFromEntity(plugin))
}

// UpgradeMarketplacePlugin handles POST /api/v1/admin/plugins/:pluginId/upgrade.
// It fetches the latest version from the marketplace catalog, validates that the
// marketplace version is strictly newer than the installed version and that the
// host satisfies the new manifest's minCoreVersion, downloads and replaces all
// artifacts, runs any new migrations, updates the DB record, and reloads the
// plugin in the WASM runtime.
func (h *PluginHandler) UpgradeMarketplacePlugin(w http.ResponseWriter, r *http.Request) {
	if h.marketplace == nil || h.installer == nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "marketplace installer not configured"))
		return
	}

	id, err := parsePluginID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	// The body is optional: only an upgrade that asks for more needs one.
	var req dto.UpgradeMarketplacePluginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, err.Error()))
		return
	}

	// Resolve the installed plugin record.
	plugins, err := h.svc.ListPlugins(r.Context())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var installed *plugindom.Plugin
	for _, p := range plugins {
		if p.ID == id {
			installed = p
			break
		}
	}
	if installed == nil {
		presenter.Error(w, r, apierr.New(apierr.CodePluginNotFound, "plugin not found"))
		return
	}

	unlock := h.lockPlugin(installed.Name)
	defer unlock()

	// Re-read the installed record under the per-plugin lock so a concurrent
	// upgrade or delete is reflected before comparing versions or writing files.
	plugins, err = h.svc.ListPlugins(r.Context())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	installed = nil
	for _, p := range plugins {
		if p.ID == id {
			installed = p
			break
		}
	}
	if installed == nil {
		presenter.Error(w, r, apierr.New(apierr.CodePluginNotFound, "plugin not found"))
		return
	}

	// Look up the marketplace entry by the plugin's reverse-DNS name.
	entry, err := h.marketplace.FindPlugin(r.Context(), installed.Name)
	if err != nil {
		if err == pluginrt.ErrMarketplacePluginNotFound {
			presenter.Error(w, r, apierr.New(apierr.CodePluginNotFound, "plugin not found in marketplace"))
			return
		}
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "failed to resolve marketplace plugin: "+err.Error()))
		return
	}

	// Enforce semver ordering: refuse no-ops and downgrades.
	cmp, err := plugindom.CompareSemver(entry.Version, installed.Version)
	if err != nil {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "version comparison failed: "+err.Error()))
		return
	}
	switch {
	case cmp == 0:
		presenter.Error(w, r, apierr.New(apierr.CodePluginAlreadyUpToDate, "plugin is already up to date"))
		return
	case cmp < 0:
		presenter.Error(w, r, apierr.New(apierr.CodePluginDowngradeNotAllowed, "marketplace version is older than installed version"))
		return
	}

	// Snapshot the currently installed files before overwriting them so a
	// failed migration, runtime reload, or DB update restores the previous
	// artifacts instead of deleting the plugin's files.
	restoreBackup, discardBackup, err := h.installer.Backup(r.Context(), installed.Name)
	if err != nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "failed to back up installed plugin artifacts: "+err.Error()))
		return
	}
	defer discardBackup()

	// Download and overwrite existing artifacts. CheckHostCompatibility and the
	// version check run inside Install, before any live files are touched.
	var versionMismatchErr error
	checkManifest := func(m plugindom.PluginManifest) error {
		if err := h.svc.CheckHostCompatibility(m); err != nil {
			return err
		}
		if m.Version != entry.Version {
			versionMismatchErr = apierr.New(
				apierr.CodeBadRequest,
				fmt.Sprintf(
					"downloaded plugin manifest version %q does not match marketplace version %q",
					m.Version,
					entry.Version,
				),
			)
			return versionMismatchErr
		}
		return h.svc.CheckPermissions(installed.Name, m, installed.GrantedConfigKeys, req.ApprovedConfigKeys)
	}
	manifest, err := h.installer.Install(r.Context(), *entry, checkManifest)
	if err != nil {
		if versionMismatchErr != nil {
			presenter.Error(w, r, versionMismatchErr)
			return
		}
		presenter.Error(w, r, installArtifactsError(err))
		return
	}

	restoreArtifacts := func(reason string) {
		if restoreErr := restoreBackup(); restoreErr != nil {
			slog.Error("plugin upgrade: failed to restore previous artifacts", "name", installed.Name, "reason", reason, "error", restoreErr)
		}
	}

	// Capture the currently persisted plugin state so we can delay DB writes
	// until the upgraded runtime is active and best-effort roll back on failure.
	plugins, err = h.svc.ListPlugins(r.Context())
	if err != nil {
		restoreArtifacts("state lookup failure")
		presenter.Error(w, r, err)
		return
	}

	var current *plugindom.Plugin
	for i := range plugins {
		if plugins[i].ID == id {
			current = plugins[i]
			break
		}
	}
	if current == nil {
		restoreArtifacts("missing plugin state")
		presenter.Error(w, r, apierr.New(apierr.CodePluginNotFound, "plugin not found"))
		return
	}

	// Run any new migrations introduced by the upgraded version (idempotent).
	if h.migrationRunner != nil {
		if err := h.migrationRunner.Run(r.Context(), installed.Name); err != nil {
			restoreArtifacts("migration failure")
			presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "failed to run plugin migrations: "+err.Error()))
			return
		}
	}

	newVersion := entry.Version

	// Reload the WASM runtime with the new binary before persisting the new
	// version so the DB only advances once the upgraded module is actually live.
	runtimePlugin := *current
	runtimePlugin.Version = newVersion
	runtimePlugin.Manifest = manifest
	runtimePlugin.GrantedConfigKeys, _ = manifest.ResolveCapabilities(current.GrantedConfigKeys, req.ApprovedConfigKeys)
	if runtimePlugin.Enabled && h.runtime != nil {
		if err := h.runtime.Load(r.Context(), runtimePlugin); err != nil {
			restoreArtifacts("runtime reload failure")
			slog.Error("plugin upgrade: failed to reload runtime", "name", runtimePlugin.Name, "error", err)
			presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "artifacts upgraded but runtime reload failed: "+err.Error()))
			return
		}
	}

	// Persist the new version and manifest only after migrations and runtime
	// reload succeed.
	updated, err := h.svc.UpdatePlugin(r.Context(), id, plugindom.UpdateInput{
		Version:  &newVersion,
		Manifest: &manifest,

		ApprovedConfigKeys: req.ApprovedConfigKeys,
	})
	if err != nil {
		restoreArtifacts("db update failure")
		if current.Enabled && h.runtime != nil {
			if rollbackErr := h.runtime.Load(r.Context(), *current); rollbackErr != nil {
				slog.Error("plugin upgrade: failed to roll back runtime after DB update failure", "name", current.Name, "error", rollbackErr)
			}
		}
		presenter.Error(w, r, err)
		return
	}

	presenter.OK(w, r, dto.PluginResponseFromEntity(updated))
}

// DeletePlugin handles DELETE /api/v1/admin/plugins/:pluginId.
func (h *PluginHandler) DeletePlugin(w http.ResponseWriter, r *http.Request) {
	id, err := parsePluginID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	var pluginName string
	if h.runtime != nil || h.installer != nil {
		plugins, err := h.svc.ListPlugins(r.Context())
		if err != nil {
			presenter.Error(w, r, err)
			return
		}
		for _, p := range plugins {
			if p.ID == id {
				pluginName = p.Name
				break
			}
		}
	}

	if err := h.svc.DeletePlugin(r.Context(), id); err != nil {
		presenter.Error(w, r, err)
		return
	}
	if h.runtime != nil && pluginName != "" {
		h.runtime.Unload(r.Context(), pluginName)
	}
	if h.installer != nil && pluginName != "" {
		if err := h.installer.Uninstall(pluginName); err != nil {
			// Log but don't fail the request — the DB record is already gone.
			slog.Error("failed to uninstall plugin artifacts", "name", pluginName, "error", err)
		}
	}
	presenter.NoContent(w)
}

// -------------------------------------------------------------------------
// PLUG-BE-11: Plugin extension setting endpoint (admin-only)
// -------------------------------------------------------------------------

// UpdateExtensionSetting handles PATCH /api/v1/admin/plugin-extension-settings.
// Only the super admin may call this endpoint.
func (h *PluginHandler) UpdateExtensionSetting(w http.ResponseWriter, r *http.Request) {
	var req dto.UpdatePluginExtensionSettingRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, err.Error()))
		return
	}
	if req.PluginID == uuid.Nil {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "plugin_id is required"))
		return
	}
	if req.ExtensionPoint == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "extension_point is required"))
		return
	}

	setting, err := h.svc.UpdateExtensionSetting(r.Context(), plugindom.UpdateExtensionSettingInput{
		PluginID:       req.PluginID,
		ExtensionPoint: req.ExtensionPoint,
		Settings:       req.Settings,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.PluginExtensionSettingFromEntity(setting))
}

// -------------------------------------------------------------------------
// PLUG-BE-08: Plugin route proxy
// -------------------------------------------------------------------------

// ProxyRequest handles any request under
// /api/v1/plugins/:pluginId/* and dispatches it to the
// matching plugin's HandleRequest WASM export.
func (h *PluginHandler) ProxyRequest(w http.ResponseWriter, r *http.Request) {
	// Set before anything can write, so no response from this route lacks them.
	setPluginResponseSecurityHeaders(w)

	if h.runtime == nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "plugin runtime not available"))
		return
	}

	pluginID := chi.URLParam(r, "pluginId")

	// Validate that the plugin exists and is enabled.
	plugin, err := h.svc.ListPlugins(r.Context())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var found *plugindom.Plugin
	for _, p := range plugin {
		if p.Name == pluginID && p.Enabled {
			found = p
			break
		}
	}
	if found == nil || found.Manifest.Backend == nil {
		presenter.Error(w, r, apierr.New(apierr.CodePluginNotFound, "plugin not found or disabled"))
		return
	}

	// The full sub-path after /plugins/:pluginId/ is captured by the wildcard param.
	// Plugins may embed /projects/:projectId/ within this path at their own discretion.
	subPath := chi.URLParam(r, "*")
	if subPath == "" {
		subPath = "/"
	}

	// A plugin's internal routes (a Git provider's /_git/* operations) are for
	// core code only, which reaches them through Runtime.CallInternal. A route
	// with no manifest declaration carries no auth policy, so without this the
	// proxy would run them for anyone, signed in or not. Answered exactly like a
	// route that does not exist.
	if isInternalPluginPath(subPath) {
		presenter.Error(w, r, apierr.New(apierr.CodePluginNotFound, "plugin route not found"))
		return
	}

	route, pathParams := matchPluginRoute(found.Manifest.Backend.Routes, r.Method, subPath)
	// Fail closed: a path with no manifest route carries no auth policy, so it
	// must never reach the plugin's WASM router. The plugin SDK normalises
	// paths (e.g. strips a leading /projects/{id}) and retries its own route
	// match, which would let a project-prefixed variant of a gated global route
	// (/projects/x/admin/config) skip the policy of /admin/config.
	if route == nil {
		presenter.Error(w, r, apierr.New(apierr.CodePluginNotFound, "plugin route not found"))
		return
	}
	// The SDK retries with a leading /projects/{id} stripped. If the prefixed
	// path matched one declared route (e.g. a catch-all) but its stripped form
	// is a different declared route, the plugin would run that second route
	// under the first one's policy. Refuse the ambiguity at the host.
	if rest, ok := stripProjectPrefix(subPath); ok {
		if stripped, _ := matchPluginRoute(found.Manifest.Backend.Routes, r.Method, rest); stripped != nil && stripped != route {
			presenter.Error(w, r, apierr.New(apierr.CodePluginNotFound, "plugin route not found"))
			return
		}
	}
	var mwOK bool
	r, mwOK = h.applyPluginRouteMiddlewares(w, r, found.ID.String(), route, pathParams)
	if !mwOK {
		return
	}

	// Determine whether the route requires project-member resolution and which
	// path-param holds the project UUID (configurable via manifest; defaults to
	// "projectId" when not specified).
	resolveProjectMember, projectParamName := projectMemberParam(route)

	// Build caller identity from JWT claims.
	claims := middleware.ClaimsFrom(r)
	callerID := ""
	userIDStr := ""
	callerRole := ""
	// The kind of the authenticated account, so the runtime's permission_check
	// judges the caller as the same principal the router's gates do.
	accountKind := ""
	principal, authenticated := middleware.PrincipalFrom(r)
	if authenticated {
		accountKind = string(principal.Kind)
	}
	if claims != nil && authenticated {
		callerRole = claims.Role
		// Plugins receive the account id as "user_id" (the wire name predates
		// service accounts and agents); keep that field for compatibility.
		userIDStr = principal.AccountID.String()

		// Resolve project member only when the route's manifest explicitly declares
		// project-scoped permission enforcement.  Plugin routes that don't carry a
		// requireActions(scope=project) middleware won't incur a DB lookup, and
		// plugins that choose a non-standard path structure are not forced to embed
		// :projectId at any particular position.
		if resolveProjectMember {
			if projectIDStr := pathParams[projectParamName]; projectIDStr != "" {
				if h.memberRepo == nil {
					presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "plugin member resolver not available"))
					return
				}
				projectID, err := uuid.Parse(projectIDStr)
				if err != nil {
					presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "invalid projectId in path"))
					return
				}
				member, err := h.memberRepo.FindMember(r.Context(), projectID, principal.AccountID)
				if err != nil {
					// API-key-authenticated callers (a service account or an agent)
					// may hold workspace-wide permissions without being a project member.
					// The requireActions check above already passed, so proceed with
					// an empty callerID rather than failing on the membership.
					if !middleware.IsAPIKeyAuth(r) {
						presenter.Error(w, r, membershipRequiredError(err))
						return
					}
				} else {
					callerID = member.ID.String()
				}
			}
		}
	}

	headers := sanitizePluginRequestHeaders(r.Header, routeUsesHostAuth(h.routeMiddlewares(route)), h.tokenManager)

	// Build flattened query-param map (first value per key), same convention
	// as headers above.
	rawQuery := r.URL.Query()
	query := make(map[string]string, len(rawQuery))
	for k, vs := range rawQuery {
		if len(vs) > 0 {
			query[k] = vs[0]
		}
	}

	// Measure the envelope's exact overhead for this request (everything but
	// the body) before reading the body, so the size cap accounts for the
	// real headers/query/path instead of a guessed constant — those vary a
	// lot in practice (large cookies, forwarded headers, long query strings).
	envelopeProbe := &pluginrt.HTTPRequest{
		Method:      r.Method,
		Path:        subPath,
		Query:       query,
		ProjectID:   pathParams[projectParamName],
		CallerID:    callerID,
		UserID:      userIDStr,
		CallerRole:  callerRole,
		AccountKind: accountKind,
		Headers:     headers,
	}
	probeBytes, err := json.Marshal(envelopeProbe)
	if err != nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "failed to serialise request"))
		return
	}

	// Read request body, capped so an oversized body can never reach the
	// plugin's WASM memory (see Runtime.HandleRequest for why that matters).
	// MaxHTTPBodyBytes (not MaxRequestBodyBytes) is used here because the raw
	// body is base64-encoded and wrapped in the JSON envelope above before it
	// reaches the runtime's own size check — using the same limit for both
	// would let a body the HTTP layer accepts still get rejected downstream.
	maxBody := h.runtime.MaxHTTPBodyBytes(int64(len(probeBytes)))
	if maxBody < 0 {
		presenter.Error(w, r, apierr.New(apierr.CodePayloadTooLarge,
			"request headers/path/query leave no room for a body under the plugin payload limit"))
		return
	}
	if maxBody > 0 {
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	}
	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			presenter.Error(w, r, apierr.New(apierr.CodePayloadTooLarge,
				fmt.Sprintf("request body exceeds the %d byte limit", maxBytesErr.Limit)))
			return
		}
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "failed to read request body"))
		return
	}

	req := &pluginrt.HTTPRequest{
		Method:      r.Method,
		Path:        subPath,
		Query:       query,
		ProjectID:   pathParams[projectParamName],
		CallerID:    callerID,
		UserID:      userIDStr,
		CallerRole:  callerRole,
		AccountKind: accountKind,
		Headers:     headers,
		Body:        bodyBytes,
	}

	// Attach request to context for HTTP host functions.
	reqCtx := pluginrt.WithPluginRequest(r.Context(), req)

	reqBytes, err := json.Marshal(req)
	if err != nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "failed to serialise request"))
		return
	}

	respBytes, err := h.runtime.HandleRequest(reqCtx, pluginID, reqBytes)
	if err != nil {
		if errors.Is(err, pluginrt.ErrPayloadTooLarge) {
			presenter.Error(w, r, apierr.New(apierr.CodePayloadTooLarge, "request payload too large"))
			return
		}
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "plugin execution error: "+err.Error()))
		return
	}

	// Parse the plugin response envelope. The current SDK returns:
	// {"status": number, "headers": object, "body": base64-bytes}
	var pluginResp struct {
		Status  int               `json:"status"`
		Headers map[string]string `json:"headers"`
		Body    []byte            `json:"body"`
	}
	if err := json.Unmarshal(respBytes, &pluginResp); err != nil {
		// Fallback: send raw bytes as JSON.
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(respBytes)
		return
	}

	statusCode := pluginResp.Status
	if statusCode == 0 {
		statusCode = http.StatusOK
	}

	contentType := ""
	if pluginResp.Headers != nil {
		contentType = pluginResp.Headers["Content-Type"]
		if contentType == "" {
			contentType = pluginResp.Headers["content-type"]
		}
	}
	if contentType == "" {
		contentType = "application/json"
	}

	writePluginResponseHeaders(w, pluginResp.Headers)

	w.Header().Set("Content-Type", inertContentType(contentType))
	w.WriteHeader(statusCode)
	_, _ = w.Write(pluginResp.Body)
}

func (h *PluginHandler) applyPluginRouteMiddlewares(w http.ResponseWriter, r *http.Request, pluginID string, route *plugindom.PluginRoute, pathParams map[string]string) (*http.Request, bool) {
	for _, mw := range h.routeMiddlewares(route) {
		name := strings.ToLower(strings.TrimSpace(mw.Name))
		switch name {
		case "authn":
			if h.tokenManager == nil {
				presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "plugin route auth middleware is not configured"))
				return r, false
			}
			var ok bool
			r, ok = middleware.EnforceAuthn(w, r, h.tokenManager, h.apiKeyAuth)
			if !ok {
				return r, false
			}
		case "optionalauthn":
			if h.tokenManager == nil {
				presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "plugin route auth middleware is not configured"))
				return r, false
			}
			var ok bool
			r, ok = middleware.EnforceOptionalAuthn(w, r, h.tokenManager, h.apiKeyAuth)
			if !ok {
				return r, false
			}
		case "requirefreshpassword":
			var ok bool
			r, ok = middleware.EnforceFreshPassword(w, r)
			if !ok {
				return r, false
			}
		case "requirejwtauth":
			if !middleware.EnforceJWTAuth(w, r) {
				return r, false
			}
		case "requirepermissions":
			// Fail closed on a manifest stored before requireActions
			// (Validate rejects it at install; migration 000065 converts
			// stored manifests).
			presenter.Error(w, r, apierr.New(apierr.CodeInternalError, plugindom.ErrRequirePermissionsUnsupported.Error()))
			return r, false
		case "requireactions":
			if h.authorizer == nil {
				presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "plugin route authorization middleware is not configured"))
				return r, false
			}
			if len(mw.Actions) == 0 {
				presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "plugin route requireActions requires at least one action"))
				return r, false
			}
			// Every action must be allowed (AND). A built-in action is
			// checked on project/<id> for a project-scoped route (when the
			// path carries the project), otherwise on its platform root. A
			// plugin's own action is checked on this plugin inside the
			// project, project/<id>/plugin/<pluginID>, so a role can grant
			// it in one project only (or, with no project, on the platform
			// resource plugin/<pluginID>, which platform-wide grants
			// (plugin/*) cover).
			scope := strings.ToLower(strings.TrimSpace(mw.Scope))
			projectParam := ""
			switch scope {
			case "", "global":
				// keep global scope
			case "project":
				projectParam = strings.TrimSpace(mw.ProjectParam)
				if projectParam == "" {
					projectParam = "projectId"
				}
			default:
				presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "plugin route requireActions has invalid scope"))
				return r, false
			}
			resource := func(action string) (string, error) {
				if projectParam != "" {
					if v := pathParams[projectParam]; v != "" {
						id, err := uuid.Parse(v)
						if err != nil {
							return "", apierr.New(apierr.CodeBadRequest, "invalid project id")
						}
						if !iam.IsBuiltinAction(action) {
							return iam.PluginProjectResource(id.String(), pluginID), nil
						}
						return "project/" + id.String(), nil
					}
				}
				if root := iam.PlatformRootFor(action); root != "" {
					return root, nil
				}
				return "plugin/" + pluginID, nil
			}
			checks := make([]middleware.ActionCheck, 0, len(mw.Actions))
			for _, a := range mw.Actions {
				action := a
				checks = append(checks, middleware.ActionCheck{Action: iam.Action(action), Resource: func(*http.Request) (string, error) {
					return resource(action)
				}})
			}
			if !middleware.EnforceActions(w, r, h.authorizer, checks...) {
				return r, false
			}
		default:
			presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "plugin route uses unsupported middleware: "+mw.Name))
			return r, false
		}
	}

	return r, true
}

// stripProjectPrefix mirrors the plugin SDK's normalisation: a leading
// /projects/{id} is removed and the remainder (with a leading slash) returned.
func stripProjectPrefix(path string) (string, bool) {
	segs := splitPathSegments(path)
	if len(segs) < 3 || !strings.EqualFold(segs[0], "projects") {
		return "", false
	}
	return "/" + strings.Join(segs[2:], "/"), true
}

func (h *PluginHandler) routeMiddlewares(route *plugindom.PluginRoute) []plugindom.PluginRouteMiddleware {
	if route == nil {
		// Unreachable from ProxyRequest, which rejects unmatched paths before
		// dispatch. Fail closed (authenticated-only) if that ever changes.
		// Deliberately kept: removing it would reopen GHSA-rpcg-5h3x-p743.
		return []plugindom.PluginRouteMiddleware{{Name: "authn"}, {Name: "requireFreshPassword"}}
	}

	// Distinguish omitted (nil) vs explicit empty list:
	// nil -> apply default policy, [] -> no middlewares.
	if route.Middlewares != nil {
		return route.Middlewares
	}
	if route.Public {
		return nil
	}

	// Default policy for a route that exists in the manifest but didn't
	// declare its own middlewares: authenticated callers only (authn + a
	// fresh password). Every route in every audited first-party plugin
	// declares its own middlewares explicitly, so this default is never
	// actually exercised today — it exists so the next plugin/route that
	// forgets to declare one is not reachable anonymously (the previous
	// default's optionalAuthn made that mistake invisible). It applies no
	// action check: authorization (requireActions) must be declared
	// explicitly in the route's middlewares list — there is no sensible
	// universal default for which action an arbitrary future route should
	// require.
	return []plugindom.PluginRouteMiddleware{
		{Name: "authn"},
		{Name: "requireFreshPassword"},
	}
}

func routeUsesHostAuth(mws []plugindom.PluginRouteMiddleware) bool {
	for _, mw := range mws {
		switch strings.ToLower(strings.TrimSpace(mw.Name)) {
		case "authn", "optionalauthn":
			return true
		}
	}
	return false
}

func splitAuthHeader(val string) (scheme, credential string, ok bool) {
	trimmed := strings.TrimSpace(val)
	idx := strings.IndexAny(trimmed, " \t")
	if idx <= 0 {
		return "", "", false
	}
	return trimmed[:idx], strings.TrimSpace(trimmed[idx+1:]), true
}

func isPacaAuthorizationHeader(val string, tm *jwttoken.Manager) bool {
	scheme, cred, ok := splitAuthHeader(val)
	if !ok {
		return false
	}
	if strings.EqualFold(scheme, "apikey") {
		return true
	}
	if strings.EqualFold(scheme, "bearer") {
		if strings.HasPrefix(cred, "ory_at_") || strings.HasPrefix(cred, "paca_") {
			return true
		}
		if tm != nil && cred != "" {
			if _, err := tm.Verify(cred); err == nil {
				return true
			}
		}
	}
	return false
}

// sanitizePluginRequestHeaders flattens incoming request headers for the WASM
// guest while stripping host authentication credentials that plugins must never
// observe (cookies carrying HttpOnly tokens, API keys, proxy auth, and
// Authorization on host-authenticated routes or carrying Paca credentials).
func sanitizePluginRequestHeaders(raw http.Header, stripAuthorization bool, tm *jwttoken.Manager) map[string]string {
	headers := make(map[string]string, len(raw))
	for k, vs := range raw {
		if len(vs) == 0 {
			continue
		}
		switch strings.ToLower(k) {
		case "cookie", "x-api-key", "proxy-authorization":
			continue
		case "authorization":
			if stripAuthorization || isPacaAuthorizationHeader(vs[0], tm) {
				continue
			}
		}
		headers[k] = vs[0]
	}
	return headers
}

// pluginResponseCSP gives a plugin response an opaque origin with no scripts and
// no subresources. A plugin picks its own Content-Type and body but is served
// from the app's origin, so a browser that opens one as a page must not run it
// with the user's session.
const pluginResponseCSP = "sandbox; default-src 'none'; frame-ancestors 'none'"

func setPluginResponseSecurityHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Security-Policy", pluginResponseCSP)
	w.Header().Set("X-Content-Type-Options", "nosniff")
}

// inertContentType turns a script type into text/plain. CSP sandboxes documents
// only; with nosniff, this is what stops a plugin response from being run by a
// <script>, an import() or a worker.
func inertContentType(contentType string) string {
	mediaType, _, _ := strings.Cut(contentType, ";")
	mediaType = strings.ToLower(mediaType)
	// Matches every JavaScript MIME type browsers execute (text/javascript,
	// application/x-ecmascript, text/jscript, text/livescript, ...).
	for _, script := range []string{"javascript", "ecmascript", "jscript", "livescript"} {
		if strings.Contains(mediaType, script) {
			return "text/plain; charset=utf-8"
		}
	}
	return contentType
}

// writePluginResponseHeaders copies safe plugin-supplied response headers onto
// w, blocking headers that can plant cookies on the API origin, overwrite host
// CORS or security policy, or interfere with HTTP framing.
func writePluginResponseHeaders(w http.ResponseWriter, headers map[string]string) {
	for k, v := range headers {
		lower := strings.ToLower(strings.TrimSpace(k))
		if lower == "" || lower == "content-type" || strings.HasPrefix(lower, "access-control-") {
			continue
		}
		switch lower {
		case "set-cookie",
			"vary",
			"strict-transport-security",
			"content-security-policy",
			"content-security-policy-report-only",
			"x-frame-options",
			"x-content-type-options",
			"service-worker-allowed",
			"clear-site-data",
			"www-authenticate",
			"proxy-authenticate",
			"content-length",
			"connection",
			"keep-alive",
			"transfer-encoding",
			"upgrade":
			continue
		}
		w.Header().Set(k, v)
	}
}

func matchPluginRoute(routes []plugindom.PluginRoute, method, path string) (*plugindom.PluginRoute, map[string]string) {
	method = strings.ToUpper(strings.TrimSpace(method))
	var matched *plugindom.PluginRoute
	var matchedParams map[string]string
	var matchedScore routePatternScore
	for i := range routes {
		r := &routes[i]
		if strings.ToUpper(strings.TrimSpace(r.Method)) != method {
			continue
		}
		if params, ok := matchPathPattern(r.Path, path); ok {
			score := scoreRoutePattern(r.Path)
			// Prefer more specific patterns (fewer wildcards, then more static segments).
			// Ties keep manifest order for deterministic fallback behavior.
			if matched == nil || score.moreSpecificThan(matchedScore) {
				matched = r
				matchedScore = score
				matchedParams = params
			}
		}
	}
	if matchedParams == nil {
		matchedParams = make(map[string]string)
	}
	return matched, matchedParams
}

type routePatternScore struct {
	staticSegments   int
	paramSegments    int
	wildcardSegments int
}

// scoreRoutePattern computes path-pattern specificity by counting static,
// param, and wildcard segments.
func scoreRoutePattern(pattern string) routePatternScore {
	var score routePatternScore
	for _, segment := range splitPathSegments(pattern) {
		switch {
		case strings.HasPrefix(segment, "*"):
			score.wildcardSegments++
		case strings.HasPrefix(segment, ":"):
			score.paramSegments++
		default:
			score.staticSegments++
		}
	}
	return score
}

// moreSpecificThan orders routes by specificity:
// fewer wildcards, then more static segments, then fewer param segments.
func (score routePatternScore) moreSpecificThan(other routePatternScore) bool {
	if score.wildcardSegments != other.wildcardSegments {
		return score.wildcardSegments < other.wildcardSegments
	}
	if score.staticSegments != other.staticSegments {
		return score.staticSegments > other.staticSegments
	}
	if score.paramSegments != other.paramSegments {
		return score.paramSegments < other.paramSegments
	}
	return false
}

func matchPathPattern(pattern, path string) (map[string]string, bool) {
	patternSegments := splitPathSegments(pattern)
	pathSegments := splitPathSegments(path)
	params := make(map[string]string)
	pathIdx := 0
	for i := range patternSegments {
		patternSegment := patternSegments[i]

		if strings.HasPrefix(patternSegment, "*") {
			name := strings.TrimPrefix(patternSegment, "*")
			// Catch-all wildcards are only supported as the last path segment.
			if name == "" || i != len(patternSegments)-1 {
				// Empty wildcard names are invalid ("/items/*" has no param key).
				return nil, false
			}
			if pathIdx >= len(pathSegments) {
				return nil, false
			}
			params[name] = strings.Join(pathSegments[pathIdx:], "/")
			return params, true
		}

		if pathIdx >= len(pathSegments) {
			return nil, false
		}
		pathSegment := pathSegments[pathIdx]

		if strings.HasPrefix(patternSegment, ":") {
			name := strings.TrimPrefix(patternSegment, ":")
			if name == "" {
				return nil, false
			}
			params[name] = pathSegment
			pathIdx++
			continue
		}

		if patternSegment != pathSegment {
			return nil, false
		}
		pathIdx++
	}

	if pathIdx != len(pathSegments) {
		return nil, false
	}

	return params, true
}

// projectMemberParam returns whether the route manifest requires project-member
// resolution and, if so, which path-param name holds the project UUID.
// The param name is taken from the first requireActions(scope=project)
// middleware's ProjectParam field, defaulting to "projectId" when not set.
func projectMemberParam(route *plugindom.PluginRoute) (bool, string) {
	if route == nil {
		return false, ""
	}
	for _, mw := range route.Middlewares {
		if strings.ToLower(strings.TrimSpace(mw.Name)) == "requireactions" &&
			strings.ToLower(strings.TrimSpace(mw.Scope)) == "project" {
			param := strings.TrimSpace(mw.ProjectParam)
			if param == "" {
				param = "projectId"
			}
			return true, param
		}
	}
	return false, ""
}

func splitPathSegments(path string) []string {
	trimmed := strings.Trim(path, "/")
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, "/")
}

// -------------------------------------------------------------------------
// Helpers
// -------------------------------------------------------------------------

func parsePluginID(r *http.Request) (uuid.UUID, error) {
	raw := chi.URLParam(r, "pluginId")
	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, apierr.New(apierr.CodeBadRequest, "invalid pluginId: "+raw)
	}
	return id, nil
}

// installArtifactsError maps an error from Installer.Install to a response
// error. A *apierr.Error (from the checkManifest callback, e.g.
// PLUGIN_INCOMPATIBLE_HOST_VERSION with its structured Details) is passed
// through unchanged so the client still gets the specific code/details;
// anything else (download/extract/parse failures) is a generic bad request.
func installArtifactsError(err error) error {
	var apiErr *apierr.Error
	if errors.As(err, &apiErr) {
		return apiErr
	}
	return apierr.New(apierr.CodeBadRequest, "failed to install plugin artifacts: "+err.Error())
}

// isInternalPluginPath reports whether a proxied path addresses a route reserved
// for core (see plugindom.GitProviderRoutePrefix). It is deliberately broader
// than a prefix match on the raw string: it decodes percent-escapes, collapses
// dot segments and repeated slashes, ignores case, and refuses the reserved name
// as ANY path segment, so no spelling of the path reaches the plugin's router
// as "/_git/...".
func isInternalPluginPath(sub string) bool {
	for range 3 { // escapes can be nested (%255F); decode until stable
		un, err := url.PathUnescape(sub)
		if err != nil {
			return true // undecodable paths are not legitimate plugin routes
		}
		if un == sub {
			break
		}
		sub = un
	}
	reserved := strings.TrimPrefix(plugindom.GitProviderRoutePrefix, "/")
	for _, seg := range strings.Split(sub, "/") {
		if strings.EqualFold(strings.TrimSpace(seg), reserved) {
			return true
		}
	}
	return false
}
