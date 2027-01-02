package e2e_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// An exported n8n workflow becomes one inactive automation, which can be
// activated as it is when none of its steps needs a task.
func TestN8nWorkflowImport(t *testing.T) {
	f := newBulkFx(t, "n8nimport")
	workflow := `{"name":"Nightly ping","nodes":[
		{"name":"Every night","type":"n8n-nodes-base.scheduleTrigger","typeVersion":1.2,"position":[0,0],
		 "parameters":{"rule":{"interval":[{"triggerAtHour":2,"triggerAtMinute":0}]}}},
		{"name":"Ping","type":"n8n-nodes-base.httpRequest","typeVersion":4.2,"position":[200,0],
		 "parameters":{"url":"https://example.com/ping","sendHeaders":true,"headerParameters":{"parameters":[
			{"name":"Authorization","value":"Bearer canary-token"}]}}}],
		"connections":{"Every night":{"main":[[{"node":"Ping","type":"main","index":0}]]}},
		"settings":{"timezone":"UTC"}}`
	automations := func() int {
		var n int
		if err := f.env.db.GetContext(f.env.ctx, &n, `SELECT count(*) FROM automations WHERE project_id = $1`, uuid.MustParse(f.projID)); err != nil {
			t.Fatal(err)
		}
		return n
	}

	p := f.ok(http.MethodPost, "/config-bundles/n8n/preview", map[string]any{"workflow": workflow})
	if p["can_apply"] != true || p["name"] != "Nightly ping" || automations() != 0 {
		t.Fatalf("preview = %+v, automations = %d", p, automations())
	}

	res := f.ok(http.MethodPost, "/config-bundles/n8n/apply", map[string]any{"workflow": workflow})
	created, _ := res["automations"].([]any)
	if len(created) != 1 || automations() != 1 {
		t.Fatalf("apply = %+v", res)
	}
	path := "/automations/" + created[0].(map[string]any)["id"].(string)
	var stored string
	if err := f.env.db.GetContext(f.env.ctx, &stored, `SELECT string_agg(n.config::text, ' ') FROM automation_nodes n JOIN automations a ON a.id = n.automation_id WHERE a.project_id = $1 AND a.status = 'inactive'`, uuid.MustParse(f.projID)); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored, "canary") || !strings.Contains(stored, "https://example.com/ping") {
		t.Errorf("stored config = %s", stored)
	}
	f.ok(http.MethodPost, path+"/activate", nil)

	for name, body := range map[string]map[string]any{
		"taken name":       {"workflow": workflow},
		"unsupported node": {"workflow": strings.Replace(workflow, "base.httpRequest", "base.slack", 1), "name": "Other"},
		"not a workflow":   {"workflow": `{"schema":"paca.config/v1","resources":[]}`},
		"no workflow":      {},
	} {
		if st, e := f.call(f.client, f.token, http.MethodPost, "/config-bundles/n8n/apply", body); st != http.StatusBadRequest {
			t.Errorf("%s: status %d %+v", name, st, e)
		}
	}
	client, token, _ := f.member(nil)
	for _, op := range []string{"preview", "apply"} {
		if st, e := f.call(client, token, http.MethodPost, "/config-bundles/n8n/"+op, map[string]any{"workflow": workflow, "name": "Denied"}); st != http.StatusForbidden {
			t.Errorf("%s without workflows:write: status %d %+v", op, st, e)
		}
	}
	if got := automations(); got != 1 {
		t.Errorf("automations = %d, want 1", got)
	}
}
