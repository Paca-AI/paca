// Package configbundle defines the paca.config/v1 configuration bundle:
// the portable JSON document that carries Agent configuration between Paca
// projects and instances, together with the validation rules an importer
// applies before it touches the database.
//
// The format is documented in the Paca docs (Specs/Agent Automation
// Portability). It never carries secrets: env values and API keys are
// reduced to variable names, and the importer asks for their values again.
package configbundle

// SchemaV1 is the only bundle schema this package reads or writes.
const SchemaV1 = "paca.config/v1"

const (
	// MaxFileBytes caps the size of an uploaded bundle.
	MaxFileBytes = 1 << 20 // 1 MB
	// MaxResources caps how many resources one bundle may carry.
	MaxResources = 50

	// KindAgent is the only resource kind P1 supports. Automation is P2.
	KindAgent = "agent"
)

// Bundle is the paca.config/v1 document.
type Bundle struct {
	Schema          string      `json:"schema"`
	Source          *Source     `json:"source,omitempty"`
	Resources       []Resource  `json:"resources"`
	References      []Reference `json:"references,omitempty"`
	SecretsRequired []string    `json:"secrets_required,omitempty"`
}

// Source is export metadata kept for cross-checking only. Import never
// trusts it.
type Source struct {
	Instance   string `json:"instance,omitempty"`
	Project    string `json:"project,omitempty"`
	ExportedAt string `json:"exported_at,omitempty"`
}

// Resource is one portable object. Key is kind/handle (the handle
// percent-encoded), unique within the file.
type Resource struct {
	Key  string    `json:"key"`
	Kind string    `json:"kind"`
	Spec AgentSpec `json:"spec"`
}

// Reference is a cross-resource link by internal key, never a source UUID.
// P1 has no references (they belong to Automation, P2).
type Reference struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// AgentSpec is the portable configuration of one Agent. It deliberately has
// no LLM/CLI API keys, no env values, no IDs and no environment or scope:
// those belong to the destination instance.
type AgentSpec struct {
	Name         string      `json:"name"`
	Handle       string      `json:"handle"`
	AgentType    string      `json:"agent_type"`
	CLIProvider  string      `json:"cli_provider,omitempty"`
	CLIModel     string      `json:"cli_model,omitempty"`
	LLMProvider  string      `json:"llm_provider,omitempty"`
	LLMModel     string      `json:"llm_model,omitempty"`
	LLMBaseURL   string      `json:"llm_base_url,omitempty"`
	SystemPrompt string      `json:"system_prompt,omitempty"`
	Limits       *Limits     `json:"limits,omitempty"`
	MCPServers   []MCPServer `json:"mcp_servers,omitempty"`
	Skills       []Skill     `json:"skills,omitempty"`
	EnvVars      []EnvVar    `json:"env_vars,omitempty"`
	RoleNames    []string    `json:"role_names,omitempty"`
}

// Limits mirrors the Agent limits that travel with the configuration. The
// object is a closed allowlist: anything else is rejected.
type Limits struct {
	Parallelism    *int `json:"parallelism,omitempty"`
	MaxIterations  *int `json:"max_iterations,omitempty"`
	TimeoutMinutes *int `json:"timeout_minutes,omitempty"`
}

// MCPServer is one MCP server definition. Env carries names only.
type MCPServer struct {
	Name    string   `json:"name"`
	Type    string   `json:"type"`
	Command string   `json:"command,omitempty"`
	Args    []string `json:"args,omitempty"`
	URL     string   `json:"url,omitempty"`
	Env     []EnvVar `json:"env,omitempty"`
}

// Skill is an inline skill. Skills a plugin provides do not travel.
type Skill struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

// EnvVar names one environment variable. It never carries a value.
type EnvVar struct {
	Key      string `json:"key"`
	Required bool   `json:"required,omitempty"`
}
