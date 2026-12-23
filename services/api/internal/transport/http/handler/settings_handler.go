package handler

import (
	"context"
	"fmt"
	"net/http"

	attachmentdom "github.com/Paca-AI/api/internal/domain/attachment"
	settingsdom "github.com/Paca-AI/api/internal/domain/settings"
	"github.com/Paca-AI/api/internal/transport/http/dto"
	"github.com/Paca-AI/api/internal/transport/http/middleware"
	"github.com/Paca-AI/api/internal/transport/http/presenter"
)

// SettingsHandler handles workspace branding endpoints: the public branding
// read and the admin-only logo/favicon/primary-color writes.
type SettingsHandler struct {
	svc       settingsdom.Service
	avatarSvc attachmentdom.AvatarService
	// oauthDefaultAllowlist is the env default shown when no workspace
	// override is stored.
	oauthDefaultAllowlist []string
}

// NewSettingsHandler returns a SettingsHandler wired to the provided settings service.
func NewSettingsHandler(svc settingsdom.Service) *SettingsHandler {
	return &SettingsHandler{svc: svc}
}

// WithOAuthRedirectDefaults configures the env-default OAuth redirect URI
// allowlist reported when the workspace has no override.
func (h *SettingsHandler) WithOAuthRedirectDefaults(defaults []string) *SettingsHandler {
	h.oauthDefaultAllowlist = defaults
	return h
}

// WithAvatarService configures logo/favicon URL resolution.
func (h *SettingsHandler) WithAvatarService(svc attachmentdom.AvatarService) *SettingsHandler {
	h.avatarSvc = svc
	return h
}

// toBrandingResponse maps ws to a BrandingResponse and, if an AvatarService
// is configured, resolves its image keys into presigned display URLs.
func (h *SettingsHandler) toBrandingResponse(ctx context.Context, ws *settingsdom.WorkspaceSettings) dto.BrandingResponse {
	resp := dto.BrandingResponse{
		BrandName:         ws.BrandName,
		PrimaryColorLight: ws.PrimaryColorLight,
		PrimaryColorDark:  ws.PrimaryColorDark,
		FeedbackEnabled:   ws.FeedbackEnabled,
	}
	if h.avatarSvc != nil {
		resp.LogoURL, _ = h.avatarSvc.ResolveAvatarURL(ctx, ws.LogoKey)
		resp.LogoThumbURL, _ = h.avatarSvc.ResolveAvatarURL(ctx, ws.LogoThumbKey)
		resp.FaviconURL, _ = h.avatarSvc.ResolveAvatarURL(ctx, ws.FaviconKey)
		resp.FaviconThumbURL, _ = h.avatarSvc.ResolveAvatarURL(ctx, ws.FaviconThumbKey)
	}
	return resp
}

// toImageResponse resolves just the given slot's keys, shaped to match the
// generic AvatarResult contract the frontend's shared avatar-upload client
// expects — see dto.AvatarShapedImageResponse.
func (h *SettingsHandler) toImageResponse(ctx context.Context, ws *settingsdom.WorkspaceSettings, slot settingsdom.ImageSlot) dto.AvatarShapedImageResponse {
	key, thumbKey := ws.LogoKey, ws.LogoThumbKey
	if slot == settingsdom.SlotFavicon {
		key, thumbKey = ws.FaviconKey, ws.FaviconThumbKey
	}
	var resp dto.AvatarShapedImageResponse
	if h.avatarSvc != nil {
		resp.AvatarURL, _ = h.avatarSvc.ResolveAvatarURL(ctx, key)
		resp.AvatarThumbURL, _ = h.avatarSvc.ResolveAvatarURL(ctx, thumbKey)
	}
	return resp
}

// GetBranding handles GET /branding. Public — no auth required, called
// pre-login and on every page load.
func (h *SettingsHandler) GetBranding(w http.ResponseWriter, r *http.Request) {
	ws, err := h.svc.Get(r.Context())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, h.toBrandingResponse(r.Context(), ws))
}

func (h *SettingsHandler) initiateUpload(w http.ResponseWriter, r *http.Request, slot settingsdom.ImageSlot) {
	id, ok := requireAccountID(w, r)
	if !ok {
		return
	}

	var req dto.InitiateUploadRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}

	session, err := h.svc.InitiateImageUpload(r.Context(), slot, req.FileName, req.ContentType, req.FileSize, id)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.UploadSessionFromDomain(session))
}

func (h *SettingsHandler) completeUpload(w http.ResponseWriter, r *http.Request, slot settingsdom.ImageSlot) {
	id, ok := requireAccountID(w, r)
	if !ok {
		return
	}

	var req dto.CompleteAvatarUploadRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}

	ws, err := h.svc.CompleteImageUpload(r.Context(), slot, req.FileID, id)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, h.toImageResponse(r.Context(), ws, slot))
}

func (h *SettingsHandler) deleteImage(w http.ResponseWriter, r *http.Request, slot settingsdom.ImageSlot) {
	id, ok := requireAccountID(w, r)
	if !ok {
		return
	}

	ws, err := h.svc.RemoveImage(r.Context(), slot, id)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, h.toImageResponse(r.Context(), ws, slot))
}

// InitiateLogoUpload handles POST /admin/settings/logo/avatar/initiate-upload.
func (h *SettingsHandler) InitiateLogoUpload(w http.ResponseWriter, r *http.Request) {
	h.initiateUpload(w, r, settingsdom.SlotLogo)
}

// CompleteLogoUpload handles POST /admin/settings/logo/avatar/complete-upload.
func (h *SettingsHandler) CompleteLogoUpload(w http.ResponseWriter, r *http.Request) {
	h.completeUpload(w, r, settingsdom.SlotLogo)
}

// DeleteLogo handles DELETE /admin/settings/logo/avatar.
func (h *SettingsHandler) DeleteLogo(w http.ResponseWriter, r *http.Request) {
	h.deleteImage(w, r, settingsdom.SlotLogo)
}

// InitiateFaviconUpload handles POST /admin/settings/favicon/avatar/initiate-upload.
func (h *SettingsHandler) InitiateFaviconUpload(w http.ResponseWriter, r *http.Request) {
	h.initiateUpload(w, r, settingsdom.SlotFavicon)
}

// CompleteFaviconUpload handles POST /admin/settings/favicon/avatar/complete-upload.
func (h *SettingsHandler) CompleteFaviconUpload(w http.ResponseWriter, r *http.Request) {
	h.completeUpload(w, r, settingsdom.SlotFavicon)
}

// DeleteFavicon handles DELETE /admin/settings/favicon/avatar.
func (h *SettingsHandler) DeleteFavicon(w http.ResponseWriter, r *http.Request) {
	h.deleteImage(w, r, settingsdom.SlotFavicon)
}

// GetOAuthRedirectAllowlist handles
// GET /admin/settings/oauth-redirect-uri-allowlist.
func (h *SettingsHandler) GetOAuthRedirectAllowlist(w http.ResponseWriter, r *http.Request) {
	ws, err := h.svc.Get(r.Context())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, h.oauthAllowlistResponse(ws))
}

// UpdateOAuthRedirectAllowlist handles
// PUT /admin/settings/oauth-redirect-uri-allowlist.
func (h *SettingsHandler) UpdateOAuthRedirectAllowlist(w http.ResponseWriter, r *http.Request) {
	id, ok := requireAccountID(w, r)
	if !ok {
		return
	}

	var req dto.UpdateOAuthRedirectAllowlistRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	if req.RedirectURIAllowlist == nil {
		presenter.Error(w, r, fmt.Errorf("%w: redirect_uri_allowlist is required; use DELETE to clear the override", settingsdom.ErrInvalidRedirectURI))
		return
	}

	ws, err := h.svc.SetOAuthRedirectURIAllowlist(r.Context(), req.RedirectURIAllowlist, id)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, h.oauthAllowlistResponse(ws))
}

// ResetOAuthRedirectAllowlist handles
// DELETE /admin/settings/oauth-redirect-uri-allowlist, clearing the
// workspace override so the server's env default applies again.
func (h *SettingsHandler) ResetOAuthRedirectAllowlist(w http.ResponseWriter, r *http.Request) {
	id, ok := requireAccountID(w, r)
	if !ok {
		return
	}

	ws, err := h.svc.SetOAuthRedirectURIAllowlist(r.Context(), nil, id)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, h.oauthAllowlistResponse(ws))
}

// oauthAllowlistResponse reports the effective allowlist and whether it
// comes from the env default rather than a stored override.
func (h *SettingsHandler) oauthAllowlistResponse(ws *settingsdom.WorkspaceSettings) dto.OAuthRedirectAllowlistResponse {
	if ws.OAuthRedirectURIAllowlist != nil {
		return dto.OAuthRedirectAllowlistResponse{RedirectURIAllowlist: ws.OAuthRedirectURIAllowlist}
	}
	return dto.OAuthRedirectAllowlistResponse{
		RedirectURIAllowlist:    h.oauthDefaultAllowlist,
		DefaultsFromEnvironment: true,
	}
}

// UpdateSettings handles PATCH /admin/settings.
func (h *SettingsHandler) UpdateSettings(w http.ResponseWriter, r *http.Request) {
	id, ok := requireAccountID(w, r)
	if !ok {
		return
	}

	var req dto.UpdateSettingsRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}

	ws, err := h.svc.UpdateSettings(r.Context(), req.BrandName, req.PrimaryColorLight, req.PrimaryColorDark, req.FeedbackEnabled, id)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, h.toBrandingResponse(r.Context(), ws))
}
