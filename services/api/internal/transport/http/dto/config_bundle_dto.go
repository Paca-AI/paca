package dto

import "github.com/google/uuid"

// ConfigBundleExportRequest is the body of POST /projects/{projectId}/config-bundles/export.
type ConfigBundleExportRequest struct {
	// AgentIDs are the agents to export; each must be visible in the project.
	AgentIDs []uuid.UUID `json:"agent_ids"`
	// AutomationIDs are the automations to export; each must belong to the
	// project and not be deleted.
	AutomationIDs []uuid.UUID `json:"automation_ids"`
}

// ConfigBundleImportRequest is the body of the preview and apply endpoints.
type ConfigBundleImportRequest struct {
	// Bundle is the raw JSON text of the paca.config/v1 file, so the file's
	// own field errors keep their paths.
	Bundle string `json:"bundle"`
	// HandleOverrides renames a bundle handle before the collision check:
	// bundle handle -> new handle.
	HandleOverrides map[string]string `json:"handle_overrides"`
	// RoleIDs are the roles the imported agents receive (at least one).
	RoleIDs []uuid.UUID `json:"role_ids"`
	// DefaultEnvironmentID is required for provider_cli agents.
	DefaultEnvironmentID *uuid.UUID `json:"default_environment_id"`
}

// N8nImportRequest is the body of the n8n workflow preview and apply endpoints.
type N8nImportRequest struct {
	// Workflow is the raw JSON text of the exported n8n workflow.
	Workflow string `json:"workflow"`
	// Name replaces the name of the workflow when it is not empty.
	Name string `json:"name"`
}
