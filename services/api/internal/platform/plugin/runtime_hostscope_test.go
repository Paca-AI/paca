package plugin

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/tetratelabs/wazero/api"

	plugindom "github.com/Paca-AI/api/internal/domain/plugin"
	"github.com/Paca-AI/api/internal/platform/plugin/plugintest"
)

// recordingDB is a database/sql driver that returns one row of canned values
// for EXISTS checks, nothing otherwise, and records every statement's args.
type recordingDB struct {
	mu      sync.Mutex
	queries []recordedQuery
}

type recordedQuery struct {
	sql  string
	args []any
}

func (d *recordingDB) Connect(context.Context) (driver.Conn, error) { return d, nil }
func (d *recordingDB) Driver() driver.Driver                        { return nil }
func (d *recordingDB) Prepare(string) (driver.Stmt, error)          { return nil, driver.ErrSkip }
func (d *recordingDB) Close() error                                 { return nil }
func (d *recordingDB) Begin() (driver.Tx, error)                    { return nil, driver.ErrSkip }

func (d *recordingDB) QueryContext(_ context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	rec := recordedQuery{sql: q}
	for _, a := range args {
		rec.args = append(rec.args, a.Value)
	}
	d.mu.Lock()
	d.queries = append(d.queries, rec)
	d.mu.Unlock()
	if strings.Contains(q, "SELECT EXISTS") {
		return &rows{cols: []string{"exists"}, data: [][]driver.Value{{true}}}, nil
	}
	return &rows{cols: []string{"a"}}, nil
}

type rows struct {
	cols []string
	data [][]driver.Value
}

func (r *rows) Columns() []string { return r.cols }
func (r *rows) Close() error      { return nil }
func (r *rows) Next(dest []driver.Value) error {
	if len(r.data) == 0 {
		return io.EOF
	}
	copy(dest, r.data[0])
	r.data = r.data[1:]
	return nil
}

type recordingPublisher struct {
	mu        sync.Mutex
	published []map[string]any
	appended  []string
	flat      []map[string]any
}

func (p *recordingPublisher) Publish(_ context.Context, _ string, payload any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if m, ok := payload.(map[string]any); ok {
		p.published = append(p.published, m)
	}
	return nil
}

func (p *recordingPublisher) Append(_ context.Context, _, eventType string, _ any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.appended = append(p.appended, eventType)
	return nil
}

func (p *recordingPublisher) AppendFlat(_ context.Context, _ string, fields map[string]any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.flat = append(p.flat, fields)
	return nil
}

// hostCall loads a forwarding guest for fn as the plugin pluginName and calls
// the host function with args (strings, passed as pointer+length).
func hostCall(t *testing.T, ctx context.Context, services HostServices, pluginName, fn string, args ...string) []uint64 {
	t.Helper()
	params := slices.Repeat([]byte{plugintest.I64}, 2*len(args))
	results := []byte{plugintest.I32}
	if len(args) == 1 && fn != "activity_record" {
		results = []byte{plugintest.I64, plugintest.I64}
	}

	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, pluginName), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, pluginName, "backend.wasm"),
		plugintest.ForwardingGuest(fn, params, results), 0o600); err != nil {
		t.Fatal(err)
	}
	rt := NewRuntime(newLocalStore(StoreConfig{WASMDir: dir}), services,
		DefaultResourceLimits(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := rt.Load(context.Background(), plugindom.Plugin{
		ID: uuid.New(), Name: pluginName, Enabled: true,
		Manifest: plugindom.PluginManifest{
			Backend: &plugindom.BackendManifest{},
			// A trigger on the topic the tests emit, so an accepted emit
			// also reaches the automation stream.
			Automation: &plugindom.AutomationManifest{Triggers: []plugindom.AutomationNodeManifest{
				{Type: "time_logging.entry_created", EventTopic: "time_logging.entry_created"},
			}},
		},
	}); err != nil {
		t.Fatalf("load guest: %v", err)
	}
	t.Cleanup(func() { rt.Unload(context.Background(), pluginName) })

	mod := rt.plugins[pluginName].mods[0]
	var stack []uint64
	for _, a := range args {
		ptrLen, err := writeToMemory(ctx, mod, []byte(a))
		if err != nil {
			t.Fatal(err)
		}
		stack = append(stack, ptrLen...)
	}
	out, err := mod.ExportedFunction("call").Call(ctx, stack...)
	if err != nil {
		t.Fatalf("call %s: %v", fn, err)
	}
	if len(out) == 2 {
		body, err := readFromMemory(mod, out[0], out[1])
		if err != nil {
			t.Fatal(err)
		}
		var res struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(body, &res)
		if res.Error != "" {
			return []uint64{0}
		}
		return []uint64{1}
	}
	return []uint64{uint64(api.DecodeU32(out[0]))}
}

func projectRequest(projectID uuid.UUID) context.Context {
	return WithPluginRequest(context.Background(),
		&HTTPRequest{ProjectID: projectID.String(), UserID: uuid.NewString()})
}

// A request made in one project must not reach another project through the
// core read functions.
func TestCoreReads_ProjectRequestStaysInItsProject(t *testing.T) {
	mine, other := uuid.New(), uuid.New()

	for _, fn := range []string{"tasks_list", "project_get", "members_list"} {
		t.Run(fn, func(t *testing.T) {
			db := &recordingDB{}
			hostCall(t, projectRequest(mine), HostServices{DB: sql.OpenDB(db)}, "com.paca.probe", fn, other.String())
			if len(db.queries) != 0 {
				t.Fatalf("%s for another project ran %q", fn, db.queries[0].sql)
			}

			hostCall(t, projectRequest(mine), HostServices{DB: sql.OpenDB(db)}, "com.paca.probe", fn, mine.String())
			if len(db.queries) == 0 {
				t.Fatalf("%s for the request's own project ran no query", fn)
			}
		})
	}

	t.Run("task_get", func(t *testing.T) {
		db := &recordingDB{}
		hostCall(t, projectRequest(mine), HostServices{DB: sql.OpenDB(db)}, "com.paca.probe", "task_get", uuid.NewString())
		if len(db.queries) != 1 || !slices.Contains(db.queries[0].args, any(mine.String())) {
			t.Fatalf("task_get is not limited to the request's project: %+v", db.queries)
		}
	})
}

// Outside a project request (event handlers, global routes) plugins are
// trusted across projects, as they are through db_query.
func TestCoreReads_WithoutAProjectRequestAreUnscoped(t *testing.T) {
	for name, ctx := range map[string]context.Context{
		"no request":   context.Background(),
		"global route": WithPluginRequest(context.Background(), &HTTPRequest{UserID: uuid.NewString()}),
	} {
		t.Run(name, func(t *testing.T) {
			db := &recordingDB{}
			hostCall(t, ctx, HostServices{DB: sql.OpenDB(db)}, "com.paca.probe", "tasks_list", uuid.NewString())
			if len(db.queries) == 0 {
				t.Fatal("tasks_list ran no query")
			}
		})
	}
}

func TestEventEmit(t *testing.T) {
	mine, other := uuid.NewString(), uuid.NewString()
	inProject := projectRequest(uuid.MustParse(mine))

	for name, tc := range map[string]struct {
		plugin, topic, payload string
		ctx                    context.Context
		allowed                bool
	}{
		"own namespace":            {"com.paca.time-logging", "time_logging.entry_created", `{"project_id":"` + mine + `"}`, inProject, true},
		"own full id":              {"com.paca.example", "com.paca.example.hello.created", `{}`, inProject, true},
		"outside a request":        {"com.paca.time-logging", "time_logging.entry_created", `{"project_id":"` + other + `"}`, context.Background(), true},
		"core task event":          {"com.paca.probe", "task.updated", `{}`, inProject, false},
		"iam control message":      {"com.paca.probe", "iam.changed", `{}`, context.Background(), false},
		"user notification":        {"com.paca.probe", "notification.created", `{}`, context.Background(), false},
		"core name as namespace":   {"com.evil.task", "task.updated", `{}`, context.Background(), false},
		"core name as plugin id":   {"iam.changed", "iam.changed.now", `{}`, context.Background(), false},
		"another plugin's trigger": {"com.paca.probe", "time_logging.entry_created", `{}`, context.Background(), false},
		"bare namespace":           {"com.paca.probe", "probe", `{}`, context.Background(), false},
		"another project":          {"com.paca.time-logging", "time_logging.entry_created", `{"project_id":"` + other + `"}`, inProject, false},
		"another project, by case": {"com.paca.time-logging", "time_logging.entry_created", `{"Project_ID":"` + other + `"}`, inProject, false},
		"project id not a string":  {"com.paca.time-logging", "time_logging.entry_created", `{"project_id":[1]}`, inProject, false},
	} {
		t.Run(name, func(t *testing.T) {
			pub := &recordingPublisher{}
			got := hostCall(t, tc.ctx, HostServices{Publisher: pub}, tc.plugin, "event_emit", tc.topic, tc.payload)
			if (got[0] == 1) != tc.allowed {
				t.Fatalf("event_emit returned %d, want allowed=%v", got[0], tc.allowed)
			}
			if !tc.allowed && (len(pub.published) != 0 || len(pub.appended) != 0) {
				t.Fatalf("refused event was published: %v %v", pub.published, pub.appended)
			}
			if tc.allowed && len(pub.published) != 1 {
				t.Fatalf("published %d events, want 1", len(pub.published))
			}
		})
	}
}

func TestActivityRecord_Types(t *testing.T) {
	for activityType, allowed := range map[string]bool{
		// What the published plugins record.
		"task.time_log.created":       true,
		"task.checklist.updated":      true,
		"task.checklist_item.deleted": true,
		"task.bdd_scenario.created":   true,
		"probe.thing.done":            true,

		"task.created":             false,
		"task.updated":             false,
		"task.comment.added":       false,
		"task.link.added":          false,
		"task.attachment.added":    false,
		"task.auto_assign.skipped": false,
		"comment":                  false,
		"agent.session.started":    false,
		"automation.applied":       false,
		"iam.changed":              false,
		"doc.updated":              false,
		"task":                     false,
	} {
		t.Run(activityType, func(t *testing.T) {
			pub := &recordingPublisher{}
			services := HostServices{DB: sql.OpenDB(&recordingDB{}), Publisher: pub}
			payload, _ := json.Marshal(map[string]any{"task_id": uuid.NewString(), "activity_type": activityType})
			got := hostCall(t, projectRequest(uuid.New()), services, "com.paca.probe", "activity_record", string(payload))
			if (got[0] == 1) != allowed {
				t.Fatalf("activity_record(%q) returned %d, want allowed=%v", activityType, got[0], allowed)
			}
			if !allowed && len(pub.flat) != 0 {
				t.Fatalf("refused activity was recorded: %v", pub.flat)
			}
		})
	}
}

// No plugin may produce a topic the core itself publishes, however it is
// named. registry.json lists them, so a new core topic is covered when added.
func TestCoreTopicsCannotBeForged(t *testing.T) {
	raw, err := os.ReadFile("../../events/registry.json")
	if err != nil {
		t.Fatal(err)
	}
	var reg struct {
		Realtime []struct {
			Topic string `json:"topic"`
		} `json:"realtime"`
		NotRealtime map[string]string `json:"not_realtime"`
	}
	if err := json.Unmarshal(raw, &reg); err != nil {
		t.Fatal(err)
	}
	topics := []string{"comment"}
	for _, e := range reg.Realtime {
		topics = append(topics, e.Topic)
	}
	for topic := range reg.NotRealtime {
		topics = append(topics, topic)
	}
	for _, topic := range topics {
		segments := strings.Split(topic, ".")
		// The plugins whose namespace matches the topic as closely as any can.
		for _, impostor := range []string{"com.evil." + segments[0], "com.evil." + segments[min(1, len(segments)-1)]} {
			if mayEmitTopic(impostor, topic) {
				t.Errorf("%s may emit core topic %q", impostor, topic)
			}
			if mayRecordActivity(impostor, topic) {
				t.Errorf("%s may record core activity %q", impostor, topic)
			}
		}
	}
}
