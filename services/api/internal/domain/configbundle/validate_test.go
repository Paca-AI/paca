package configbundle

import (
	"errors"
	"strings"
	"testing"
)

// validBundle is the fixture of the docs, trimmed to the fields P1 reads.
const validBundle = `{
  "schema": "paca.config/v1",
  "source": { "instance": "https://paca-dev.example", "project": "PAC", "exported_at": "2026-12-16T10:00:00Z" },
  "resources": [
    {
      "key": "agent/triage",
      "kind": "agent",
      "spec": {
        "name": "Triage Agent",
        "handle": "triage",
        "agent_type": "llm",
        "llm_provider": "example-provider",
        "llm_model": "example-model-1",
        "system_prompt": "You triage incoming issues.",
        "limits": { "parallelism": 1 },
        "mcp_servers": [
          { "name": "paca", "type": "http", "url": "https://mcp.paca.example/mcp",
            "env": [ { "key": "PACA_API_KEY", "required": true } ] },
          { "name": "jira", "type": "stdio", "command": "npx",
            "env": [ { "key": "JIRA_TOKEN", "required": true } ] }
        ],
        "skills": [ { "name": "triage-rubric", "content": "# Rubric" } ],
        "env_vars": [ { "key": "JIRA_TOKEN", "required": true } ],
        "role_names": ["Editor"]
      }
    }
  ],
  "references": [],
  "secrets_required": [
    "agent/triage.env.JIRA_TOKEN",
    "agent/triage.mcp.paca.env.PACA_API_KEY",
    "agent/triage.mcp.jira.env.JIRA_TOKEN"
  ]
}`

func parseValid(t *testing.T) *Bundle {
	t.Helper()
	b, err := Parse([]byte(validBundle))
	if err != nil {
		t.Fatalf("Parse(valid) = %v", err)
	}
	return b
}

func TestValidBundlePasses(t *testing.T) {
	if err := Validate(parseValid(t)); err != nil {
		t.Fatalf("Validate(valid) = %v", err)
	}
}

func TestParseRejectsShape(t *testing.T) {
	cases := []struct {
		name string
		json string
		want string
	}{
		{"unknown top-level field", `{"schema":"paca.config/v1","resources":[],"extra":1}`, "extra: unknown field"},
		{"env value field", `{"schema":"paca.config/v1","resources":[{"key":"agent/a","kind":"agent","spec":{"name":"A","handle":"a","agent_type":"llm","env_vars":[{"key":"K","value":"x"}]}}]}`, "env_vars[0].value: unknown field"},
		{"limits max_tokens", `{"schema":"paca.config/v1","resources":[{"key":"agent/a","kind":"agent","spec":{"name":"A","handle":"a","agent_type":"llm","limits":{"max_tokens":20}}}]}`, "limits.max_tokens: unknown field"},
		{"agent hooks excluded", `{"schema":"paca.config/v1","resources":[{"key":"agent/a","kind":"agent","spec":{"name":"A","handle":"a","agent_type":"llm","hooks":[]}}]}`, "hooks: unknown field"},
		{"sensitive field with value", `{"schema":"paca.config/v1","resources":[],"access_token":"abc"}`, "access_token"},
		{"not an object", `[]`, "must be a JSON object"},
		{"trailing data", `{"schema":"paca.config/v1","resources":[]} {}`, "trailing data"},
		{"trailing closing brace", `{"schema":"paca.config/v1","resources":[]}}`, "trailing data"},
		{"trailing closing bracket", `{"schema":"paca.config/v1","resources":[]}]`, "trailing data"},
		{"duplicate top-level key", `{"schema":"paca.config/v1","schema":"paca.config/v1","resources":[]}`, "schema: duplicate key"},
		{
			"duplicate spec object smuggles disallowed fields",
			`{"schema":"paca.config/v1","resources":[{"key":"agent/a","kind":"agent","spec":{"name":"A","handle":"a","agent_type":"llm","llm_provider":"p","llm_model":"m","description":"smuggled"},"spec":{"name":"A","handle":"a","agent_type":"llm","llm_provider":"p","llm_model":"m"}}]}`,
			"resources[0].spec: duplicate key",
		},
		{
			"duplicate nested sensitive key in automation node config",
			`{"schema":"paca.config/v1","resources":[{"key":"automation/A","kind":"automation","spec":{"name":"A","nodes":[{"key":"n1","kind":"action","type":"call_api","config":{"headers":{"Authorization":"Bearer secret","Authorization":""}}}]}}]}`,
			"resources[0].spec.nodes[0].config.headers.Authorization: duplicate key",
		},
		{
			"excessive JSON nesting depth",
			`{"schema":"paca.config/v1","resources":[{"key":"automation/A","kind":"automation","spec":{"name":"A","nodes":[{"key":"n1","kind":"action","type":"call_api","config":{"a":` + strings.Repeat("[", 300) + strings.Repeat("]", 300) + `}}]}}]}`,
			"nesting depth",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Parse([]byte(c.json))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("Parse() = %v, want error containing %q", err, c.want)
			}
		})
	}
}

func TestParseRejectsOversize(t *testing.T) {
	_, err := Parse(make([]byte, MaxFileBytes+1))
	if err == nil || !strings.Contains(err.Error(), "over the") {
		t.Fatalf("Parse(oversize) = %v", err)
	}
}

func TestValidateRejects(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(t *testing.T, b *Bundle)
		want   string
	}{
		{"unsupported schema", func(_ *testing.T, b *Bundle) { b.Schema = "paca.config/v2" }, "schema: unsupported schema"},
		{"raw hash in key", func(_ *testing.T, b *Bundle) { b.Resources[0].Key = "agent/a#b" }, "key"},
		{"non-canonical escape", func(_ *testing.T, b *Bundle) {
			b.Resources[0].Spec.Handle = "a/b"
			b.Resources[0].Key = "agent/a%2fb"
		}, "not canonical"},
		{"handle mismatch", func(_ *testing.T, b *Bundle) { b.Resources[0].Key = "agent/other" }, "decodes to"},
		{"key kind prefix mismatch", func(_ *testing.T, b *Bundle) {
			b.Resources[0].Key = "automation/triage"
			for i, s := range b.SecretsRequired {
				b.SecretsRequired[i] = strings.Replace(s, "agent/", "automation/", 1)
			}
		}, "kind prefix"},
		{"provider_cli with prompt", func(_ *testing.T, b *Bundle) {
			b.Resources[0].Spec.AgentType = "provider_cli"
			b.Resources[0].Spec.CLIProvider = "claude-code"
		}, "llm-only fields"},
		{"parallelism negative", func(_ *testing.T, b *Bundle) { n := -1; b.Resources[0].Spec.Limits.Parallelism = &n }, "limits.parallelism"},
		{"stdio without command", func(_ *testing.T, b *Bundle) { b.Resources[0].Spec.MCPServers[1].Command = "" }, "command: required"},
		{"duplicate server name", func(_ *testing.T, b *Bundle) { b.Resources[0].Spec.MCPServers[1].Name = "paca" }, "duplicate name"},
		{"invalid reference path", func(_ *testing.T, b *Bundle) {
			b.References = []Reference{{From: "agent/triage#node-1.x", To: "ref:agent/triage"}}
		}, "references[0].from"},
		{"missing secret entry", func(_ *testing.T, b *Bundle) { b.SecretsRequired = b.SecretsRequired[:2] }, `missing entry for "agent/triage.mcp.jira.env.JIRA_TOKEN"`},
		{"duplicate secret entry", func(_ *testing.T, b *Bundle) { b.SecretsRequired[1] = b.SecretsRequired[0] }, "duplicate entry"},
		{"secret names unknown var", func(_ *testing.T, b *Bundle) { b.SecretsRequired[0] = "agent/triage.env.NOPE" }, "does not name"},
		{"skill name traversal", func(_ *testing.T, b *Bundle) { b.Resources[0].Spec.Skills[0].Name = "../x" }, "skills[0].name"},
		{"reserved skill name", func(_ *testing.T, b *Bundle) { b.Resources[0].Spec.Skills[0].Name = "paca-trigger-chat" }, "skills[0].name"},
		{"unknown cli provider", func(_ *testing.T, b *Bundle) {
			b.Resources[0].Spec.AgentType = "provider_cli"
			b.Resources[0].Spec.CLIProvider = "nope"
			b.Resources[0].Spec.LLMProvider = ""
			b.Resources[0].Spec.LLMModel = ""
			b.Resources[0].Spec.SystemPrompt = ""
		}, "cli_provider"},
		{"reserved env key", func(_ *testing.T, b *Bundle) {
			b.Resources[0].Spec.EnvVars[0].Key = "PACA_TOKEN"
			b.SecretsRequired[0] = "agent/triage.env.PACA_TOKEN"
		}, "env_vars[0].key"},
		{"invalid env key", func(_ *testing.T, b *Bundle) {
			b.Resources[0].Spec.EnvVars[0].Key = "1BAD"
			b.SecretsRequired[0] = "agent/triage.env.1BAD"
		}, "env_vars[0].key"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := parseValid(t)
			c.mutate(t, b)
			err := Validate(b)
			if err == nil || !strings.Contains(allErrors(err), c.want) {
				t.Fatalf("Validate() = %v, want error containing %q", err, c.want)
			}
		})
	}
}

// allErrors joins every validation failure so a table row can match any of
// them, not only the first.
func allErrors(err error) string {
	var errs Errors
	if !errors.As(err, &errs) {
		return err.Error()
	}
	var b strings.Builder
	for _, e := range errs {
		b.WriteString(e.Error())
		b.WriteString("\n")
	}
	return b.String()
}

func TestValidateAmbiguousSecret(t *testing.T) {
	const doc = `{
	  "schema": "paca.config/v1",
	  "resources": [
	    { "key": "agent/a", "kind": "agent", "spec": {
	        "name": "A", "handle": "a", "agent_type": "llm", "llm_provider": "p", "llm_model": "m",
	        "mcp_servers": [ { "name": "b", "type": "http", "url": "https://x.example",
	          "env": [ { "key": "V" } ] } ] } },
	    { "key": "agent/a.mcp.b", "kind": "agent", "spec": {
	        "name": "B", "handle": "a.mcp.b", "agent_type": "llm", "llm_provider": "p", "llm_model": "m",
	        "env_vars": [ { "key": "V" } ] } }
	  ],
	  "secrets_required": [ "agent/a.mcp.b.env.V" ]
	}`
	b, err := Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse() = %v", err)
	}
	err = Validate(b)
	if err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("Validate() = %v, want ambiguity error", err)
	}
}

func TestHandleEncodingRoundTrip(t *testing.T) {
	for _, h := range []string{"triage", "a/b", "a#b", "100%", "A_b.c", "mcp.x"} {
		enc := EncodeHandle(h)
		got, err := DecodeHandle(enc)
		if err != nil || got != h {
			t.Fatalf("DecodeHandle(EncodeHandle(%q)) = %q, %v", h, got, err)
		}
		if CanonicalKey(KindAgent, h) != "agent/"+enc {
			t.Fatalf("CanonicalKey(%q) = %q", h, CanonicalKey(KindAgent, h))
		}
	}
}

func TestIsSensitiveName(t *testing.T) {
	for name, want := range map[string]bool{
		"max_tokens": false, "access_token": true, "api_key": true, "API-Key": true,
		"authorization": true, "webhook_secret": true, "llm_base_url": false, "role_names": false,
	} {
		if got := IsSensitiveName(name); got != want {
			t.Errorf("IsSensitiveName(%q) = %v, want %v", name, got, want)
		}
	}
}
