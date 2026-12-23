package dto

import (
	"encoding/json"
	"time"

	auditdom "github.com/Paca-AI/api/internal/domain/audit"
)

// AuditEntryResponse is one row of the administrative audit log.
type AuditEntryResponse struct {
	ID             string          `json:"id"`
	OccurredAt     time.Time       `json:"occurred_at"`
	ActorAccountID *string         `json:"actor_account_id"`
	ActorKind      string          `json:"actor_kind"`
	ActorName      string          `json:"actor_name"`
	AuthMethod     string          `json:"auth_method"`
	Action         string          `json:"action"`
	Resource       string          `json:"resource"`
	TargetID       string          `json:"target_id"`
	HTTPMethod     string          `json:"http_method"`
	Route          string          `json:"route"`
	Status         int             `json:"status"`
	Outcome        string          `json:"outcome"`
	IP             string          `json:"ip"`
	UserAgent      string          `json:"user_agent"`
	RequestID      string          `json:"request_id"`
	Request        json.RawMessage `json:"request"`
}

// AuditLogResponse is one page of the audit log, newest first.
type AuditLogResponse struct {
	Items      []AuditEntryResponse `json:"items"`
	PageSize   int                  `json:"page_size"`
	NextCursor *string              `json:"next_cursor"`
}

// AuditEntryFromEntity maps e to its API representation.
func AuditEntryFromEntity(e *auditdom.Entry) AuditEntryResponse {
	out := AuditEntryResponse{
		ID: e.ID.String(), OccurredAt: e.OccurredAt.UTC(), ActorKind: e.ActorKind, ActorName: e.ActorName,
		AuthMethod: e.AuthMethod, Action: e.Action, Resource: e.Resource, TargetID: e.TargetID,
		HTTPMethod: e.HTTPMethod, Route: e.Route, Status: e.Status, Outcome: string(e.Outcome),
		IP: e.IP, UserAgent: e.UserAgent, RequestID: e.RequestID, Request: e.Request,
	}
	if e.ActorAccountID != nil {
		s := e.ActorAccountID.String()
		out.ActorAccountID = &s
	}
	if len(out.Request) == 0 {
		out.Request = json.RawMessage("null")
	}
	return out
}
