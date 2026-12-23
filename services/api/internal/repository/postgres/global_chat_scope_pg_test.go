package postgres

import (
	"context"
	"fmt"
	"testing"

	"github.com/google/uuid"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
)

// platformCtx returns a context carrying the user's scope over the global
// agents for action.
func (s *scopeFx) platformCtx(action string) context.Context {
	s.t.Helper()
	n, err := s.auth.ListPlatformScope(context.Background(), s.pr, action, "agent")
	if err != nil {
		s.t.Fatal(err)
	}
	return iam.WithScope(context.Background(), "agent", n)
}

// The global conversation list, Auto mode's candidates and the chat picker cover
// exactly the agents the caller's workspace roles allow, one page at a time.
func TestScopedGlobalChatLists(t *testing.T) {
	const act = `"actions":["conversations:read","conversations:write"]`
	allowAll := `{"effect":"Allow",` + act + `,"resources":["agent","agent/*"]}`
	policy := func(statements string) string { return `{"version":"1","statements":[` + statements + `]}` }

	for _, tc := range []struct {
		name string
		// policy is given the ids of agents 0-2; agent 1 has environment env.
		policy func(ids [3]string, env string) string
		want   []int
	}{
		{"no role", nil, nil},
		{"every agent", func([3]string, string) string { return policy(allowAll) }, []int{0, 1, 2}},
		{"one agent allowed", func(ids [3]string, _ string) string {
			return policy(`{"effect":"Allow",` + act + `,"resources":["agent/` + ids[1] + `"]}`)
		}, []int{1}},
		{"one agent denied", func(ids [3]string, _ string) string {
			return policy(allowAll + `,{"effect":"Deny",` + act + `,"resources":["agent/` + ids[1] + `"]}`)
		}, []int{0, 2}},
		{"agents of one environment", func(_ [3]string, env string) string {
			return policy(`{"effect":"Allow",` + act + `,"resources":["agent/*"],"conditions":{"StringEquals":{"agent.environment_id":"` + env + `"}}}`)
		}, []int{1}},
		{"denied by environment", func(_ [3]string, env string) string {
			return policy(allowAll + `,{"effect":"Deny",` + act + `,"resources":["agent/*"],"conditions":{"StringEquals":{"agent.environment_id":"` + env + `"}}}`)
		}, []int{0, 2}},
		{"other actions only", func([3]string, string) string {
			return policy(`{"effect":"Allow","actions":["agents:read"],"resources":["agent","agent/*"]}`)
		}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newScopeFx(t)
			repo := NewAgentRepository(f.db)
			env := uuid.New()
			pgExec(t, f.db, `INSERT INTO environments (id, project_id, name, slug, backend, secret_key_encrypted) VALUES ($1,$2,'E1','e1','docker','x')`, env, f.p)
			var ids [3]string
			index := map[uuid.UUID]int{}
			for i := range ids {
				a := f.fx.agent(nil, false)
				ids[i], index[a] = a.String(), i
				// Two chats per agent, so a page of one spans several agents.
				for range 2 {
					pgExec(t, f.db, `INSERT INTO agent_conversations (id, agent_id, trigger_type, actor_account_id) VALUES ($1,$2,'chat_message',$3)`, uuid.New(), a, f.u)
				}
			}
			pgExec(t, f.db, `UPDATE agents SET default_environment_id = $2 WHERE id = $1`, ids[1], env)
			if tc.policy != nil {
				f.fx.attach(f.fx.role(tc.policy(ids, env.String())), f.u, nil)
			}

			var candidates [3]int
			agents, err := repo.ListAllGlobalAgents(f.platformCtx("conversations:write"))
			if err != nil {
				t.Fatal(err)
			}
			for _, a := range agents {
				candidates[index[a.ID]]++
			}

			// pick pages through the picker's list one agent at a time.
			pick := func(ctx context.Context) (found [3]int) {
				var cursor *string
				for range 4 {
					page, more, err := repo.ListGlobalAgents(ctx, agentdom.AgentFilter{}, cursor, 1)
					if err != nil {
						t.Fatal(err)
					}
					if more && len(page) != 1 {
						t.Fatalf("a page has %d agents but more follow", len(page))
					}
					for _, a := range page {
						found[index[a.ID]]++
					}
					if !more {
						return found
					}
					next := agentdom.EncodeAgentCursor(page[0])
					cursor = &next
				}
				t.Fatal("pagination did not terminate")
				return found
			}
			picked, all := pick(f.platformCtx("conversations:write")), pick(context.Background())

			var chats [3]int
			filter := agentdom.ListConversationsFilter{GlobalOnly: true, ActorAccountID: &f.u}
			for pages := 0; ; pages++ {
				if pages > 6 {
					t.Fatal("pagination did not terminate")
				}
				page, more, err := repo.ListConversations(f.platformCtx("conversations:read"), filter, 1)
				if err != nil {
					t.Fatal(err)
				}
				if more && len(page) != 1 {
					t.Fatalf("a page has %d conversations but more follow", len(page))
				}
				for _, c := range page {
					chats[index[c.AgentID]]++
				}
				if !more {
					break
				}
				cursor := agentdom.EncodeConversationCursor(page[len(page)-1])
				filter.CursorAfter = &cursor
			}

			var wantAgents, wantChats [3]int
			for _, i := range tc.want {
				wantAgents[i], wantChats[i] = 1, 2
			}
			if candidates != wantAgents {
				t.Errorf("auto mode candidates per agent = %v, want %v", candidates, wantAgents)
			}
			if picked != wantAgents {
				t.Errorf("chattable agents = %v, want %v", picked, wantAgents)
			}
			if all != [3]int{1, 1, 1} {
				t.Errorf("unscoped list = %v, want every agent", all)
			}
			if chats != wantChats {
				t.Errorf("listed conversations per agent = %v, want %v", chats, wantChats)
			}
		})
	}
}

// A condition the query cannot express is an error, never an unfiltered result.
func TestGlobalChatAndAgentCountFailClosedOnUnmappedAttributes(t *testing.T) {
	f := newScopeFx(t)
	bad := &iam.Node{Kind: iam.NodeCond, Key: "agent.nope", Op: "In", Values: iam.ValueList{"x"}}
	repo := NewAgentRepository(f.db)
	ctx := iam.WithScope(context.Background(), "agent", bad)
	if _, _, err := repo.ListConversations(ctx, agentdom.ListConversationsFilter{GlobalOnly: true}, 10); err == nil {
		t.Error("ListConversations must fail")
	}
	if _, err := repo.ListAllGlobalAgents(ctx); err == nil {
		t.Error("ListAllGlobalAgents must fail")
	}
	ctx = iam.WithProjectScopes(context.Background(), "agent", map[string]*iam.Node{f.p.String(): bad})
	if _, err := NewProjectRepository(f.db).CountDistinctAgentsByProjects(ctx, []uuid.UUID{f.p}); err == nil {
		t.Error("CountDistinctAgentsByProjects must fail")
	}
}

// The workspace agent count covers the agents the caller may read in each
// project, and an agent in several projects once.
func TestScopedWorkspaceAgentCount(t *testing.T) {
	f := newScopeFx(t)
	p2, p3 := f.fx.project(), f.fx.project()
	f.fx.member(p2, f.u, false)
	f.fx.member(p3, f.u, false)
	shared, own1, own2, own3 := f.fx.agent(nil, false), f.fx.agent(&f.p, false), f.fx.agent(&p2, false), f.fx.agent(&p3, false)
	for agent, projects := range map[uuid.UUID][]uuid.UUID{shared: {f.p, p2, p3}, own1: {f.p}, own2: {p2}, own3: {p3}} {
		for _, p := range projects {
			f.fx.member(p, agent, false)
		}
	}
	repo := NewProjectRepository(f.db)
	all := []uuid.UUID{f.p, p2, p3}
	count := func(ctx context.Context) int64 {
		t.Helper()
		n, err := repo.CountDistinctAgentsByProjects(ctx, all)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	scoped := func() context.Context {
		t.Helper()
		ids := make([]string, len(all))
		for i, p := range all {
			ids[i] = p.String()
		}
		m, err := f.auth.ListScopes(context.Background(), f.pr, "agents:read", ids, "agent")
		if err != nil {
			t.Fatal(err)
		}
		return iam.WithProjectScopes(context.Background(), "agent", m)
	}
	check := func(what string, want int64) {
		t.Helper()
		if got := count(scoped()); got != want {
			t.Errorf("%s: count = %d, want %d", what, got, want)
		}
	}

	if got := count(context.Background()); got != 4 {
		t.Errorf("unscoped count = %d, want 4", got)
	}
	check("no role anywhere", 0)
	f.role(policyJSON("Allow", "agents:read", "project/*", ""))
	check("every agent of the first project", 2)
	f.fx.attach(f.fx.role(policyJSON("Allow", "agents:read", "project/*/agent/"+shared.String(), "")), f.u, &p2)
	check("plus the shared agent in the second, counted once", 2)
	f.fx.attach(f.fx.role(fmt.Sprintf(`{"version":"1","statements":[
		{"effect":"Allow","actions":["agents:read"],"resources":["project/*"]},
		{"effect":"Deny","actions":["agents:read"],"resources":["project/*/agent/%s"]}]}`, shared)), f.u, &p3)
	check("plus the third project without the shared agent, still readable elsewhere", 3)
}
