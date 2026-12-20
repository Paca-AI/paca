package configbundle

import (
	"encoding/json"
	"strings"
	"testing"
)

const automationBundle = `{
  "schema": "paca.config/v1",
  "resources": [
    {
      "key": "agent/triage",
      "kind": "agent",
      "spec": {
        "name": "Triage",
        "handle": "triage",
        "agent_type": "llm",
        "llm_provider": "example-provider",
        "llm_model": "example-model-1"
      }
    },
    {
      "key": "automation/Notify-Triage",
      "kind": "automation",
      "spec": {
        "name": "Notify-Triage",
        "description": "Runs the triage agent.",
        "nodes": [
          {
            "key": "node-1",
            "kind": "action",
            "type": "trigger_ai_agent",
            "config": { "member_id": null, "message": "Hello" },
            "pos_x": 10,
            "pos_y": 20
          }
        ],
        "edges": []
      }
    }
  ],
  "references": [
    {
      "from": "automation/Notify-Triage#node-1/member_id",
      "to": "ref:agent/triage"
    }
  ]
}`

func parseAutomationBundle(t *testing.T) *Bundle {
	t.Helper()
	b, err := Parse([]byte(automationBundle))
	if err != nil {
		t.Fatalf("Parse(automationBundle) = %v", err)
	}
	return b
}

func automationResource(b *Bundle) *Resource {
	return &b.Resources[1]
}

func TestValidAutomationBundlePasses(t *testing.T) {
	if err := Validate(parseAutomationBundle(t)); err != nil {
		t.Fatalf("Validate() = %v", err)
	}
}

func TestParseRejectsAutomationShape(t *testing.T) {
	cases := []struct {
		name string
		json string
		want string
	}{
		{
			name: "unknown automation spec field",
			json: strings.Replace(automationBundle, `"description":`, `"extra":1,"description":`, 1),
			want: "extra: unknown field",
		},
		{
			name: "unknown node field",
			json: strings.Replace(automationBundle, `"pos_x": 10,`, `"pos_x": 10, "extra": true,`, 1),
			want: "nodes[0].extra: unknown field",
		},
		{
			name: "sensitive config field with value",
			json: strings.Replace(automationBundle, `"message": "Hello"`, `"headers": {"Authorization": "Bearer x"}`, 1),
			want: "sensitive field must be empty or null",
		},
		{
			name: "node config not object",
			json: strings.Replace(automationBundle, `"config": { "member_id": null, "message": "Hello" }`, `"config": []`, 1),
			want: "config: must be an object",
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

func TestValidateRejectsAutomation(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(t *testing.T, b *Bundle)
		want   string
	}{
		{"missing name", func(_ *testing.T, b *Bundle) { automationResource(b).Spec.Name = "" }, "name: required"},
		{"key name mismatch", func(_ *testing.T, b *Bundle) { automationResource(b).Key = "automation/Other" }, "decodes to"},
		{"unsupported node kind", func(_ *testing.T, b *Bundle) {
			automationResource(b).Spec.Nodes[0].Kind = "loop"
		}, "kind: unsupported kind"},
		{"unsupported node type", func(_ *testing.T, b *Bundle) {
			automationResource(b).Spec.Nodes[0].Type = "bogus"
		}, "type: unsupported type"},
		{"duplicate node key", func(_ *testing.T, b *Bundle) {
			automationResource(b).Spec.Nodes = append(automationResource(b).Spec.Nodes, automationResource(b).Spec.Nodes[0])
		}, "duplicate key"},
		{"edge unknown node", func(_ *testing.T, b *Bundle) {
			automationResource(b).Spec.Edges = []AutomationEdge{{From: "node-1", To: "missing"}}
		}, "unknown node key"},
		{"edge source handle on action", func(_ *testing.T, b *Bundle) {
			automationResource(b).Spec.Edges = []AutomationEdge{{From: "node-1", To: "node-1", SourceHandle: "x"}}
		}, "source_handle"},
		{"cycle", func(_ *testing.T, b *Bundle) {
			r := automationResource(b)
			r.Spec.Nodes = append(r.Spec.Nodes, AutomationNode{Key: "node-2", Kind: "action", Type: "wait", Config: json.RawMessage(`{"wait_minutes":1}`)})
			r.Spec.Edges = []AutomationEdge{{From: "node-1", To: "node-2"}, {From: "node-2", To: "node-1"}}
		}, "cycle"},
		{"reference field not null", func(_ *testing.T, b *Bundle) {
			automationResource(b).Spec.Nodes[0].Config = json.RawMessage(`{"member_id":"11111111-1111-1111-1111-111111111111"}`)
		}, "must be null"},
		{"reference pointer missing", func(_ *testing.T, b *Bundle) {
			b.References[0].From = "automation/Notify-Triage#node-1/missing"
		}, "does not exist in node config"},
		{"reference node missing", func(_ *testing.T, b *Bundle) {
			b.References[0].From = "automation/Notify-Triage#node-9/member_id"
		}, "node \"node-9\" does not exist"},
		{"reference target missing", func(_ *testing.T, b *Bundle) {
			b.References[0].To = "ref:agent/missing"
		}, "target resource"},
		{"reference target not agent", func(_ *testing.T, b *Bundle) {
			b.References[0].To = "ref:automation/Notify-Triage"
		}, "must be an agent"},
		{"duplicate reference", func(_ *testing.T, b *Bundle) {
			b.References = append(b.References, b.References[0])
		}, "duplicate reference"},
		{"name too long", func(_ *testing.T, b *Bundle) {
			automationResource(b).Spec.Name = strings.Repeat("a", 256)
			automationResource(b).Key = "automation/" + strings.Repeat("a", 256)
		}, "at most 255"},
		{"node type too long", func(_ *testing.T, b *Bundle) {
			automationResource(b).Spec.Nodes[0].Type = strings.Repeat("a", 101)
		}, "at most 100"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := parseAutomationBundle(t)
			c.mutate(t, b)
			err := Validate(b)
			if err == nil || !strings.Contains(allErrors(err), c.want) {
				t.Fatalf("Validate() = %v, want error containing %q", err, c.want)
			}
		})
	}
}

func TestAutomationKeyAllowsExportSuffix(t *testing.T) {
	b := parseAutomationBundle(t)
	automationResource(b).Key = "automation/Notify-Triage-2"
	b.References[0].From = "automation/Notify-Triage-2#node-1/member_id"
	if err := Validate(b); err != nil {
		t.Fatalf("Validate() = %v", err)
	}
}

func TestReferenceLocationRoundTrip(t *testing.T) {
	loc := ReferenceLocation{ResourceKey: "automation/Name", NodeKey: "node-1", Path: []string{"a/b", "c~d", "0"}}
	raw := loc.String()
	if raw != "automation/Name#node-1/a~1b/c~0d/0" {
		t.Fatalf("String() = %q", raw)
	}
	got, err := ParseReferenceLocation(raw)
	if err != nil {
		t.Fatalf("ParseReferenceLocation() = %v", err)
	}
	if got.ResourceKey != loc.ResourceKey || got.NodeKey != loc.NodeKey || len(got.Path) != 3 || got.Path[0] != "a/b" || got.Path[1] != "c~d" {
		t.Fatalf("parsed = %+v", got)
	}
}

func TestSetConfigPointerReplacesOnlyTargetField(t *testing.T) {
	raw := json.RawMessage(`{"member_id":null,"message":"keep","nested":{"id":null}}`)
	out, err := SetConfigPointer(raw, []string{"member_id"}, "new-id")
	if err != nil {
		t.Fatalf("SetConfigPointer() = %v", err)
	}
	if string(out) != `{"member_id":"new-id","message":"keep","nested":{"id":null}}` {
		t.Fatalf("out = %s", out)
	}
}

func TestDecodeJSONConfigRejectsDuplicateKeysAndTrailingTokens(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "duplicate top-level sensitive key",
			raw:  `{"api_key":"sk-live-secret","api_key":""}`,
			want: "duplicate key",
		},
		{
			name: "duplicate nested key",
			raw:  `{"headers":{"Authorization":"Bearer secret","Authorization":null}}`,
			want: "duplicate key",
		},
		{
			name: "trailing closing brace",
			raw:  `{"message":"hi"}}`,
			want: "trailing data",
		},
		{
			name: "trailing closing bracket",
			raw:  `{"message":"hi"}]`,
			want: "trailing data",
		},
		{
			name: "trailing JSON value",
			raw:  `{"message":"hi"} {}`,
			want: "trailing data",
		},
		{
			name: "trailing comma in object",
			raw:  `{"message":"hi",}`,
			want: "invalid JSON",
		},
		{
			name: "truncated object",
			raw:  `{"message":"hi"`,
			want: "invalid JSON",
		},
		{
			name: "missing comma between keys",
			raw:  `{"a":1 "b":2}`,
			want: "invalid JSON",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := DecodeJSONConfig([]byte(c.raw))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("DecodeJSONConfig(%s) = %v, want error containing %q", c.raw, err, c.want)
			}
		})
	}
}

func TestValidateRejectsDuplicateSensitiveKeyInNodeConfig(t *testing.T) {
	b := parseAutomationBundle(t)
	automationResource(b).Spec.Nodes[0].Config = json.RawMessage(`{"member_id":null,"api_key":"sk-live-secret","api_key":""}`)
	err := Validate(b)
	if err == nil || !strings.Contains(allErrors(err), "duplicate key") {
		t.Fatalf("Validate() = %v, want duplicate key error", err)
	}
}
