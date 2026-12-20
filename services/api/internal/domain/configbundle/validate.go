package configbundle

import (
	"fmt"
	"regexp"
	"strings"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
)

var (
	keyPattern     = regexp.MustCompile(`^[a-z]+/[^/#]+$`)
	mcpNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

	validAgentTypes = map[string]bool{"llm": true, "provider_cli": true}
)

// Validate applies the semantic rules of paca.config/v1 to an already
// parsed bundle and returns every failure it finds.
func Validate(b *Bundle) error {
	var errs Errors
	if b.Schema != SchemaV1 {
		errs = append(errs, errf("schema", "unsupported schema %q, want %q", b.Schema, SchemaV1))
	}
	switch {
	case len(b.Resources) == 0:
		errs = append(errs, errf("resources", "at least one resource is required"))
	case len(b.Resources) > MaxResources:
		errs = append(errs, errf("resources", "%d resources, over the limit of %d", len(b.Resources), MaxResources))
	}

	keys := make(map[string]string, len(b.Resources))
	for i := range b.Resources {
		r := &b.Resources[i]
		errs = append(errs, validateResource(r, fmt.Sprintf("resources[%d]", i), keys)...)
	}

	errs = append(errs, validateReferences(b)...)

	errs = append(errs, validateSecretsRequired(b)...)

	if len(errs) > 0 {
		return errs
	}
	return nil
}

func validateResource(r *Resource, path string, keys map[string]string) Errors {
	var errs Errors
	if r.Kind != KindAgent && r.Kind != KindAutomation {
		errs = append(errs, errf(path+".kind", "unsupported kind %q, want %q or %q", r.Kind, KindAgent, KindAutomation))
		return errs
	}
	if prev, ok := keys[r.Key]; ok {
		errs = append(errs, errf(path+".key", "duplicate key %q, also at %s", r.Key, prev))
	} else {
		keys[r.Key] = path
	}
	if !keyPattern.MatchString(r.Key) {
		errs = append(errs, errf(path+".key", "%q must look like <kind>/<handle>", r.Key))
	} else {
		kind, seg, _ := strings.Cut(r.Key, "/")
		if kind != r.Kind {
			errs = append(errs, errf(path+".key", "kind prefix %q does not match kind %q", kind, r.Kind))
		}
		if handle, err := DecodeHandle(seg); err != nil {
			errs = append(errs, errf(path+".key", "handle is not canonical: %v", err))
		} else {
			switch {
			case r.Kind == KindAutomation && !automationKeyMatchesName(handle, r.Spec.Name):
				errs = append(errs, errf(path+".key", "handle segment decodes to %q but spec.name is %q (or %q-N)", handle, r.Spec.Name, r.Spec.Name))
			case r.Kind != KindAutomation && handle != r.Spec.Handle:
				errs = append(errs, errf(path+".key", "handle segment decodes to %q but spec.handle is %q", handle, r.Spec.Handle))
			}
		}
	}
	if r.Kind == KindAutomation {
		errs = append(errs, validateAutomationSpec(r, path)...)
		return errs
	}

	sp := path + ".spec"
	if strings.TrimSpace(r.Spec.Handle) == "" {
		errs = append(errs, errf(sp+".handle", "required"))
	} else if r.Spec.Handle != strings.TrimSpace(r.Spec.Handle) {
		errs = append(errs, errf(sp+".handle", "must not have leading or trailing spaces"))
	}
	if strings.TrimSpace(r.Spec.Name) == "" {
		errs = append(errs, errf(sp+".name", "required"))
	}
	switch r.Spec.AgentType {
	case "llm":
		if r.Spec.LLMProvider == "" {
			errs = append(errs, errf(sp+".llm_provider", "required for an llm agent"))
		}
		if r.Spec.LLMModel == "" {
			errs = append(errs, errf(sp+".llm_model", "required for an llm agent"))
		}
		if r.Spec.CLIProvider != "" || r.Spec.CLIModel != "" {
			errs = append(errs, errf(sp, "cli-only fields (cli_provider, cli_model) must be empty for an llm agent"))
		}
	case "provider_cli":
		if r.Spec.CLIProvider == "" {
			errs = append(errs, errf(sp+".cli_provider", "required for a provider_cli agent"))
		} else if !agentdom.ValidCLIProviders[r.Spec.CLIProvider] {
			errs = append(errs, errf(sp+".cli_provider", "unknown CLI provider %q", r.Spec.CLIProvider))
		}
		if r.Spec.LLMProvider != "" || r.Spec.LLMModel != "" || r.Spec.LLMBaseURL != "" || r.Spec.SystemPrompt != "" {
			errs = append(errs, errf(sp, "llm-only fields (llm_provider, llm_model, llm_base_url, system_prompt) must be empty for provider_cli"))
		}
	default:
		errs = append(errs, errf(sp+".agent_type", "unsupported type %q, want llm or provider_cli", r.Spec.AgentType))
	}

	if l := r.Spec.Limits; l != nil {
		// Ranges match what an Agent accepts (see service/agent).
		if l.Parallelism != nil && (*l.Parallelism < 1 || *l.Parallelism > 10) {
			errs = append(errs, errf(sp+".limits.parallelism", "must be between 1 and 10"))
		}
		if l.MaxIterations != nil && (*l.MaxIterations < 1 || *l.MaxIterations > 500) {
			errs = append(errs, errf(sp+".limits.max_iterations", "must be between 1 and 500"))
		}
		if l.TimeoutMinutes != nil && (*l.TimeoutMinutes < 1 || *l.TimeoutMinutes > 480) {
			errs = append(errs, errf(sp+".limits.timeout_minutes", "must be between 1 and 480"))
		}
	}

	servers := make(map[string]int, len(r.Spec.MCPServers))
	for j := range r.Spec.MCPServers {
		s := &r.Spec.MCPServers[j]
		msp := fmt.Sprintf("%s.mcp_servers[%d]", sp, j)
		if !mcpNamePattern.MatchString(s.Name) {
			errs = append(errs, errf(msp+".name", "%q must match [A-Za-z0-9_-]+", s.Name))
		}
		if prev, ok := servers[s.Name]; ok {
			errs = append(errs, errf(msp+".name", "duplicate name %q, also at index %d", s.Name, prev))
		} else {
			servers[s.Name] = j
		}
		switch s.Type {
		case "stdio":
			if s.Command == "" {
				errs = append(errs, errf(msp+".command", "required for a stdio server"))
			}
		case "http", "sse":
			if s.URL == "" {
				errs = append(errs, errf(msp+".url", "required for a %s server", s.Type))
			}
		default:
			errs = append(errs, errf(msp+".type", "unsupported transport %q, want stdio, http or sse", s.Type))
		}
		errs = append(errs, checkUniqueEnvKeys(s.Env, msp+".env", nil)...)
	}

	// Agent env vars are injected into the sandbox, so they follow the same
	// name rules as POST /agents/{id}/env-vars.
	errs = append(errs, checkUniqueEnvKeys(r.Spec.EnvVars, sp+".env_vars", agentdom.ValidateEnvVarKey)...)

	skills := make(map[string]int, len(r.Spec.Skills))
	for j := range r.Spec.Skills {
		sk := &r.Spec.Skills[j]
		kp := fmt.Sprintf("%s.skills[%d]", sp, j)
		if err := agentdom.ValidateSkillName(sk.Name); err != nil {
			errs = append(errs, errf(kp+".name", "%v", err))
		}
		if prev, ok := skills[sk.Name]; ok {
			errs = append(errs, errf(kp+".name", "duplicate name %q, also at index %d", sk.Name, prev))
		} else {
			skills[sk.Name] = j
		}
	}
	return errs
}

func automationKeyMatchesName(handle, name string) bool {
	return handle == name || strings.HasPrefix(handle, name+"-")
}

func checkUniqueEnvKeys(list []EnvVar, path string, validateKey func(string) error) Errors {
	var errs Errors
	seen := make(map[string]int, len(list))
	for i := range list {
		k := list[i].Key
		ip := fmt.Sprintf("%s[%d].key", path, i)
		if strings.TrimSpace(k) == "" {
			errs = append(errs, errf(ip, "required"))
			continue
		}
		if validateKey != nil {
			if err := validateKey(k); err != nil {
				errs = append(errs, errf(ip, "%v", err))
			}
		}
		if strings.Contains(k, ".") {
			errs = append(errs, errf(ip, "%q must not contain '.'", k))
		}
		if prev, ok := seen[k]; ok {
			errs = append(errs, errf(ip, "duplicate %q, also at index %d", k, prev))
		} else {
			seen[k] = i
		}
	}
	return errs
}

// SecretTarget is the variable one secrets_required entry names.
type SecretTarget struct {
	Key    string
	Server string // empty for the agent's own env
	Var    string
}

func (t SecretTarget) String() string {
	if t.Server == "" {
		return t.Key + ".env." + t.Var
	}
	return t.Key + ".mcp." + t.Server + ".env." + t.Var
}

// ValidateSecretsRequired checks that every entry names exactly one masked
// variable of the bundle, that entries are unique, and that every masked
// variable is listed.
func validateSecretsRequired(b *Bundle) Errors {
	expected := make(map[string]struct{})
	for i := range b.Resources {
		r := &b.Resources[i]
		for _, v := range r.Spec.EnvVars {
			expected[SecretTarget{Key: r.Key, Var: v.Key}.String()] = struct{}{}
		}
		for _, s := range r.Spec.MCPServers {
			for _, v := range s.Env {
				expected[SecretTarget{Key: r.Key, Server: s.Name, Var: v.Key}.String()] = struct{}{}
			}
		}
	}

	var errs Errors
	seen := make(map[string]int, len(b.SecretsRequired))
	for i, s := range b.SecretsRequired {
		path := fmt.Sprintf("secrets_required[%d]", i)
		if prev, ok := seen[s]; ok {
			errs = append(errs, errf(path, "duplicate entry, also at index %d", prev))
			continue
		}
		seen[s] = i
		t, ambiguous, err := ResolveSecret(b, s)
		switch {
		case err != nil:
			errs = append(errs, errf(path, "%q: %v", s, err))
		case ambiguous:
			errs = append(errs, errf(path, "%q is ambiguous: it names more than one variable", s))
		default:
			if _, ok := expected[t.String()]; !ok {
				errs = append(errs, errf(path, "%q does not name an env variable in this bundle", s))
			}
		}
	}
	for want := range expected {
		if _, ok := seen[want]; !ok {
			errs = append(errs, errf("secrets_required", "missing entry for %q", want))
		}
	}
	return errs
}

// ResolveSecret maps one secrets_required entry to the variable it names.
// ambiguous is true when both the agent-env reading and the MCP-server
// reading match the bundle (possible when a handle itself contains
// ".mcp.").
func ResolveSecret(b *Bundle, s string) (t SecretTarget, ambiguous bool, err error) {
	i := strings.LastIndexByte(s, '.')
	if i < 0 {
		return t, false, fmt.Errorf("want <key>.env.<VAR> or <key>.mcp.<server>.env.<VAR>")
	}
	v, rest := s[i+1:], s[:i]
	j := strings.LastIndexByte(rest, '.')
	if j < 0 || rest[j+1:] != "env" {
		return t, false, fmt.Errorf("want <key>.env.<VAR> or <key>.mcp.<server>.env.<VAR>")
	}
	prefix := rest[:j]
	if v == "" {
		return t, false, fmt.Errorf("empty variable name")
	}

	var found []SecretTarget
	if r := findResource(b, prefix); r != nil && hasEnvKey(r.Spec.EnvVars, v) {
		found = append(found, SecretTarget{Key: prefix, Var: v})
	}
	if k := strings.LastIndex(prefix, ".mcp."); k >= 0 {
		key, server := prefix[:k], prefix[k+len(".mcp."):]
		if r := findResource(b, key); r != nil && hasServerEnvKey(r.Spec.MCPServers, server, v) {
			found = append(found, SecretTarget{Key: key, Server: server, Var: v})
		}
	}

	switch len(found) {
	case 0:
		return t, false, fmt.Errorf("does not name an env variable in this bundle")
	case 1:
		return found[0], false, nil
	default:
		return t, true, nil
	}
}

func findResource(b *Bundle, key string) *Resource {
	for i := range b.Resources {
		if b.Resources[i].Key == key {
			return &b.Resources[i]
		}
	}
	return nil
}

func hasEnvKey(list []EnvVar, key string) bool {
	for _, v := range list {
		if v.Key == key {
			return true
		}
	}
	return false
}

func hasServerEnvKey(servers []MCPServer, server, key string) bool {
	for _, s := range servers {
		if s.Name == server && hasEnvKey(s.Env, key) {
			return true
		}
	}
	return false
}
