package n8nimport

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	automationdom "github.com/Paca-AI/api/internal/domain/automation"
)

const scheduleNode = `{"id":"1","name":"Every day","type":"n8n-nodes-base.scheduleTrigger","typeVersion":1.2,"position":[0,10],
	"parameters":{"rule":{"interval":[{"triggerAtHour":9,"triggerAtMinute":30}]}}}`

// node returns one n8n node named "Step".
func node(nodeType string, version float64, parameters string) string {
	return fmt.Sprintf(`{"name":"Step","type":"n8n-nodes-base.%s","typeVersion":%g,"position":[200,10],"parameters":%s}`, nodeType, version, parameters)
}

// workflow puts the nodes after the schedule trigger, each connected to the
// next one's input.
func workflow(nodes ...string) string {
	return fmt.Sprintf(`{"name":"Daily report","nodes":[%s],"connections":{"Every day":{"main":[[{"node":"Step","type":"main","index":0}]]}},
		"settings":{"timezone":"Asia/Kolkata","executionOrder":"v1"}}`, strings.Join(append([]string{scheduleNode}, nodes...), ","))
}

func convert(t *testing.T, data string) *Result {
	t.Helper()
	res, err := Convert([]byte(data))
	if err != nil {
		t.Fatalf("Convert() = %v", err)
	}
	return res
}

// step converts one node after the trigger and returns it.
func step(t *testing.T, nodeType string, version float64, parameters string) (*Result, Node) {
	t.Helper()
	res := convert(t, workflow(node(nodeType, version, parameters)))
	return res, res.Nodes[1]
}

func wantSupported(t *testing.T, res *Result) {
	t.Helper()
	if len(res.Unsupported) > 0 {
		t.Fatalf("unsupported = %+v", res.Unsupported)
	}
}

func wantUnsupported(t *testing.T, res *Result, text string) {
	t.Helper()
	if !slices.ContainsFunc(res.Unsupported, func(i Issue) bool { return strings.Contains(i.Message, text) }) {
		t.Fatalf("unsupported = %+v, want a message with %q", res.Unsupported, text)
	}
}

// scheduled is a workflow that runs on one n8n schedule rule.
func scheduled(interval string) string {
	return strings.Replace(workflow(node("wait", 1, `{}`)), `{"triggerAtHour":9,"triggerAtMinute":30}`, interval, 1)
}

func TestConvertSchedule(t *testing.T) {
	for _, tt := range []struct{ interval, want string }{
		{`{"field":"minutes"}`, "*/5 * * * *"},
		{`{"field":"minutes","minutesInterval":15}`, "*/15 * * * *"},
		{`{"field":"hours","hoursInterval":6,"triggerAtMinute":20}`, "20 */6 * * *"},
		{`{"triggerAtHour":9}`, "0 9 * * *"},
		{`{"field":"weeks","triggerAtDay":[1,5],"triggerAtHour":8}`, "0 8 * * 1,5"},
		{`{"field":"weeks"}`, "0 0 * * 0"},
		{`{"field":"months","monthsInterval":3,"triggerAtDayOfMonth":15}`, "0 0 15 */3 *"},
		{`{"field":"cronExpression","expression":"0 0 9 * * 1-5"}`, "0 9 * * 1-5"},
		{`{"field":"cronExpression","expression":"15 10 * * *"}`, "15 10 * * *"},
	} {
		t.Run(tt.want, func(t *testing.T) {
			res := convert(t, scheduled(tt.interval))
			wantSupported(t, res)
			var cfg automationdom.TriggerConfig
			if err := json.Unmarshal(res.Nodes[0].Config, &cfg); err != nil {
				t.Fatal(err)
			}
			if res.Nodes[0].Type != "cron" || cfg.CronExpression != tt.want || cfg.Timezone != "Asia/Kolkata" {
				t.Fatalf("type %q, config %+v, want %q", res.Nodes[0].Type, cfg, tt.want)
			}
		})
	}
}

func TestConvertScheduleUnsupported(t *testing.T) {
	for _, interval := range []string{
		`{"field":"seconds","secondsInterval":30}`,
		`{"field":"minutes","minutesInterval":7}`,
		`{"field":"hours","hoursInterval":0}`,
		`{"field":"days","daysInterval":2}`,
		`{"field":"weeks","weeksInterval":2}`,
		`{"field":"weeks","triggerAtDay":[7]}`,
		`{"field":"months","monthsInterval":5}`,
		`{"field":"cronExpression","expression":"30 0 9 * * *"}`,
		`{"field":"cronExpression","expression":"99 9 * * *"}`,
		`{"field":"cronExpression","expression":"={{ $json.cron }}"}`,
		`{"triggerAtHour":9},{"triggerAtHour":17}`,
	} {
		t.Run(interval, func(t *testing.T) {
			res := convert(t, scheduled(interval))
			if len(res.Unsupported) == 0 {
				t.Fatalf("converted to %s", res.Nodes[0].Config)
			}
		})
	}
}

func TestConvertWebhook(t *testing.T) {
	hook := func(parameters string) string {
		return `{"name":"Hook","nodes":[{"name":"Hook","type":"n8n-nodes-base.webhook","typeVersion":2,"webhookId":"abc","position":[0,0],"parameters":` + parameters + `}],"connections":{}}`
	}
	res := convert(t, hook(`{"httpMethod":"POST","path":"orders","authentication":"headerAuth","options":{}}`))
	wantSupported(t, res)
	if res.Nodes[0].Kind != "trigger" || res.Nodes[0].Type != "api_trigger" || !slices.Equal(res.SecretsRequired, []string{"Hook: API trigger token"}) {
		t.Fatalf("result = %+v", res)
	}
	wantUnsupported(t, convert(t, hook(`{"path":"orders"}`)), "listens for GET")
	wantUnsupported(t, convert(t, hook(`{"httpMethod":"POST","responseMode":"lastNode"}`)), "answers immediately")
	wantUnsupported(t, convert(t, hook(`{"httpMethod":"POST","options":{"ipWhitelist":"10.0.0.1"}}`)), `"options.ipWhitelist"`)
}

func TestConvertWait(t *testing.T) {
	for _, tt := range []struct {
		version    float64
		parameters string
		want       string
	}{
		{1.1, `{"amount":2,"unit":"hours"}`, `{"wait_minutes":120}`},
		{1.1, `{"amount":120}`, `{"wait_minutes":2}`},
		{1, `{}`, `{"wait_minutes":60}`},
	} {
		res, got := step(t, "wait", tt.version, tt.parameters)
		wantSupported(t, res)
		if got.Type != "wait" || string(got.Config) != tt.want {
			t.Errorf("%s = %s %s, want %s", tt.parameters, got.Type, got.Config, tt.want)
		}
	}
	for _, parameters := range []string{
		`{}`, `{"amount":90}`, `{"amount":0,"unit":"hours"}`, `{"amount":1e300,"unit":"days"}`, `{"amount":9999999999,"unit":"days"}`,
		`{"resume":"webhook"}`, `{"amount":"={{ $json.minutes }}","unit":"minutes"}`,
	} {
		if res, got := step(t, "wait", 1.1, parameters); len(res.Unsupported) == 0 {
			t.Errorf("%s converted to %s", parameters, got.Config)
		}
	}
}

func TestConvertSet(t *testing.T) {
	res, got := step(t, "set", 3.4, `{"assignments":{"assignments":[
		{"id":"a","name":"title","value":"Weekly report","type":"string"},
		{"id":"b","name":"story_points","value":3,"type":"number"},
		{"id":"c","name":"tags","value":"[\"ops\",\"weekly\"]","type":"array"},
		{"id":"d","name":"due_date","value":"2026-12-01T09:00:00Z","type":"string"}]},"options":{}}`)
	wantSupported(t, res)
	want := `{"update":{"title":"Weekly report","story_points":3,"due_date":"2026-12-01T09:00:00Z","tags":["ops","weekly"]}}`
	if got.Type != "update_task" || string(got.Config) != want {
		t.Fatalf("got %s %s, want %s", got.Type, got.Config, want)
	}
	res, got = step(t, "set", 3.2, `{"fields":{"values":[{"name":"importance","type":"numberValue","numberValue":"2"}]},"options":{}}`)
	wantSupported(t, res)
	if string(got.Config) != `{"update":{"importance":2}}` {
		t.Fatalf("v3.2 config = %s", got.Config)
	}

	for name, a := range map[string]string{
		"unknown field":   `{"name":"customer","value":"x"}`,
		"expression":      `{"name":"title","value":"={{ $json.title }}"}`,
		"Paca template":   `{"name":"title","value":"{{task.title}}"}`,
		"fraction":        `{"name":"story_points","value":1.5}`,
		"local date":      `{"name":"due_date","value":"2026-12-01T09:00:00"}`,
		"list of numbers": `{"name":"tags","value":[1]}`,
		"set twice":       `{"name":"title","value":"a"},{"name":"title","value":"b"}`,
	} {
		if res, got := step(t, "set", 3.4, `{"assignments":{"assignments":[`+a+`]}}`); len(res.Unsupported) == 0 {
			t.Errorf("%s converted to %s", name, got.Config)
		}
	}
	res, _ = step(t, "set", 3.4, `{"mode":"raw","jsonOutput":"{}"}`)
	wantUnsupported(t, res, "manual mapping")
}

func condition(left, kind, operation, right string) string {
	return fmt.Sprintf(`{"id":"c","leftValue":%q,"rightValue":%s,"operator":{"type":%q,"operation":%q}}`, left, right, kind, operation)
}

func group(combinator string, conditions ...string) string {
	return fmt.Sprintf(`{"combinator":%q,"options":{"caseSensitive":true,"leftValue":"","typeValidation":"strict","version":2},"conditions":[%s]}`, combinator, strings.Join(conditions, ","))
}

func TestConvertIf(t *testing.T) {
	branch := func(tree string) string {
		return `{"branches":[{"handle":"true","label":"true","tree":` + tree + `}]}`
	}
	for _, tt := range []struct {
		name       string
		version    float64
		parameters string
		want       string
	}{
		{"one condition", 2.2, `{"conditions":` + group("and", condition("={{ $json.title }}", "string", "contains", `"bug"`)) + `}`,
			branch(`{"field":"title","operator":"contains","value":"bug"}`)},
		{"combined", 2.2, `{"conditions":` + group("or",
			condition(`={{ $json["importance"] }}`, "number", "gte", `3`),
			condition("={{ $json.body.tags }}", "array", "notContains", `"done"`)) + `}`,
			branch(`{"op":"or","children":[{"op":"or","children":[{"field":"importance","operator":"greater_than","value":3},{"field":"importance","operator":"equals","value":3}]},{"op":"not","children":[{"field":"tags","operator":"contains","value":"done"}]}]}`)},
		{"no value", 2, `{"conditions":` + group("and", condition("={{ $json.due_date }}", "dateTime", "notEmpty", `""`)) + `}`,
			branch(`{"field":"due_date","operator":"is_not_empty"}`)},
		{"version 1", 1, `{"conditions":{"string":[{"value1":"={{ $json.title }}","value2":"Bug"}],"number":[{"value1":"={{$json.story_points}}","operation":"larger","value2":5}]}}`,
			branch(`{"op":"and","children":[{"field":"title","operator":"equals","value":"Bug"},{"field":"story_points","operator":"greater_than","value":5}]}`)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			res, got := step(t, "if", tt.version, tt.parameters)
			wantSupported(t, res)
			if got.Kind != "condition" || string(got.Config) != tt.want {
				t.Fatalf("config = %s\nwant     %s", got.Config, tt.want)
			}
		})
	}
}

func TestConvertIfUnsupported(t *testing.T) {
	title := "={{ $json.title }}"
	for name, conditions := range map[string]string{
		"none":                 group("and"),
		"other field":          group("and", condition("={{ $json.customer }}", "string", "equals", `"x"`)),
		"calculated left side": group("and", condition("={{ $json.title.length }}", "number", "gt", `1`)),
		"fixed left side":      group("and", condition("title", "string", "equals", `"x"`)),
		"expression on right":  group("and", condition(title, "string", "equals", `"={{ $now }}"`)),
		"regex":                group("and", condition(title, "string", "regex", `"^a"`)),
		"wrong type":           group("and", condition(title, "number", "equals", `1`)),
		"required field empty": group("and", condition("={{ $json.importance }}", "number", "empty", `""`)),
		"date without offset":  group("and", condition("={{ $json.due_date }}", "dateTime", "after", `"2026-12-01"`)),
		"ignoring case":        strings.Replace(group("and", condition(title, "string", "equals", `"x"`)), `"caseSensitive":true`, `"caseSensitive":false`, 1),
		"one of two":           group("or", condition(title, "string", "equals", `"x"`), condition("={{ $json.customer }}", "string", "equals", `"x"`)),
	} {
		if res, got := step(t, "if", 2.2, `{"conditions":`+conditions+`}`); len(res.Unsupported) == 0 {
			t.Errorf("%s converted to %s", name, got.Config)
		}
	}
}

func TestConvertSwitchBranches(t *testing.T) {
	rule := func(value string) string {
		return `{"conditions":` + group("and", condition("={{ $json.title }}", "string", "equals", `"`+value+`"`)) + `,"renameOutput":true,"outputKey":"` + value + `"}`
	}
	parameters := `{"rules":{"values":[` + rule("Bug") + `,` + rule("Task") + `]},"options":{"fallbackOutput":"extra"}}`
	data := fmt.Sprintf(`{"name":"Route","nodes":[%s,%s,
		{"name":"A","type":"n8n-nodes-base.wait","typeVersion":1,"parameters":{}},
		{"name":"B","type":"n8n-nodes-base.wait","typeVersion":1,"parameters":{}},
		{"name":"C","type":"n8n-nodes-base.wait","typeVersion":1,"parameters":{}}],
		"connections":{"Every day":{"main":[[{"node":"Step","type":"main","index":0}]]},
		"Step":{"main":[[{"node":"A","type":"main","index":0}],[{"node":"B","type":"main","index":0}],[{"node":"C","type":"main","index":0}]]}}}`,
		scheduleNode, node("switch", 3.2, parameters))
	res := convert(t, data)
	wantSupported(t, res)
	var handles []string
	for _, e := range res.Edges {
		handles = append(handles, e.SourceHandle+">"+e.To)
	}
	slices.Sort(handles)
	if want := []string{">node-2", "else>node-5", "output_1>node-3", "output_2>node-4"}; !slices.Equal(handles, want) {
		t.Fatalf("edges = %v, want %v", handles, want)
	}

	wantUnsupported(t, convert(t, strings.Replace(data, `"fallbackOutput":"extra"`, `"fallbackOutput":"none"`, 1)), "output 3")
	wantUnsupported(t, convert(t, strings.Replace(data, `"fallbackOutput":"extra"`, `"allMatchingOutputs":true`, 1)), "first matching output")
}

func TestConvertHTTPRequest(t *testing.T) {
	res, got := step(t, "httpRequest", 4.2, `{"method":"POST","url":"https://example.com/report?team=ops",
		"sendQuery":true,"queryParameters":{"parameters":[{"name":"q","value":"a b"}]},
		"sendHeaders":true,"headerParameters":{"parameters":[{"name":"X-Source","value":"n8n"}]},
		"sendBody":true,"specifyBody":"json","jsonBody":"{\"text\":\"Done\",\"count\":12345678901234567890}","options":{"redirect":{"redirect":{}}}}`)
	wantSupported(t, res)
	want := `{"method":"POST","url":"https://example.com/report?team=ops\u0026q=a+b","headers":{"Content-Type":"application/json","X-Source":"n8n"},"body":"{\"count\":12345678901234567890,\"text\":\"Done\"}"}`
	if got.Type != "call_api" || string(got.Config) != want {
		t.Fatalf("config = %s\nwant     %s", got.Config, want)
	}
	if len(res.SecretsRequired) > 0 {
		t.Fatalf("secrets = %v", res.SecretsRequired)
	}

	for name, parameters := range map[string]string{
		"old version method": `{"method":"HEAD","url":"https://example.com"}`,
		"expression url":     `{"url":"=https://example.com/{{ $json.id }}"}`,
		"template url":       `{"url":"https://example.com/{{task.id}}"}`,
		"other scheme":       `{"url":"file:///etc/passwd"}`,
		"no url":             `{}`,
		"oauth":              `{"url":"https://example.com","authentication":"genericCredentialType","genericAuthType":"oAuth2Api"}`,
		"predefined":         `{"url":"https://example.com","authentication":"predefinedCredentialType","nodeCredentialType":"slackApi"}`,
		"timeout":            `{"url":"https://example.com","options":{"timeout":5000}}`,
		"multipart":          `{"url":"https://example.com","sendBody":true,"contentType":"multipart-form-data"}`,
		"unknown parameter":  `{"url":"https://example.com","futureOption":"on"}`,
	} {
		if res, got := step(t, "httpRequest", 4.2, parameters); len(res.Unsupported) == 0 {
			t.Errorf("%s converted to %s", name, got.Config)
		}
	}
}

// Every credential in the file is the word below, or ends in it, so any output
// that contains it leaks one.
func TestConvertNeverKeepsSecrets(t *testing.T) {
	const canary = "Abc123canaryXYZ789value"
	for name, tt := range map[string]struct {
		parameters string
		secret     string
	}{
		"header":          {`{"url":"https://example.com","sendHeaders":true,"headerParameters":{"parameters":[{"name":"X-Api-Key","value":"CANARY"}]}}`, "header X-Api-Key"},
		"cookie":          {`{"url":"https://example.com","sendHeaders":true,"headerParameters":{"parameters":[{"name":"Cookie","value":"s=CANARY"}]}}`, "header Cookie"},
		"harmless name":   {`{"url":"https://example.com","sendHeaders":true,"headerParameters":{"parameters":[{"name":"X-Team","value":"Bearer CANARY"}]}}`, "header X-Team"},
		"query in url":    {`{"url":"https://example.com/?access_token=CANARY&page=1"}`, "query parameter access_token"},
		"query parameter": {`{"url":"https://example.com/","sendQuery":true,"queryParameters":{"parameters":[{"name":"key","value":"CANARY"}]}}`, "query parameter key"},
		"url user":        {`{"url":"https://user:CANARY@example.com/"}`, "user name and password of the URL"},
		"url path":        {`{"url":"https://hooks.example.com/services/T0/CANARY"}`, "URL path"},
		"json body":       {`{"url":"https://example.com","sendBody":true,"specifyBody":"json","jsonBody":"{\"auth\":{\"password\":\"CANARY\"}}"}`, "body.auth"},
		"body field":      {`{"url":"https://example.com","sendBody":true,"bodyParameters":{"parameters":[{"name":"client_secret","value":"CANARY"}]}}`, "body.client_secret"},
		"form field":      {`{"url":"https://example.com","sendBody":true,"contentType":"form-urlencoded","bodyParameters":{"parameters":[{"name":"token","value":"CANARY"}]}}`, "body field token"},
		"raw body":        {`{"url":"https://example.com","sendBody":true,"contentType":"raw","rawContentType":"text/plain","body":"password=CANARY"}`, "body"},
		"credential":      {`{"url":"https://example.com","authentication":"genericCredentialType","genericAuthType":"httpBearerAuth"}`, "header Authorization"},
		"invalid url":     {`{"url":"https://exa mple.com/CANARY"}`, ""},
		"unknown option":  {`{"url":"https://example.com","options":{"proxy":"http://u:CANARY@proxy"}}`, ""},
		"switched off":    {`{"url":"https://example.com","sendBody":false,"jsonBody":"CANARY"}`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			res, _ := step(t, "httpRequest", 4.2, strings.ReplaceAll(tt.parameters, "CANARY", canary))
			if out, _ := json.Marshal(res); strings.Contains(string(out), canary) {
				t.Errorf("result has the secret: %s", out)
			}
			if tt.secret != "" && !slices.Contains(res.SecretsRequired, "Step: "+tt.secret) {
				t.Errorf("secrets = %v, want %q", res.SecretsRequired, tt.secret)
			}
		})
	}
}

func TestConvertReportsWhatItCannotKeep(t *testing.T) {
	wait := node("wait", 1, `{}`)
	with := func(extra string) string { return strings.Replace(wait, `"parameters"`, extra+`,"parameters"`, 1) }
	for name, tt := range map[string]struct{ data, want string }{
		"unknown type":   {workflow(node("slack", 2, `{}`)), "no equivalent"},
		"unknown major":  {workflow(node("httpRequest", 2, `{}`)), "version 2"},
		"disabled":       {workflow(with(`"disabled":true`)), "disabled"},
		"retry":          {workflow(with(`"retryOnFail":true`)), `"retryOnFail"`},
		"continue":       {workflow(with(`"onError":"continueRegularOutput"`)), `"onError"`},
		"no trigger":     {`{"nodes":[` + wait + `],"connections":{}}`, "no trigger"},
		"unknown target": {strings.Replace(workflow(wait), `"node":"Step"`, `"node":"Gone"`, 1), `"Gone"`},
		"second input":   {strings.Replace(workflow(wait), `"index":0`, `"index":1`, 1), "an input Paca does not have"},
		"AI connection":  {strings.Replace(workflow(wait), `{"main":`, `{"ai_tool":`, 1), `"ai_tool"`},
	} {
		t.Run(name, func(t *testing.T) { wantUnsupported(t, convert(t, tt.data), tt.want) })
	}

	// What n8n always writes, and its own notes, do not block an import.
	res := convert(t, strings.Replace(workflow(with(`"onError":"stopWorkflow","disabled":false,"notes":"why"`),
		`{"name":"Note","type":"n8n-nodes-base.stickyNote","typeVersion":1,"parameters":{"content":"hi"}}`),
		`"settings":{`, `"pinData":{"Step":[{"json":{"a":1}}]},"settings":{"errorWorkflow":"abc",`, 1))
	wantSupported(t, res)
	if len(res.Nodes) != 2 || len(res.Edges) != 1 || res.Nodes[1].PosX != 320 {
		t.Fatalf("result = %+v", res)
	}
	var warnings strings.Builder
	for _, w := range res.Warnings {
		warnings.WriteString(w.Message + "\n")
	}
	for _, want := range []string{"sticky notes", "pinned test data", `"errorWorkflow"`, "its notes"} {
		if !strings.Contains(warnings.String(), want) {
			t.Errorf("warnings = %q, want %q", warnings.String(), want)
		}
	}
}

// After an HTTP Request, $json is its response. Reading the task instead would
// silently change what the condition means.
func TestConvertConditionAfterHTTPRequest(t *testing.T) {
	res := convert(t, fmt.Sprintf(`{"name":"x","nodes":[%s,
		{"name":"Call","type":"n8n-nodes-base.httpRequest","typeVersion":4.2,"parameters":{"url":"https://example.com"}},%s],
		"connections":{"Every day":{"main":[[{"node":"Call","type":"main","index":0}]]},"Call":{"main":[[{"node":"Step","type":"main","index":0}]]}}}`,
		scheduleNode, node("if", 2.2, `{"conditions":`+group("and", condition("={{ $json.title }}", "string", "equals", `"ok"`))+`}`)))
	wantUnsupported(t, res, "output of an earlier node")
}

func TestConvertRejectsOtherFiles(t *testing.T) {
	for _, data := range []string{
		``, `[]`, `{}`, `{"nodes":[],"connections":{}}`, `{"nodes":[{}],"connections":{}}`, `{"nodes":[` + scheduleNode + `]}`,
		`{"nodes":[` + scheduleNode + `,` + scheduleNode + `],"connections":{}}`,
		`{"nodes":[` + scheduleNode + `],"nodes":[],"connections":{}}`,
		`{"nodes":` + strings.Repeat("[", 5000) + strings.Repeat("]", 5000) + `}`,
		`{"nodes":"` + strings.Repeat("a", 1<<20) + `"}`,
	} {
		if _, err := Convert([]byte(data)); err == nil {
			t.Errorf("accepted %.60s", data)
		}
	}
}
