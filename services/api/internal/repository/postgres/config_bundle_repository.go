package postgres

import (
	"context"

	"github.com/jmoiron/sqlx"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	automationdom "github.com/Paca-AI/api/internal/domain/automation"
)

// ConfigBundleRepository writes one imported paca.config/v1 bundle in a single
// transaction: every Agent and every Automation lands together or none does.
type ConfigBundleRepository struct {
	db *sqlx.DB
}

// NewConfigBundleRepository builds the bundle writer on db.
func NewConfigBundleRepository(db *sqlx.DB) *ConfigBundleRepository {
	return &ConfigBundleRepository{db: db}
}

// ImportBundle inserts Agents and Automations in one transaction.
func (r *ConfigBundleRepository) ImportBundle(ctx context.Context, agents []agentdom.ImportAgent, automations []automationdom.ImportAutomation) error {
	return WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		if err := importAgentsTx(ctx, tx, agents); err != nil {
			return err
		}
		return importAutomationsTx(ctx, tx, automations)
	})
}

func importAutomationsTx(ctx context.Context, tx *sqlx.Tx, automations []automationdom.ImportAutomation) error {
	if len(automations) == 0 {
		return nil
	}
	var automationRows, nodeRows, edgeRows [][]any
	for _, in := range automations {
		a := in.Automation
		var description *string
		if a.Description != "" {
			description = &a.Description
		}
		var createdBy *string
		if a.CreatedBy != nil {
			value := a.CreatedBy.String()
			createdBy = &value
		}
		automationRows = append(automationRows, []any{
			a.ID.String(), a.ProjectID.String(), a.Name, description, string(a.Status),
			createdBy, a.CreatedAt, a.UpdatedAt,
		})
		for _, n := range in.Nodes {
			config := []byte(n.Config)
			if len(config) == 0 {
				config = []byte("{}")
			}
			nodeRows = append(nodeRows, []any{
				n.ID.String(), n.AutomationID.String(), string(n.Kind), n.Type,
				config, n.PosX, n.PosY, n.CreatedAt, n.UpdatedAt,
			})
		}
		for _, e := range in.Edges {
			var sourceHandle *string
			if e.SourceHandle != nil {
				sourceHandle = e.SourceHandle
			}
			edgeRows = append(edgeRows, []any{
				e.ID.String(), e.AutomationID.String(), e.SourceNodeID.String(),
				sourceHandle, e.TargetNodeID.String(), e.CreatedAt,
			})
		}
	}
	if err := insertRows(ctx, tx, `INSERT INTO automations
		(id, project_id, name, description, status, created_by, created_at, updated_at) VALUES `, "", automationRows); err != nil {
		return err
	}
	if err := insertRows(ctx, tx, `INSERT INTO automation_nodes
		(id, automation_id, kind, type, config, pos_x, pos_y, created_at, updated_at) VALUES `, "", nodeRows); err != nil {
		return err
	}
	return insertRows(ctx, tx, `INSERT INTO automation_edges
		(id, automation_id, source_node_id, source_handle, target_node_id, created_at) VALUES `, "", edgeRows)
}
