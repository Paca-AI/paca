// Package notificationsvc implements the notification domain service.
package notificationsvc

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	notificationdom "github.com/Paca-AI/api/internal/domain/notification"
	projectdom "github.com/Paca-AI/api/internal/domain/project"
	userdom "github.com/Paca-AI/api/internal/domain/user"
	"github.com/Paca-AI/api/internal/events"
)

// userLookup resolves a recipient's name/email for the plugin-event payloads
// (events.TopicNotificationAssigned and the topics next to it) —
// ProjectMember doesn't carry email, and a subscribing plugin has no direct
// DB access to resolve it itself.
type userLookup interface {
	FindByID(ctx context.Context, id uuid.UUID) (*userdom.User, error)
}

// mentionRegexp matches @username tokens in comment text.
// Usernames consist of letters, digits, dots, hyphens, and underscores.
var mentionRegexp = regexp.MustCompile(`@([a-zA-Z0-9._-]+)`)

// memberLookup is the minimal interface the service needs to resolve a
// project_members.id → users.id via an ID lookup.
type memberLookup interface {
	FindMemberByID(ctx context.Context, memberID uuid.UUID) (*projectdom.ProjectMember, error)
	FindMember(ctx context.Context, projectID, accountID uuid.UUID) (*projectdom.ProjectMember, error)
	ListAllMembers(ctx context.Context, projectID uuid.UUID) ([]*projectdom.ProjectMember, error)
}

// taskLookup resolves a task's title for the entity_title field of the
// notification.{assigned,mentioned,task_description_mentioned,automation}
// plugin-event payloads, so a subscribing plugin (e.g. an email sender) can name the task
// a notification is about instead of only linking to it. Deliberately a
// title-only read, not FindTaskByID, so this doesn't pull the full task row
// (description JSONB + assignees) on the synchronous comment/update path.
type taskLookup interface {
	FindTaskTitleByID(ctx context.Context, id uuid.UUID) (string, error)
}

// docLookup resolves a document's title for the entity_title field of the
// notification.doc_mentioned plugin-event payload. Title-only, for the same
// reason as taskLookup (avoids loading the full document content).
type docLookup interface {
	FindDocumentTitleByID(ctx context.Context, id uuid.UUID) (string, error)
}

// eventPublisher is the subset of messaging.Publisher this service uses:
// Append for the durable plugin-event stream and Publish for the real-time
// channel. Declared as an interface (rather than the concrete
// *messaging.Publisher) so a test can capture what's published;
// *messaging.Publisher satisfies it.
type eventPublisher interface {
	Append(ctx context.Context, stream, eventType string, payload any) error
	Publish(ctx context.Context, channel string, payload any) error
}

// Svc implements notificationdom.Service.
type Svc struct {
	repo       notificationdom.Repository
	memberRepo memberLookup
	publisher  eventPublisher
	userRepo   userLookup
	taskRepo   taskLookup
	docRepo    docLookup
	publicURL  string
}

// New returns a configured Svc.
// publisher may be nil; real-time events are then skipped silently.
func New(repo notificationdom.Repository, memberRepo memberLookup, publisher eventPublisher) *Svc {
	return &Svc{repo: repo, memberRepo: memberRepo, publisher: publisher}
}

// WithEventPublishing configures publishing the plugin-stream notification
// events (events.TopicNotificationAssigned and the topics next to it)
// alongside this service's existing in-app notification — what, if
// anything, a subscribing plugin does with them is up to the plugin.
// publicURL is the workspace's public base URL, used to build a direct link
// to the task/document/conversation. When userRepo is nil, the plugin event is skipped —
// the in-app notification is unaffected.
func (s *Svc) WithEventPublishing(userRepo userLookup, publicURL string) *Svc {
	s.userRepo = userRepo
	s.publicURL = publicURL
	return s
}

// WithTitleLookup configures resolving the task/document title carried as
// entity_title in the notification plugin-event payloads. Both lookups are
// optional and best-effort: when a repo is nil (or the lookup fails) the
// title is simply empty in the payload — exactly the behaviour before this was
// added — so a subscribing plugin must tolerate an empty entity_title.
func (s *Svc) WithTitleLookup(taskRepo taskLookup, docRepo docLookup) *Svc {
	s.taskRepo = taskRepo
	s.docRepo = docRepo
	return s
}

// publishNotificationEvent resolves recipientAccountID's name/email and
// publishes topic to the plugin event stream with recipient/actor names and
// a direct link to whatever was mentioned/assigned — the same event fires
// regardless of whether the recipient has an email on file, since paca has
// no visibility into what a subscribing plugin does with it (an email
// plugin cares about recipient_email; some other plugin might not).
// recipient_email is simply empty in the payload when unset. Best-effort —
// errors are swallowed, matching publishCreated's existing convention,
// since the in-app notification (already created by the caller, where one
// exists) is this service's primary responsibility.
// entityTitle is the title of the task, document or conversation the
// notification is about (tasks and documents are resolved via
// WithTitleLookup); it may be empty when no lookup is configured, the entity
// can't be loaded or it has no title yet, and a subscribing plugin must
// tolerate that.
// message is the notification's own text, for the kinds that have one (an
// automation's message, an agent's question); the payload has no message key
// when it is empty.
func (s *Svc) publishNotificationEvent(ctx context.Context, topic string, recipientAccountID uuid.UUID, actorName, linkURL, entityTitle, message string) {
	if s.publisher == nil || s.userRepo == nil {
		return
	}
	recipient, err := s.userRepo.FindByID(ctx, recipientAccountID)
	if err != nil {
		slog.WarnContext(ctx, "notification plugin event skipped: recipient lookup failed", "topic", topic, "recipient_account_id", recipientAccountID, "error", err)
		return
	}
	recipientEmail := ""
	if recipient.Email != nil {
		recipientEmail = *recipient.Email
	}

	payload := map[string]any{
		"recipient_account_id": recipientAccountID,
		"recipient_email":      recipientEmail,
		"recipient_name":       recipient.FullName,
		"actor_name":           actorName,
		"link_url":             linkURL,
		"entity_title":         entityTitle,
	}
	if message != "" {
		payload["message"] = message
	}
	if err := s.publisher.Append(ctx, events.StreamPluginEvents, topic, payload); err != nil {
		slog.WarnContext(ctx, "notification plugin event not published", "topic", topic, "recipient_account_id", recipientAccountID, "error", err)
	}
}

// taskTitle resolves taskID's title for an event payload, returning "" when no
// task lookup is configured or the task can't be loaded — best-effort, like
// the rest of publishNotificationEvent.
func (s *Svc) taskTitle(ctx context.Context, taskID uuid.UUID) string {
	if s.taskRepo == nil {
		return ""
	}
	title, err := s.taskRepo.FindTaskTitleByID(ctx, taskID)
	if err != nil {
		return ""
	}
	return title
}

// docTitle resolves docID's title for an event payload, returning "" when no
// document lookup is configured or the document can't be loaded.
func (s *Svc) docTitle(ctx context.Context, docID uuid.UUID) string {
	if s.docRepo == nil {
		return ""
	}
	title, err := s.docRepo.FindDocumentTitleByID(ctx, docID)
	if err != nil {
		return ""
	}
	return title
}

// resolveUserName returns userID's full name, or "" if it can't be resolved
// (no userRepo configured, or the lookup fails).
func (s *Svc) resolveUserName(ctx context.Context, userID uuid.UUID) string {
	if s.userRepo == nil {
		return ""
	}
	u, err := s.userRepo.FindByID(ctx, userID)
	if err != nil {
		return ""
	}
	return u.FullName
}

// taskURL builds a direct link to a task.
func (s *Svc) taskURL(projectID, taskID uuid.UUID) string {
	return fmt.Sprintf("%s/projects/%s/tasks/%s", strings.TrimRight(s.publicURL, "/"), projectID, taskID)
}

// docURL builds a direct link to a document.
func (s *Svc) docURL(projectID, docID uuid.UUID) string {
	return fmt.Sprintf("%s/projects/%s/docs/%s", strings.TrimRight(s.publicURL, "/"), projectID, docID)
}

// conversationURL builds a direct link to an agent conversation. A global-chat
// conversation belongs to no project and has its own page.
func (s *Svc) conversationURL(projectID, conversationID uuid.UUID) string {
	base := strings.TrimRight(s.publicURL, "/")
	if projectID == uuid.Nil {
		return fmt.Sprintf("%s/conversations/%s", base, conversationID)
	}
	return fmt.Sprintf("%s/projects/%s/conversations/%s", base, projectID, conversationID)
}

// createRetryDelays are the waits before each retry of a failed notification
// insert (so len+1 attempts in all). Short: the mention path runs inside the
// HTTP request that posted the comment, so the total added latency on a
// database failure stays under half a second. A var so tests can zero it.
var createRetryDelays = []time.Duration{100 * time.Millisecond, 300 * time.Millisecond}

// createWithRetry inserts n, retrying a few times so a transient database
// error (a failover, a dropped connection, a lock timeout) does not lose a
// notification that nothing else would ever recreate. Paths fed by a stream
// don't use this: their consumer redelivers the entry instead.
func (s *Svc) createWithRetry(ctx context.Context, n *notificationdom.Notification) error {
	err := s.repo.Create(ctx, n)
	for _, delay := range createRetryDelays {
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(delay):
		}
		err = s.repo.Create(ctx, n)
	}
	return err
}

// --- Service methods --------------------------------------------------------

// NotifyAssigned creates a notification for the new assignee when a task is
// assigned to them, unless the new assignee is the actor themselves.
func (s *Svc) NotifyAssigned(ctx context.Context, in notificationdom.NotifyAssignedInput) error {
	// Resolve the new assignee's project-member record to get their user_id.
	assigneeMember, err := s.memberRepo.FindMemberByID(ctx, in.NewAssigneeMemberID)
	if err != nil {
		// The member may have been removed; skip silently.
		return nil
	}

	// Agents and service accounts have no inbox, and NotifyMentioned skips
	// them too, so only human assignees are notified.
	if assigneeMember.MemberType == "agent" || assigneeMember.MemberType == "service_account" {
		return nil
	}

	// Skip self-assignment (actor is the same user as the new assignee).
	if assigneeMember.AccountID == in.ActorID {
		return nil
	}

	// Resolve the actor's member ID for attribution. The actor is an account,
	// so an assignment made by an agent resolves to the agent's own member
	// record and shows the agent's name and avatar.
	actorMember, err := s.memberRepo.FindMember(ctx, in.ProjectID, in.ActorID)
	if err != nil {
		// Actor not found in project; still create the notification without actor attribution.
		actorMember = nil
	}

	n := &notificationdom.Notification{
		ID:                 uuid.New(),
		RecipientAccountID: assigneeMember.AccountID,
		Type:               notificationdom.NotificationTypeAssigned,
		ProjectID:          in.ProjectID,
		CreatedAt:          time.Now(),
	}
	if actorMember != nil {
		id := actorMember.ID
		n.ActorMemberID = &id
	}
	taskID := in.TaskID
	n.TaskID = &taskID

	if err := s.repo.Create(ctx, n); err != nil {
		return err
	}
	s.publishCreated(ctx, n, assigneeMember.AccountID)

	actorName := ""
	if actorMember != nil {
		actorName = actorMember.FullName
	}
	s.publishNotificationEvent(ctx, events.TopicNotificationAssigned, assigneeMember.AccountID, actorName, s.taskURL(in.ProjectID, taskID), s.taskTitle(ctx, taskID), "")
	return nil
}

// NotifyAutomation sends an automation notification (free text about a task)
// to one member. Agents and service accounts have no inbox, and a member that
// no longer exists is skipped silently, like NotifyAssigned. There is no human
// actor: the notification is attributed to the automation by its type, and the
// notification.automation plugin event has an empty actor_name.
func (s *Svc) NotifyAutomation(ctx context.Context, in notificationdom.NotifyAutomationInput) error {
	member, err := s.memberRepo.FindMemberByID(ctx, in.RecipientMemberID)
	if errors.Is(err, projectdom.ErrMemberNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if member.MemberType == "agent" || member.MemberType == "service_account" {
		return nil
	}
	taskID := in.TaskID
	n := &notificationdom.Notification{
		ID:                 uuid.New(),
		RecipientAccountID: member.AccountID,
		Type:               notificationdom.NotificationTypeAutomation,
		TaskID:             &taskID,
		ProjectID:          in.ProjectID,
		Message:            in.Message,
		CreatedAt:          time.Now(),
	}
	if err := s.repo.Create(ctx, n); err != nil {
		return err
	}
	s.publishCreated(ctx, n, member.AccountID)
	s.publishNotificationEvent(ctx, events.TopicNotificationAutomation, member.AccountID, "", s.taskURL(in.ProjectID, taskID), s.taskTitle(ctx, taskID), in.Message)
	return nil
}

// NotifyAccess tells somebody about an access request: those who can decide
// that there is one, and the person who asked what became of it. The recipient
// or the actor may have no membership, so neither is looked up as a member. The
// plugin event of a declined request has no entity_title and no actor_name: the
// project's name and members are not for the person who was turned down.
func (s *Svc) NotifyAccess(ctx context.Context, in notificationdom.NotifyAccessInput) error {
	n := &notificationdom.Notification{
		ID:                 uuid.New(),
		RecipientAccountID: in.RecipientAccountID,
		ActorAccountID:     in.ActorAccountID,
		Type:               in.Type,
		ProjectID:          in.ProjectID,
		CreatedAt:          time.Now(),
	}
	if err := s.createWithRetry(ctx, n); err != nil {
		return err
	}
	s.publishCreated(ctx, n, in.RecipientAccountID)

	var topic, title string
	link := fmt.Sprintf("%s/projects/%s", strings.TrimRight(s.publicURL, "/"), in.ProjectID)
	switch in.Type {
	case notificationdom.NotificationTypeAccessRequested:
		topic, title, link = events.TopicNotificationAccessRequested, in.ProjectName, link+"/team"
	case notificationdom.NotificationTypeAccessApproved:
		topic, title = events.TopicNotificationAccessApproved, in.ProjectName
	default: // declined
		topic = events.TopicNotificationAccessDeclined
	}
	actorName := ""
	if in.ActorAccountID != nil {
		actorName = s.resolveUserName(ctx, *in.ActorAccountID)
	}
	s.publishNotificationEvent(ctx, topic, in.RecipientAccountID, actorName, link, title, in.Message)
	return nil
}

// NotifyQuestion tells the owner of an agent conversation that the agent asked
// them a question. The actor is the agent's project membership when the
// conversation belongs to a project (a global chat has no project, so no
// actor member). Best-effort realtime and plugin-event publish, like the other
// notifications.
func (s *Svc) NotifyQuestion(ctx context.Context, in notificationdom.NotifyQuestionInput) error {
	if in.RecipientAccountID == uuid.Nil || in.RecipientAccountID == in.AgentID {
		return nil
	}
	conversationID := in.ConversationID
	id := in.ID
	if id == uuid.Nil {
		id = uuid.New()
	}
	n := &notificationdom.Notification{
		ID:                 id,
		RecipientAccountID: in.RecipientAccountID,
		Type:               notificationdom.NotificationTypeQuestion,
		ConversationID:     &conversationID,
		ProjectID:          in.ProjectID,
		CreatedAt:          time.Now(),
	}
	if in.ProjectID != uuid.Nil {
		if agentMember, err := s.memberRepo.FindMember(ctx, in.ProjectID, in.AgentID); err == nil {
			n.ActorMemberID = &agentMember.ID
		}
	}
	if err := s.repo.Create(ctx, n); errors.Is(err, notificationdom.ErrNotificationExists) {
		return nil // sent before
	} else if err != nil {
		return err
	}
	s.publishCreated(ctx, n, in.RecipientAccountID)
	s.publishNotificationEvent(ctx, events.TopicNotificationQuestion, in.RecipientAccountID, in.AgentName, s.conversationURL(in.ProjectID, conversationID), in.ConversationTitle, in.Question)
	return nil
}

// NotifyMentioned parses @mentions from commentText and creates a notification
// for each project member found, excluding the actor themselves. A failure to
// store one recipient's notification (after retries) does not stop the others;
// the failures are returned joined, for the caller to log.
// When MentionedUserID is provided in input, it is used directly instead of parsing.
func (s *Svc) NotifyMentioned(ctx context.Context, in notificationdom.NotifyMentionedInput) error {
	var mentionedUserIDs []uuid.UUID

	// If specific user ID is provided (from BlockNote mentions), use it directly
	if in.MentionedUserID != nil {
		mentionedUserIDs = []uuid.UUID{*in.MentionedUserID}
	} else {
		// Legacy behavior: parse @mentions from comment text
		mentioned := extractMentions(in.CommentText)
		if len(mentioned) == 0 {
			return nil
		}

		members, err := s.memberRepo.ListAllMembers(ctx, in.ProjectID)
		if err != nil {
			return nil // best-effort
		}

		// Build a username -> member map for O(1) lookups.
		byUsername := make(map[string]*projectdom.ProjectMember, len(members))
		for _, m := range members {
			if m.Username == "" || isNonHumanMember(m) {
				continue
			}
			byUsername[strings.ToLower(m.Username)] = m
		}

		for username := range mentioned {
			member, ok := byUsername[strings.ToLower(username)]
			if !ok {
				continue
			}
			mentionedUserIDs = append(mentionedUserIDs, member.UserID)
		}
	}

	actorID := in.ActorMemberID
	// Resolved once (not per-mentioned-user) since the actor is the same
	// commenter for every notification created below.
	actorName := ""
	if actorMember, err := s.memberRepo.FindMemberByID(ctx, actorID); err == nil {
		actorName = actorMember.FullName
	}
	// Resolved once (not per-mentioned-user) — the task is the same for every
	// notification created below.
	taskTitle := s.taskTitle(ctx, in.TaskID)
	seen := make(map[uuid.UUID]bool) // avoid duplicate notifications
	var createErrs []error
	for _, mentionedUserID := range mentionedUserIDs {
		// Skip self-mention.
		if mentionedUserID == in.ActorID {
			continue
		}
		// Skip duplicate (same user mentioned multiple times in one comment).
		if seen[mentionedUserID] {
			continue
		}
		seen[mentionedUserID] = true

		// Resolve the mentioned user's member ID for the notification
		member, err := s.memberRepo.FindMember(ctx, in.ProjectID, mentionedUserID)
		if err != nil || isNonHumanMember(member) {
			continue // not a human project member, skip
		}

		taskID := in.TaskID
		n := &notificationdom.Notification{
			ID:                 uuid.New(),
			RecipientAccountID: mentionedUserID,
			ActorMemberID:      &actorID,
			Type:               notificationdom.NotificationTypeMentioned,
			TaskID:             &taskID,
			ProjectID:          in.ProjectID,
			CreatedAt:          time.Now(),
		}
		if err := s.createWithRetry(ctx, n); err != nil {
			// Don't abort the other recipients for one failure, but the mention
			// is lost: say so, and report it to the caller.
			slog.WarnContext(ctx, "mention notification not created", "recipient_account_id", mentionedUserID, "task_id", taskID, "error", err)
			createErrs = append(createErrs, fmt.Errorf("notify %s: %w", mentionedUserID, err))
			continue
		}
		s.publishCreated(ctx, n, mentionedUserID)
		s.publishNotificationEvent(ctx, events.TopicNotificationMentioned, mentionedUserID, actorName, s.taskURL(in.ProjectID, taskID), taskTitle, "")
	}
	return errors.Join(createErrs...)
}

func isNonHumanMember(m *projectdom.ProjectMember) bool {
	return m.MemberType == "agent" || m.MemberType == "service_account"
}

// NotifyDocCommentMentioned creates an in-app notification for a person
// @mentioned in a document comment, and publishes the same
// notification.doc_mentioned plugin event a mention in a document's content
// does. The mentioned id comes from client-supplied BlockNote content, so
// project membership is re-verified first (see NotifyDocMentioned).
func (s *Svc) NotifyDocCommentMentioned(ctx context.Context, in notificationdom.NotifyDocCommentMentionedInput) error {
	if in.MentionedUserID == in.ActorID {
		return nil
	}
	member, err := s.memberRepo.FindMember(ctx, in.ProjectID, in.MentionedUserID)
	if err != nil || isNonHumanMember(member) {
		return nil // not a human member of this project; nothing to notify
	}
	docID := in.DocumentID
	actorMemberID := in.ActorMemberID
	n := &notificationdom.Notification{
		ID:                 uuid.New(),
		RecipientAccountID: in.MentionedUserID,
		ActorMemberID:      &actorMemberID,
		Type:               notificationdom.NotificationTypeMentioned,
		DocumentID:         &docID,
		ProjectID:          in.ProjectID,
		CreatedAt:          time.Now(),
	}
	if err := s.createWithRetry(ctx, n); err != nil {
		return err
	}
	s.publishCreated(ctx, n, in.MentionedUserID)
	s.publishNotificationEvent(ctx, events.TopicNotificationDocMentioned, in.MentionedUserID, s.resolveUserName(ctx, in.ActorID), s.docURL(in.ProjectID, docID), s.docTitle(ctx, docID), "")
	return nil
}

// NotifyDocMentioned notifies a user newly @mentioned in a document's content:
// an in-app notification (pointing at the document) and a
// notification.doc_mentioned plugin event. The in-app row is what makes the
// mention reach someone who has no email plugin configured, or has opted out
// of its emails. The caller is expected to have already diffed old vs. new
// content so this is only called for genuinely new mentions.
// mentionedUserID comes straight from client-supplied BlockNote content
// (mentionpkg.ExtractTeamMentionsFromBlocks reads it verbatim from a
// teamMention block's "id" prop), not from a server-side picker restricted to
// project members — so, exactly like NotifyMentioned's FindMember check,
// membership must be re-verified here before storing a notification or
// resolving and publishing the mentioned user's name/email; otherwise any
// editor could name an arbitrary user ID to leak that user's identity to a
// subscribing plugin (and trigger it to email them) despite them having no
// relationship to this project.
func (s *Svc) NotifyDocMentioned(ctx context.Context, mentionedUserID, actorID uuid.UUID, projectID, docID uuid.UUID) {
	if mentionedUserID == actorID {
		return
	}
	member, err := s.memberRepo.FindMember(ctx, projectID, mentionedUserID)
	if err != nil {
		return // mentioned user isn't a member of this project; nothing to notify
	}
	s.storeMentionNotification(ctx, member, &notificationdom.Notification{
		ID:                 uuid.New(),
		RecipientAccountID: mentionedUserID,
		ActorMemberID:      s.actorMemberID(ctx, projectID, actorID),
		Type:               notificationdom.NotificationTypeMentioned,
		DocumentID:         &docID,
		ProjectID:          projectID,
		CreatedAt:          time.Now(),
	})
	actorName := s.resolveUserName(ctx, actorID)
	s.publishNotificationEvent(ctx, events.TopicNotificationDocMentioned, mentionedUserID, actorName, s.docURL(projectID, docID), s.docTitle(ctx, docID), "")
}

// NotifyTaskDescriptionMentioned notifies a user newly @mentioned in a task's
// description field (as opposed to a comment, which NotifyMentioned already
// handles): an in-app notification pointing at the task, and a
// notification.task_description_mentioned plugin event. See NotifyDocMentioned's
// doc comment for why project membership must be re-verified against the
// client-supplied mention ID.
func (s *Svc) NotifyTaskDescriptionMentioned(ctx context.Context, mentionedUserID, actorID uuid.UUID, projectID, taskID uuid.UUID) {
	if mentionedUserID == actorID {
		return
	}
	member, err := s.memberRepo.FindMember(ctx, projectID, mentionedUserID)
	if err != nil {
		return // mentioned user isn't a member of this project; nothing to notify
	}
	s.storeMentionNotification(ctx, member, &notificationdom.Notification{
		ID:                 uuid.New(),
		RecipientAccountID: mentionedUserID,
		ActorMemberID:      s.actorMemberID(ctx, projectID, actorID),
		Type:               notificationdom.NotificationTypeMentioned,
		TaskID:             &taskID,
		ProjectID:          projectID,
		CreatedAt:          time.Now(),
	})
	actorName := s.resolveUserName(ctx, actorID)
	s.publishNotificationEvent(ctx, events.TopicNotificationTaskDescriptionMentioned, mentionedUserID, actorName, s.taskURL(projectID, taskID), s.taskTitle(ctx, taskID), "")
}

// actorMemberID resolves the acting account to its project membership for
// attribution, or nil when it has none (the notification is then shown without
// an actor, like NotifyAssigned's).
func (s *Svc) actorMemberID(ctx context.Context, projectID, actorID uuid.UUID) *uuid.UUID {
	actorMember, err := s.memberRepo.FindMember(ctx, projectID, actorID)
	if err != nil {
		return nil
	}
	id := actorMember.ID
	return &id
}

// storeMentionNotification stores n for a mentioned member and announces it in
// realtime. Best-effort and independent of the plugin event published next to
// it: a failure here is logged and must not stop that event, and vice versa.
// Agents and service accounts have no inbox (their ids are not users), so a
// mention of one stores nothing.
func (s *Svc) storeMentionNotification(ctx context.Context, member *projectdom.ProjectMember, n *notificationdom.Notification) {
	if member.MemberType == "agent" || member.MemberType == "service_account" {
		return
	}
	if err := s.createWithRetry(ctx, n); err != nil {
		slog.WarnContext(ctx, "mention notification not created", "recipient_account_id", n.RecipientAccountID, "project_id", n.ProjectID, "error", err)
		return
	}
	s.publishCreated(ctx, n, n.RecipientAccountID)
}

// ListNotifications returns up to limit notifications for the user, newest
// first, keyset-paginated via cursorAfter.
func (s *Svc) ListNotifications(ctx context.Context, userID uuid.UUID, limit int, cursorAfter *string) ([]*notificationdom.Notification, bool, error) {
	return s.repo.ListForUser(ctx, userID, limit, cursorAfter)
}

// UnreadCount returns the count of unread notifications for the user.
func (s *Svc) UnreadCount(ctx context.Context, userID uuid.UUID) (int64, error) {
	return s.repo.UnreadCount(ctx, userID)
}

// MarkAsRead marks a single notification as read.
func (s *Svc) MarkAsRead(ctx context.Context, id, userID uuid.UUID) error {
	return s.repo.MarkAsRead(ctx, id, userID)
}

// MarkClosed marks a notification read, whoever received it.
func (s *Svc) MarkClosed(ctx context.Context, id uuid.UUID) error {
	return s.repo.MarkClosed(ctx, id)
}

// MarkAllAsRead marks all notifications for the user as read.
func (s *Svc) MarkAllAsRead(ctx context.Context, userID uuid.UUID) error {
	return s.repo.MarkAllAsRead(ctx, userID)
}

// --- helpers ----------------------------------------------------------------

// extractMentions returns the unique set of usernames found in text.
func extractMentions(text string) map[string]struct{} {
	matches := mentionRegexp.FindAllStringSubmatch(text, -1)
	result := make(map[string]struct{}, len(matches))
	for _, m := range matches {
		if len(m) >= 2 {
			result[m[1]] = struct{}{}
		}
	}
	return result
}

// publishCreated publishes a notification.created event to the realtime
// channel and, when that succeeded, marks the notification's realtime delivery
// done so the dispatcher does not repeat it.
//
// A failure here is not lost: the delivery row created with the notification
// stays pending, and the dispatcher retries it. Errors are therefore only
// logged, so a messaging failure never blocks the caller.
func (s *Svc) publishCreated(ctx context.Context, n *notificationdom.Notification, recipientAccountID uuid.UUID) {
	if s.publisher == nil {
		return
	}
	if err := s.publisher.Publish(ctx, events.ChannelRealtime, map[string]any{
		"type":    events.TopicNotificationCreated,
		"payload": notificationdom.RealtimeCreatedPayload(n),
	}); err != nil {
		slog.WarnContext(ctx, "notification realtime publish failed; the dispatcher will retry", "notification_id", n.ID, "type", string(n.Type), "recipient_account_id", recipientAccountID, "error", err)
		return
	}
	if err := s.repo.MarkDelivered(ctx, n.ID, notificationdom.DeliveryChannelRealtime); err != nil {
		// Worst case the dispatcher sends it once more: a duplicate chime, not
		// a missed notification.
		slog.WarnContext(ctx, "notification delivery not marked sent", "notification_id", n.ID, "error", err)
	}
}
