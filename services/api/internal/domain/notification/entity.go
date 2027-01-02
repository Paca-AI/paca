// Package notificationdom defines the notification aggregate and its domain contracts.
package notificationdom

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// NotificationType categorises a notification.
type NotificationType string

const (
	// NotificationTypeAssigned is sent when a task is assigned to a user.
	NotificationTypeAssigned NotificationType = "assigned"
	// NotificationTypeMentioned is sent when a user is @mentioned in a comment.
	NotificationTypeMentioned NotificationType = "mentioned"
	// NotificationTypeQuestion is sent when an agent asks the owner of its
	// conversation a question (the ask_user_question tool), or for permission
	// to do something.
	NotificationTypeQuestion NotificationType = "question"
	// NotificationTypeAutomation is sent by an automation's notify action. It
	// carries a free-text Message and, usually, the task it is about.
	NotificationTypeAutomation NotificationType = "automation"
	// NotificationTypeAccessRequested is sent to those who can add members to a
	// project when somebody asks to be let into it.
	NotificationTypeAccessRequested NotificationType = "access_requested"
	// NotificationTypeAccessApproved tells the person who asked that they were
	// added to the project.
	NotificationTypeAccessApproved NotificationType = "access_approved"
	// NotificationTypeAccessDeclined tells the person who asked that they were
	// not let in. It never carries the project's name, which they may not know.
	NotificationTypeAccessDeclined NotificationType = "access_declined"
)

// Notification is a single notification entry.
type Notification struct {
	ID uuid.UUID
	// RecipientAccountID is the users.id of the user who receives this notification.
	RecipientAccountID uuid.UUID
	// ActorMemberID is the project_members.id of the user who triggered the
	// notification.  Nil when the actor account has been deleted.
	ActorMemberID *uuid.UUID
	// ActorAccountID names the actor by account instead, for a notification
	// whose actor need not be a member of the project (access requests).
	ActorAccountID *uuid.UUID
	// ActorFullName and ActorUsername are denormalised from the actor's user record.
	ActorFullName string
	ActorUsername string
	// ActorAvatarKey and ActorAvatarThumbKey are the actor's avatar
	// object-storage keys, resolved to presigned URLs by the HTTP handler.
	// Nil when the actor has no avatar or the actor account has been deleted.
	ActorAvatarKey      *string
	ActorAvatarThumbKey *string
	// ActorMemberType is "human" or "agent". ActorAgentType/
	// ActorAgentLLMProvider/ActorAgentACPProvider mirror the agent's own
	// fields and are only meaningful when ActorMemberType == "agent" — the
	// frontend uses them to pick a default provider-logo avatar when the
	// actor has no custom avatar uploaded (see projectdom.ProjectMember's
	// equivalent fields, which this deliberately mirrors).
	ActorMemberType       string
	ActorAgentType        string
	ActorAgentLLMProvider string
	ActorAgentACPProvider *string
	ActorAgentCLIProvider *string
	// Type is one of the NotificationType constants.
	Type NotificationType
	// TaskID is the task this notification is about.
	TaskID *uuid.UUID
	// TaskTitle and TaskNumber are denormalised from the task record.
	TaskTitle  string
	TaskNumber int
	// DocumentID and DocumentTitle identify the document a mention in a
	// document comment is about; DocumentTitle is denormalised.
	DocumentID    *uuid.UUID
	DocumentTitle string
	// ConversationID and ConversationTitle identify the agent conversation a
	// question notification is about; ConversationTitle is denormalised and
	// may be empty (the conversation is not titled yet).
	ConversationID    *uuid.UUID
	ConversationTitle string
	// ProjectID is the project the task or conversation belongs to;
	// uuid.Nil for a global-chat conversation.
	ProjectID uuid.UUID
	// ProjectName is denormalised from the project record.
	ProjectName string
	// Message is the text of an automation notification (empty for every
	// other type).
	Message string
	// ReadAt is nil when the notification has not yet been read.
	ReadAt    *time.Time
	CreatedAt time.Time
}

// CreateNotificationInput carries the data needed to create a notification.
type CreateNotificationInput struct {
	RecipientAccountID uuid.UUID
	ActorMemberID      *uuid.UUID
	Type               NotificationType
	TaskID             *uuid.UUID
	ProjectID          uuid.UUID
}

// Repository defines persistence operations for notifications.
type Repository interface {
	// Create persists a new notification.
	Create(ctx context.Context, n *Notification) error
	// ListForUser returns up to limit notifications for the given user,
	// ordered newest first (created_at DESC, id DESC), keyset-paginated via
	// cursorAfter (nil for the first page — see EncodeNotificationCursor /
	// DecodeNotificationCursor). hasMore reports whether another page
	// remains beyond the returned items.
	ListForUser(ctx context.Context, userID uuid.UUID, limit int, cursorAfter *string) (items []*Notification, hasMore bool, err error)
	// UnreadCount returns the number of unread notifications for the given user.
	UnreadCount(ctx context.Context, userID uuid.UUID) (int64, error)
	// MarkAsRead sets read_at on a notification owned by userID.
	// Returns ErrNotificationNotFound when the notification does not exist or
	// does not belong to userID. Idempotent: already-read notifications succeed.
	MarkAsRead(ctx context.Context, id, userID uuid.UUID) error
	// MarkClosed sets read_at on a notification, whoever received it, unless it
	// was read before. It is not an error when there is none with this ID.
	MarkClosed(ctx context.Context, id uuid.UUID) error
	// MarkAllAsRead sets read_at on all unread notifications for userID.
	MarkAllAsRead(ctx context.Context, userID uuid.UUID) error
	// MarkDelivered records that the channel's delivery of a notification
	// succeeded, so the dispatcher does not send it again. A delivery that is
	// already finished, or does not exist, is left alone.
	MarkDelivered(ctx context.Context, notificationID uuid.UUID, channel DeliveryChannel) error
}

// Service defines the notification use-cases exposed to callers.
type Service interface {
	// NotifyAssigned creates a notification for the new assignee when a task
	// is assigned.  actorMemberID is the project_members.id of the caller.
	// newAssigneeMemberID is the project_members.id of the new assignee.
	// Does nothing if the new assignee is nil or is the same as the actor.
	NotifyAssigned(ctx context.Context, in NotifyAssignedInput) error
	// NotifyMentioned creates notifications for all @mentioned users found in
	// commentText who are members of the project.
	NotifyMentioned(ctx context.Context, in NotifyMentionedInput) error
	// NotifyQuestion creates a notification for the owner of an agent
	// conversation, telling them the agent asked them a question.
	NotifyQuestion(ctx context.Context, in NotifyQuestionInput) error
	// NotifyDocCommentMentioned creates an in-app notification for a person
	// @mentioned in a document comment. Does nothing for a self-mention or
	// when the mentioned user is not a member of the project.
	NotifyDocCommentMentioned(ctx context.Context, in NotifyDocCommentMentionedInput) error
	// NotifyDocMentioned creates an in-app notification and publishes a plugin
	// event for a user newly @mentioned in a document's content. Does nothing
	// if mentionedUserID == actorID or the user is not a project member.
	NotifyDocMentioned(ctx context.Context, mentionedUserID, actorID uuid.UUID, projectID, docID uuid.UUID)
	// NotifyTaskDescriptionMentioned creates an in-app notification and
	// publishes a plugin event for a user newly @mentioned in a task's
	// description (as opposed to a comment, which NotifyMentioned handles).
	// Does nothing if mentionedUserID == actorID or the user is not a project
	// member.
	NotifyTaskDescriptionMentioned(ctx context.Context, mentionedUserID, actorID uuid.UUID, projectID, taskID uuid.UUID)
	// ListNotifications returns up to limit notifications for the authenticated
	// user, keyset-paginated via cursorAfter — see Repository.ListForUser.
	ListNotifications(ctx context.Context, userID uuid.UUID, limit int, cursorAfter *string) (items []*Notification, hasMore bool, err error)
	// UnreadCount returns the count of unread notifications for the user.
	UnreadCount(ctx context.Context, userID uuid.UUID) (int64, error)
	// MarkAsRead marks a single notification as read.
	MarkAsRead(ctx context.Context, id, userID uuid.UUID) error
	// MarkClosed marks a notification read, whoever received it, because what
	// it asks for was settled. It does nothing when there is none with this ID.
	MarkClosed(ctx context.Context, id uuid.UUID) error
	// MarkAllAsRead marks all notifications for the user as read.
	MarkAllAsRead(ctx context.Context, userID uuid.UUID) error
}

// NotifyAutomationInput carries data for an automation notification. It is
// delivered by the concrete service (not part of Service, which has other
// implementations), through the automation engine's notify action.
type NotifyAutomationInput struct {
	// RecipientMemberID is the project_members.id of the person to notify.
	RecipientMemberID uuid.UUID
	ProjectID         uuid.UUID
	TaskID            uuid.UUID
	Message           string
}

// NotifyAccessInput carries data for a notification about an access request.
// Like NotifyAutomationInput it is delivered by the concrete service.
type NotifyAccessInput struct {
	// Type is one of the NotificationTypeAccess* constants.
	Type               NotificationType
	ProjectID          uuid.UUID
	ProjectName        string
	RecipientAccountID uuid.UUID
	// ActorAccountID is who asked, or let the person in. It is nil for a declined
	// request, whose recipient must not learn who is in the project.
	ActorAccountID *uuid.UUID
	// Message is what the person wrote with the request, if anything.
	Message string
}

// NotifyAssignedInput carries data for an assignment notification.
type NotifyAssignedInput struct {
	TaskID    uuid.UUID
	ProjectID uuid.UUID
	// NewAssigneeMemberID is the project_members.id of the new assignee.
	NewAssigneeMemberID uuid.UUID
	// ActorID is the account id of whoever made the assignment.
	// Used to resolve the actor to a member and to skip self-assignment.
	ActorID uuid.UUID
}

// NotifyDocCommentMentionedInput carries data for a document-comment mention.
type NotifyDocCommentMentionedInput struct {
	DocumentID uuid.UUID
	ProjectID  uuid.UUID
	// ActorMemberID is the project_members.id of the commenter.
	ActorMemberID uuid.UUID
	// ActorID is the account id of the commenter (to skip self-mentions).
	ActorID uuid.UUID
	// MentionedUserID is the mentioned person's account id.
	MentionedUserID uuid.UUID
}

// PermissionRequestNotificationID is the id of the notification about an
// agent's permission request. It follows from the request, so that whoever sees
// the request closed can find the notification, and one read twice from the
// event stream is stored once.
func PermissionRequestNotificationID(conversationID uuid.UUID, requestID string) uuid.UUID {
	return uuid.NewSHA1(conversationID, []byte("permission_request/"+requestID))
}

// NotifyQuestionInput carries data for a question notification.
type NotifyQuestionInput struct {
	// ID is the notification's id, for one that must be sent only once;
	// uuid.Nil for a new one.
	ID             uuid.UUID
	ConversationID uuid.UUID
	// ProjectID is uuid.Nil for a global-chat conversation.
	ProjectID uuid.UUID
	// AgentID is the asking agent (its account id).
	AgentID uuid.UUID
	// RecipientAccountID is the conversation's owner.
	RecipientAccountID uuid.UUID
	// AgentName, ConversationTitle and Question describe the question in the
	// plugin event. Each may be empty: the agent can't be loaded, the
	// conversation is not titled yet, or the question can't be read from the
	// agent's event.
	AgentName         string
	ConversationTitle string
	Question          string
}

// NotifyMentionedInput carries data for a mention notification.
// MentionedUserID can be provided for structured mentions (from BlockNote JSON)
// to directly reference the mentioned user by ID instead of parsing from text.
type NotifyMentionedInput struct {
	TaskID      uuid.UUID
	ProjectID   uuid.UUID
	CommentText string
	// ActorMemberID is the project_members.id of the commenter.
	ActorMemberID uuid.UUID
	// ActorID is the account id of the commenter (used to exclude self-mention).
	ActorID uuid.UUID
	// MentionedUserID is an optional direct reference to the mentioned user's ID.
	// When provided, it takes precedence over username parsing from CommentText.
	MentionedUserID *uuid.UUID
}

// DeliveryChannel names a way a notification reaches its recipient.
type DeliveryChannel string

const (
	// DeliveryChannelRealtime is the Socket.IO push that updates an open
	// client's bell and plays the chime.
	DeliveryChannelRealtime DeliveryChannel = "realtime"
	// DeliveryChannelPush is a Web Push to the recipient's browsers, which
	// reaches them with no tab open. A delivery row exists only when the
	// recipient has a subscription and has not switched the type off.
	DeliveryChannelPush DeliveryChannel = "push"
	// DeliveryChannelEmail is reserved; email still goes out as a plugin event.
	DeliveryChannelEmail DeliveryChannel = "email"
)

// PendingDelivery is one due delivery together with the notification columns a
// channel needs to build its message, including the display fields (actor,
// task, document and conversation titles) a channel that renders text needs.
type PendingDelivery struct {
	ID           uuid.UUID
	Channel      DeliveryChannel
	Attempts     int
	Notification Notification
}

// DeliveryOutcome is what the dispatcher decided for one claimed delivery.
type DeliveryOutcome struct {
	ID uuid.UUID
	// Err is nil when the delivery succeeded.
	Err error
	// Failed means stop retrying (attempts exhausted or the delivery expired);
	// otherwise a failed delivery is tried again at NextAttemptAt.
	Failed        bool
	NextAttemptAt time.Time
}

// DeliveryRepository is the dispatcher's view of the delivery outbox.
type DeliveryRepository interface {
	// LeaseDue takes up to limit pending deliveries of the channel that are due
	// at now and leases them: in one short transaction it locks them (replicas
	// take different rows), pushes their next attempt out to now+lease, and
	// commits. No lock is held afterwards, so the caller may do slow work (an
	// HTTP call) with the returned deliveries. A delivery whose outcome is never
	// recorded (a crash, a shutdown) simply becomes due again when its lease
	// runs out.
	LeaseDue(ctx context.Context, channel DeliveryChannel, now time.Time, limit int, lease time.Duration) ([]PendingDelivery, error)
	// RecordOutcomes stores what became of leased deliveries, in one transaction.
	RecordOutcomes(ctx context.Context, outcomes []DeliveryOutcome) error
	// Prune deletes finished deliveries: sent ones last updated before
	// sentBefore, failed ones before failedBefore. Pending rows are never
	// pruned.
	Prune(ctx context.Context, sentBefore, failedBefore time.Time) (int64, error)
}

// RealtimeCreatedPayload is the body of the notification.created realtime
// event for n. The notification service's immediate publish and the delivery
// dispatcher's retry both use it, so a client cannot tell them apart.
func RealtimeCreatedPayload(n *Notification) map[string]any {
	return map[string]any{
		"id":                   n.ID,
		"recipient_account_id": n.RecipientAccountID,
		"actor_member_id":      n.ActorMemberID,
		"type":                 string(n.Type),
		"task_id":              n.TaskID,
		"conversation_id":      n.ConversationID,
		"document_id":          n.DocumentID,
		"project_id":           n.ProjectID,
		"created_at":           n.CreatedAt,
	}
}

// ErrNotificationNotFound is returned when a notification does not exist or
// does not belong to the requesting user.
var ErrNotificationNotFound = errNotificationNotFound("notification not found")

// ErrNotificationExists is returned when a notification with the same id was
// stored before.
var ErrNotificationExists = errors.New("notification exists already")

type errNotificationNotFound string

func (e errNotificationNotFound) Error() string { return string(e) }

// ErrInvalidCursor is returned when a client-supplied pagination cursor
// fails to decode — see agentdom.ErrConversationInvalidCursor, which this
// mirrors.
var ErrInvalidCursor = errInvalidCursor("invalid pagination cursor")

type errInvalidCursor string

func (e errInvalidCursor) Error() string { return string(e) }

// Cursor holds the stable ordering fields for keyset-based pagination over
// a user's notification list, which is always ordered by created_at DESC,
// id DESC — same shape as agentdom.ConversationCursor/ActivityFeedCursor.
type Cursor struct {
	CreatedAt time.Time `json:"ca"`
	ID        string    `json:"id"`
}

// EncodeNotificationCursor builds an opaque base64 cursor from the last
// notification on a page.
func EncodeNotificationCursor(n *Notification) string {
	cur := Cursor{CreatedAt: n.CreatedAt.UTC(), ID: n.ID.String()}
	b, _ := json.Marshal(cur)
	return base64.URLEncoding.EncodeToString(b)
}

// DecodeNotificationCursor parses a cursor token produced by
// EncodeNotificationCursor.
func DecodeNotificationCursor(s string) (*Cursor, error) {
	b, err := base64.URLEncoding.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("decode cursor base64: %w", err)
	}
	var c Cursor
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("decode cursor json: %w", err)
	}
	c.CreatedAt = c.CreatedAt.UTC()
	return &c, nil
}
