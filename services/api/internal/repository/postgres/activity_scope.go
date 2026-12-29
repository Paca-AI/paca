package postgres

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/Paca-AI/api/internal/events"
)

// activityScopes names, for each activity entity type that is an IAM resource
// kind, the scope its entries follow and the table holding its attributes.
var activityScopes = []struct {
	entity      events.EntityType
	kind, table string
	cols        scopeColumns
}{
	{events.EntityTask, "task", "tasks", taskScopeColumns},
	{events.EntityDoc, "doc", "documents", docScopeColumns},
	{events.EntitySprint, "sprint", "sprints", sprintScopeColumns},
	{events.EntityView, "view", "sprint_views", viewScopeColumns},
	{events.EntityAutomation, "workflow", "automations", workflowScopeColumns},
	{events.EntityEnvironment, "environment", "environments", environmentScopeColumns},
	// An agent's attributes are read through its id, so it needs no table.
	{events.EntityAgent, "agent", "", agentScopeColumnsOf("a.entity_id")},
}

// activityScopeSQL returns one condition per kind scope attached to ctx, so the
// activity log shows nothing about an entity the caller may not read. Entries
// about other things (members, roles, the project) are not affected.
func activityScopeSQL(ctx context.Context, sink argSink) ([]string, error) {
	var where []string
	for _, s := range activityScopes {
		node, ok := scopeFromContext(ctx, s.kind)
		if !ok || node.Unrestricted() {
			continue
		}
		other := fmt.Sprintf("a.entity_type <> '%s'", s.entity)
		if node.DeniesAll() {
			where = append(where, other)
			continue
		}
		keys := slices.Collect(maps.Keys(node.Keys()))
		// A scope that only names ids is decided on the entry itself, so it
		// still answers for an entity that has since been removed.
		if s.table != "" && slices.Equal(keys, []string{"resource.id"}) {
			cond, err := nodeSQL(node, scopeColumns{"resource.id": {scalar: "a.entity_id"}}, sink)
			if err != nil {
				return nil, fmt.Errorf("iam scope for %s: %w", s.kind, err)
			}
			where = append(where, "("+other+" OR "+cond+")")
			continue
		}
		// Attributes are read from the entity's row. An entity that is gone has
		// none to judge, so its entries are left out.
		cond, err := nodeSQL(node, s.cols, sink)
		if err != nil {
			return nil, fmt.Errorf("iam scope for %s: %w", s.kind, err)
		}
		if s.table == "" {
			where = append(where, "("+other+" OR "+cond+")")
			continue
		}
		id := s.cols["resource.id"].scalar
		where = append(where, "("+other+" OR EXISTS (SELECT 1 FROM "+s.table+" WHERE "+id+" = a.entity_id AND "+cond+"))")
	}
	return where, nil
}
