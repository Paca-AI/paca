package projectsvc

import (
	"context"
	"log/slog"

	"github.com/google/uuid"

	notificationdom "github.com/Paca-AI/api/internal/domain/notification"
	projectdom "github.com/Paca-AI/api/internal/domain/project"
	"github.com/Paca-AI/api/internal/events"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
)

type accessRequestRepo interface {
	Create(ctx context.Context, projectID, accountID uuid.UUID, message string) (bool, error)
	List(ctx context.Context, projectID uuid.UUID) ([]*projectdom.AccessRequest, error)
	Delete(ctx context.Context, projectID, accountID uuid.UUID) (bool, error)
}

type accessRequestProjects interface {
	FindByID(ctx context.Context, id uuid.UUID) (*projectdom.Project, error)
	ListAllMembers(ctx context.Context, projectID uuid.UUID) ([]*projectdom.ProjectMember, error)
}

type accessRequestAuthorizer interface {
	Authorize(ctx context.Context, p iam.Principal, action, resource string, opts ...iam.AuthzOption) (iam.Result, error)
}

type accessRequestNotifier interface {
	NotifyAccess(ctx context.Context, in notificationdom.NotifyAccessInput) error
}

// AccessRequests lets people ask for access to a project. There is no approve
// operation: a request is granted by adding the person to the project
// or to its group (MemberAdded, see the two WithMemberAddedHook), so the ways in
// keep their checks.
type AccessRequests struct {
	repo       accessRequestRepo
	projects   accessRequestProjects
	authorizer accessRequestAuthorizer
	notifier   accessRequestNotifier
}

// NewAccessRequests returns the service.
func NewAccessRequests(repo accessRequestRepo, projects accessRequestProjects, authorizer accessRequestAuthorizer, notifier accessRequestNotifier) *AccessRequests {
	return &AccessRequests{repo: repo, projects: projects, authorizer: authorizer, notifier: notifier}
}

// Request files accountID's request and tells the members who can add people to
// the project. It succeeds the same way when there is nothing to file (no such
// project, already a member, already asked), so that the caller learns nothing
// about a project they cannot see.
func (s *AccessRequests) Request(ctx context.Context, projectID, accountID uuid.UUID, message string) error {
	created, err := s.repo.Create(ctx, projectID, accountID, message)
	if err != nil || !created {
		return err
	}
	// The request is stored: whatever fails from here only costs notifications.
	members, err := s.projects.ListAllMembers(ctx, projectID)
	if err != nil {
		slog.WarnContext(ctx, "access request: listing members to notify", "project_id", projectID, "error", err)
		return nil
	}
	for _, m := range members {
		if m.MemberType != "human" {
			continue
		}
		res, err := s.authorizer.Authorize(ctx, iam.Principal{Type: "user", ID: m.AccountID.String()},
			string(iam.ActionProjectMembersWrite), "project/"+projectID.String())
		if err != nil {
			slog.WarnContext(ctx, "access request: checking who to notify", "project_id", projectID, "account_id", m.AccountID, "error", err)
			continue
		}
		if res.Allowed {
			s.notify(ctx, notificationdom.NotificationTypeAccessRequested, projectID, m.AccountID, &accountID, message)
		}
	}
	return nil
}

// List returns the project's pending requests, oldest first.
func (s *AccessRequests) List(ctx context.Context, projectID uuid.UUID) ([]*projectdom.AccessRequest, error) {
	return s.repo.List(ctx, projectID)
}

// Decline drops accountID's request and tells them, but not who declined: they
// may not know who is in the project. Declining one that is gone does nothing.
func (s *AccessRequests) Decline(ctx context.Context, projectID, accountID uuid.UUID) error {
	deleted, err := s.repo.Delete(ctx, projectID, accountID)
	if err != nil || !deleted {
		return err
	}
	s.notify(ctx, notificationdom.NotificationTypeAccessDeclined, projectID, accountID, nil, "")
	return nil
}

// MemberAdded settles the request of a person who just became a member of the
// project, if there is one, and tells them they are in.
func (s *AccessRequests) MemberAdded(ctx context.Context, projectID, accountID uuid.UUID) {
	deleted, err := s.repo.Delete(ctx, projectID, accountID)
	if err != nil {
		slog.WarnContext(ctx, "access request: settling the request of a new member", "project_id", projectID, "account_id", accountID, "error", err)
		return
	}
	if deleted {
		s.notify(ctx, notificationdom.NotificationTypeAccessApproved, projectID, accountID, events.RequestActorID(ctx), "")
	}
}

func (s *AccessRequests) notify(ctx context.Context, typ notificationdom.NotificationType, projectID, recipient uuid.UUID, actor *uuid.UUID, message string) {
	p, err := s.projects.FindByID(ctx, projectID)
	if err == nil {
		err = s.notifier.NotifyAccess(ctx, notificationdom.NotifyAccessInput{
			Type: typ, ProjectID: projectID, ProjectName: p.Name, RecipientAccountID: recipient, ActorAccountID: actor, Message: message,
		})
	}
	if err != nil {
		slog.WarnContext(ctx, "access request notification not sent", "type", string(typ), "project_id", projectID, "recipient_account_id", recipient, "error", err)
	}
}
