package e2e_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/google/uuid"

	bundledom "github.com/Paca-AI/api/internal/domain/configbundle"
	sprintdom "github.com/Paca-AI/api/internal/domain/sprint"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
	pgRepo "github.com/Paca-AI/api/internal/repository/postgres"
	configbundlesvc "github.com/Paca-AI/api/internal/service/configbundle"
)

type bundleEncryptor struct{}

func (bundleEncryptor) Encrypt(s string) (string, error) { return "enc:" + s, nil }
func (bundleEncryptor) Seal(s string) (string, error)    { return "sealed:" + s, nil }

func TestE2EBulkQueries(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	seedTaskMemberUser(t, env, "bulk-queries", "bulkqueries1")
	client, token := taskMemberLogin(t, env, "bulk-queries", "bulkqueries1")
	projID := createProjectForTasksViaAPI(t, env, client, token)
	project := uuid.MustParse(projID)
	owner, err := env.userRepo.FindByUsername(env.ctx, "bulk-queries")
	if err != nil {
		t.Fatal(err)
	}
	member := memberIDForUser(listProjectMembersViaAPI(t, env, client, token, projID), owner.ID.String())
	statuses := listTaskStatusesViaAPI(t, env, client, token, projID)
	doneID, todoID := statusIDByName(statuses, "Done"), statusIDByName(statuses, "Todo")

	task := func(title string, extra map[string]any) string {
		body := map[string]any{"title": title}
		for k, v := range extra {
			body[k] = v
		}
		id, _ := createTaskViaAPIWithBody(t, env, client, token, projID, body)["id"].(string)
		return id
	}

	t.Run("bulk update writes every field and keeps unlisted ones", func(t *testing.T) {
		a := task("a", map[string]any{"custom_fields": map[string]any{"keep": "a"}, "assignee_ids": []string{member}})
		b := task("b", nil)
		data := bulkTasksOK(t, env, client, token, projID, "bulk-update", map[string]any{
			"task_ids": []string{a, b}, "status_id": todoID, "importance": 7, "story_points": 3,
			"start_date": "2027-03-01T00:00:00Z", "due_date": "2027-03-04T00:00:00Z", "custom_fields": map[string]any{"new": "v"},
		})
		if updated, _ := data["updated"].([]any); len(updated) != 2 {
			t.Fatalf("updated = %v", data)
		}
		for _, id := range []string{a, b} {
			got := getTaskViaAPI(t, env, client, token, projID, id)
			if got["status_id"] != todoID || got["importance"] != float64(7) || got["story_points"] != float64(3) {
				t.Errorf("task %s = %v", id, got)
			}
			if fmt.Sprint(got["start_date"])[:10] != "2027-03-01" || fmt.Sprint(got["due_date"])[:10] != "2027-03-04" {
				t.Errorf("task %s start/due = %v %v", id, got["start_date"], got["due_date"])
			}
		}
		got := getTaskViaAPI(t, env, client, token, projID, a)
		if fields, _ := got["custom_fields"].(map[string]any); fields["keep"] != "a" || fields["new"] != "v" {
			t.Errorf("custom_fields = %v", got["custom_fields"])
		}
		if !slices.Equal(taskAssignees(got), []string{member}) {
			t.Errorf("assignees = %v", taskAssignees(got))
		}
	})

	t.Run("a blocker finished earlier in the batch no longer blocks", func(t *testing.T) {
		if _, err := env.db.ExecContext(env.ctx, `UPDATE projects SET settings = COALESCE(settings, '{}'::jsonb) || '{"enforce_blocking_links": true}' WHERE id = $1`, projID); err != nil {
			t.Fatal(err)
		}
		blocker, blocked := task("blocker", nil), task("blocked", nil)
		createTaskLinkViaAPI(t, env, client, token, projID, blocker, blocked, "blocks")
		data := bulkTasksOK(t, env, client, token, projID, "bulk-update", map[string]any{"task_ids": []string{blocked}, "status_id": doneID})
		if failed, _ := data["failed"].([]any); len(failed) != 1 {
			t.Fatalf("blocked alone: %v", data)
		}
		data = bulkTasksOK(t, env, client, token, projID, "bulk-update", map[string]any{"task_ids": []string{blocker, blocked}, "status_id": doneID})
		if updated, _ := data["updated"].([]any); len(updated) != 2 {
			t.Fatalf("blocker first: %v", data)
		}
	})

	t.Run("task positions upsert in one statement", func(t *testing.T) {
		a, b := uuid.MustParse(task("p1", nil)), uuid.MustParse(task("p2", nil))
		view := uuid.MustParse(createBacklogViewViaAPI(t, env, client, token, projID, "positions", "table"))
		group := "g"
		for _, items := range [][]sprintdom.MoveTaskInput{
			{{TaskID: a, Position: 1}, {TaskID: b, Position: 2}},
			{{TaskID: a, Position: 5, GroupKey: &group}, {TaskID: a, Position: 9, GroupKey: &group}},
		} {
			if err := env.viewSvc.BulkMoveTasks(env.ctx, project, view, items); err != nil {
				t.Fatal(err)
			}
		}
		got, err := env.viewRepo.ListTaskPositions(env.ctx, view)
		if err != nil {
			t.Fatal(err)
		}
		positions := map[uuid.UUID]float64{}
		for _, p := range got {
			positions[p.TaskID] = float64(p.Position)
		}
		if positions[a] != 9 || positions[b] != 2 {
			t.Errorf("positions = %v", positions)
		}
		if err := env.viewSvc.BulkMoveTasks(env.ctx, project, view, []sprintdom.MoveTaskInput{{TaskID: uuid.New()}}); err == nil {
			t.Error("an unknown task must be refused")
		}
	})

	t.Run("batch attribute load matches single loads", func(t *testing.T) {
		ids := []string{task("l1", map[string]any{"assignee_ids": []string{member}, "status_id": todoID}), task("l2", nil), uuid.NewString()}
		keys := []string{"task.sprint_id", "task.status_id", "task.status_category", "task.type_id", "task.reporter_id", "task.assignee_id"}
		for _, l := range pgRepo.NewIAMAttributeLoaders(env.db) {
			if l.Kind() != "task" {
				continue
			}
			many, err := l.(iam.BatchAttributeLoader).LoadMany(env.ctx, ids, projID, keys)
			if err != nil {
				t.Fatal(err)
			}
			if len(many) != 2 {
				t.Fatalf("LoadMany found %d tasks, want 2", len(many))
			}
			for _, id := range ids[:2] {
				one, err := l.Load(env.ctx, id, projID, keys)
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(one, many[id]) {
					t.Errorf("task %s: LoadMany %v, Load %v", id, many[id], one)
				}
			}
		}
	})

	t.Run("dependency map", func(t *testing.T) {
		watched, target := task("w", nil), task("t", nil)
		id := createAutomationViaAPI(t, env, client, token, projID, "deps")
		trigger := addAutomationNodeViaAPI(t, env, client, token, projID, id, "trigger", "predecessor_done",
			map[string]any{"watched_task_ids": []string{watched}, "target_task_id": target})
		action := addAutomationNodeViaAPI(t, env, client, token, projID, id, "action", "update_task", map[string]any{"update": map[string]any{"status_id": doneID}})
		addAutomationEdgeViaAPI(t, env, client, token, projID, id, trigger["id"].(string), action["id"].(string))
		activateAutomationViaAPI(t, env, client, token, projID, id)
		entries, err := env.automationSvc.DependencyMap(env.ctx, project)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 1 {
			t.Fatalf("entries = %+v", entries)
		}
	})

	t.Run("config bundle apply, export and preview", func(t *testing.T) {
		role := uuid.MustParse(projectRoleIDByName(t, env, client, token, projID, "Editor"))
		suffix := uuid.NewString()[:8]
		spec := func(n string) bundledom.AgentSpec {
			return bundledom.AgentSpec{
				Name: "Bundle " + n, Handle: "bundle-" + n + suffix, AgentType: "llm", LLMProvider: "openai", LLMModel: "gpt-4",
				MCPServers: []bundledom.MCPServer{{Name: "srv", Type: "stdio", Command: "run", Env: []bundledom.EnvVar{{Key: "TOKEN_" + n, Required: true}}}},
				Skills:     []bundledom.Skill{{Name: "one", Content: "c1"}, {Name: "two", Content: "c2"}},
				EnvVars:    []bundledom.EnvVar{{Key: "KEY_" + n, Required: true}},
			}
		}
		in := bundledom.Bundle{Schema: bundledom.SchemaV1}
		for _, n := range []string{"a", "b"} {
			s := spec(n)
			in.Resources = append(in.Resources, bundledom.Resource{Key: bundledom.CanonicalKey(bundledom.KindAgent, s.Handle), Kind: bundledom.KindAgent, Spec: bundledom.ResourceSpec{AgentSpec: s}})
			key := bundledom.CanonicalKey(bundledom.KindAgent, s.Handle)
			for _, target := range []bundledom.SecretTarget{{Key: key, Server: "srv", Var: "TOKEN_" + n}, {Key: key, Var: "KEY_" + n}} {
				in.SecretsRequired = append(in.SecretsRequired, target.String())
			}
		}
		slices.Sort(in.SecretsRequired)
		data, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		svc := configbundlesvc.New(env.agentRepo).WithEncryptor(bundleEncryptor{})
		opts := configbundlesvc.ImportOptions{RoleIDs: []uuid.UUID{role}, ActorID: &owner.ID}
		res, err := svc.Apply(env.ctx, project, data, opts)
		if err != nil {
			t.Fatal(err)
		}
		out, err := svc.Export(env.ctx, project, []uuid.UUID{res.Agents[0].ID, res.Agents[1].ID})
		if err != nil {
			t.Fatal(err)
		}
		for i, n := range []string{"a", "b"} {
			got, want := out.Resources[i].Spec.AgentSpec, spec(n)
			got.Limits = nil
			if !reflect.DeepEqual(got.Skills, want.Skills) || !reflect.DeepEqual(got.EnvVars, want.EnvVars) ||
				len(got.MCPServers) != 1 || !reflect.DeepEqual(got.MCPServers[0].Env, want.MCPServers[0].Env) || got.Handle != want.Handle {
				t.Errorf("export %s = %+v", n, got)
			}
		}
		var attached int
		if err := env.db.GetContext(env.ctx, &attached, `SELECT count(*) FROM role_attachments WHERE role_id = $1 AND account_id = ANY($2::uuid[])`,
			role, []string{res.Agents[0].ID.String(), res.Agents[1].ID.String()}); err != nil || attached != 2 {
			t.Errorf("role attachments = %d, %v", attached, err)
		}
		preview, err := svc.Preview(env.ctx, project, data, opts)
		if err != nil {
			t.Fatal(err)
		}
		if preview.CanApply || !preview.Resources[0].HandleConflict || !preview.Resources[1].HandleConflict {
			t.Errorf("preview after apply = %+v", preview)
		}
	})

}
