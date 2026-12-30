// Package presenter maps domain/infrastructure errors to HTTP responses and
// wraps all payloads in a consistent envelope.
package presenter

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Paca-AI/api/internal/apierr"
	accountdom "github.com/Paca-AI/api/internal/domain/account"
	activitydom "github.com/Paca-AI/api/internal/domain/activity"
	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	annotationdom "github.com/Paca-AI/api/internal/domain/annotation"
	apikeydom "github.com/Paca-AI/api/internal/domain/apikey"
	attachmentdom "github.com/Paca-AI/api/internal/domain/attachment"
	domainauth "github.com/Paca-AI/api/internal/domain/auth"
	automationdom "github.com/Paca-AI/api/internal/domain/automation"
	docdom "github.com/Paca-AI/api/internal/domain/doc"
	environmentdom "github.com/Paca-AI/api/internal/domain/environment"
	filedom "github.com/Paca-AI/api/internal/domain/file"
	gitdom "github.com/Paca-AI/api/internal/domain/git"
	initiativedom "github.com/Paca-AI/api/internal/domain/initiative"
	mfadom "github.com/Paca-AI/api/internal/domain/mfa"
	notificationdom "github.com/Paca-AI/api/internal/domain/notification"
	pluginom "github.com/Paca-AI/api/internal/domain/plugin"
	projectdom "github.com/Paca-AI/api/internal/domain/project"
	projectgroupdom "github.com/Paca-AI/api/internal/domain/projectgroup"
	roledom "github.com/Paca-AI/api/internal/domain/role"
	settingsdom "github.com/Paca-AI/api/internal/domain/settings"
	sprintdom "github.com/Paca-AI/api/internal/domain/sprint"
	ssodom "github.com/Paca-AI/api/internal/domain/sso"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
	userdom "github.com/Paca-AI/api/internal/domain/user"
	"github.com/Paca-AI/api/internal/platform/secret"
	"github.com/Paca-AI/api/internal/transport/http/httpx"
)

// envelope is the standard JSON wrapper for every response.
type envelope struct {
	Success   bool   `json:"success"`
	Data      any    `json:"data,omitempty"`
	ErrorCode string `json:"error_code,omitempty"`
	Error     string `json:"error,omitempty"`
	// ErrorDetails carries structured, non-localized values for the handful
	// of error codes that need them (see apierr.Error.Details) — a client
	// renders its own translated message by interpolating these values
	// rather than displaying Error, which is English-only prose.
	ErrorDetails map[string]string `json:"error_details,omitempty"`
	// Issues lists the located problems of a body that failed validation
	// (see apierr.Error.Issues), e.g. the problems of a role policy.
	Issues    []apierr.Issue `json:"issues,omitempty"`
	RequestID string         `json:"request_id,omitempty"`
}

// OK writes a 200 success response.
func OK(w http.ResponseWriter, r *http.Request, data any) {
	httpx.WriteJSON(w, http.StatusOK, envelope{
		Success:   true,
		Data:      data,
		RequestID: httpx.RequestIDFromContext(r.Context()),
	})
}

// Created writes a 201 success response.
func Created(w http.ResponseWriter, r *http.Request, data any) {
	httpx.WriteJSON(w, http.StatusCreated, envelope{
		Success:   true,
		Data:      data,
		RequestID: httpx.RequestIDFromContext(r.Context()),
	})
}

// NoContent writes a 204 No Content response with no body.
func NoContent(w http.ResponseWriter) {
	w.WriteHeader(http.StatusNoContent)
}

// Accepted writes a 202 Accepted response — used by endpoints that queue
// work for asynchronous processing rather than completing it inline before
// responding (e.g. the automation webhook receiver).
func Accepted(w http.ResponseWriter, r *http.Request, data any) {
	httpx.WriteJSON(w, http.StatusAccepted, envelope{
		Success:   true,
		Data:      data,
		RequestID: httpx.RequestIDFromContext(r.Context()),
	})
}

// Error maps a domain/service error to an HTTP status + error code and writes
// a JSON error envelope.  If err is an *apierr.Error, its code is used
// directly; otherwise the code is derived from known domain sentinel errors.
func Error(w http.ResponseWriter, r *http.Request, err error) {
	f := describeError(r, err)
	if f.retryAfter != "" {
		w.Header().Set("Retry-After", f.retryAfter)
	}
	httpx.WriteJSON(w, f.status, envelope{
		Success:      false,
		ErrorCode:    string(f.code),
		Error:        f.message,
		ErrorDetails: f.details,
		Issues:       f.issues,
		RequestID:    httpx.RequestIDFromContext(r.Context()),
	})
}

// ErrorFields is what Error would answer for err, for a response that reports
// several outcomes in one body (a bulk request's per-item failures): the error
// code, the public message and the structured details.
func ErrorFields(r *http.Request, err error) (code, message string, details map[string]string) {
	f := describeError(r, err)
	return string(f.code), f.message, f.details
}

// errorDescription is what an error envelope says about one error.
type errorDescription struct {
	status     int
	code       apierr.Code
	message    string
	details    map[string]string
	issues     []apierr.Issue
	retryAfter string
}

func describeError(r *http.Request, err error) errorDescription {
	// Resolve *apierr.Error once: it both settles the status/code (mirroring
	// statusAndCodeFor's own precedence) and carries any structured Details,
	// so a second errors.As walk isn't needed below.
	var apiErr *apierr.Error
	var status int
	var code apierr.Code
	if errors.As(err, &apiErr) {
		code = apiErr.Code
		status = httpStatusForCode(code)
	} else {
		status, code = statusAndCodeFor(err)
	}

	// For internal/unexpected errors, avoid leaking implementation details to clients.
	publicMsg := strings.TrimPrefix(err.Error(), "tx: ") // added by postgres.WithTx
	if status == http.StatusInternalServerError || code == apierr.CodeInternalError {
		slog.Error("unhandled error", "error", err, "request_id", httpx.RequestIDFromContext(r.Context()))
		publicMsg = "internal server error"
	}

	var details map[string]string
	var issues []apierr.Issue
	var retryAfter string
	var locked *mfadom.LockedError
	if errors.As(err, &locked) {
		secs := int(locked.RetryAfter.Seconds()) + 1
		details = map[string]string{"retry_after_seconds": strconv.Itoa(secs)}
		retryAfter = strconv.Itoa(secs)
	}
	if apiErr != nil {
		details = apiErr.Details
		issues = apiErr.Issues
	}
	// A doc If-Match conflict names the version that is stored now.
	var docConflict *docdom.VersionConflictError
	// A conflict with no stored version (If-Match on a path that has no
	// document) has nothing to name, so it carries no details.
	if details == nil && errors.As(err, &docConflict) && (docConflict.CurrentHash != "" || !docConflict.UpdatedAt.IsZero()) {
		details = map[string]string{
			"content_hash": docConflict.CurrentHash,
			"updated_at":   docConflict.UpdatedAt.UTC().Format(time.RFC3339Nano),
		}
		if docConflict.UpdatedBy != nil {
			details["updated_by"] = docConflict.UpdatedBy.String()
		}
		for k, v := range map[string]string{"note": docConflict.Note, "client": docConflict.Client, "task": docConflict.Task} {
			if v != "" {
				details[k] = v
			}
		}
	}
	// A refused unlock or locked edit names who holds the lock.
	var lockForbidden *docdom.LockForbiddenError
	if details == nil && errors.As(err, &lockForbidden) && lockForbidden.LockedBy != nil {
		details = map[string]string{"locked_by": lockForbidden.LockedBy.String()}
	}
	// A refused completion names the open blockers, e.g. "12,15".
	var blocked *taskdom.BlockedByOpenTasksError
	if details == nil && errors.As(err, &blocked) {
		nums := make([]string, len(blocked.TaskNumbers))
		for i, n := range blocked.TaskNumbers {
			nums[i] = strconv.FormatInt(n, 10)
		}
		details = map[string]string{"blocking_task_numbers": strings.Join(nums, ",")}
	}
	var fieldErr *agentdom.FieldNotSupportedError
	if details == nil && errors.As(err, &fieldErr) {
		details = map[string]string{"fields": strings.Join(fieldErr.Fields, ",")}
	}

	// A provider's explanation of a git failure (see gitdom.DetailedError).
	var detailed *gitdom.DetailedError
	if details == nil && errors.As(err, &detailed) && detailed.Detail != "" {
		details = map[string]string{"provider_message": detailed.Detail}
	}

	return errorDescription{
		status: status, code: code, message: publicMsg,
		details: details, issues: issues, retryAfter: retryAfter,
	}
}

// statusAndCodeFor returns the HTTP status and apierr.Code for err.
func statusAndCodeFor(err error) (int, apierr.Code) {
	// Prefer an explicit apierr.Error if one was constructed upstream.
	var apiErr *apierr.Error
	if errors.As(err, &apiErr) {
		return httpStatusForCode(apiErr.Code), apiErr.Code
	}

	// Map domain sentinel errors to codes.
	switch {
	case errors.Is(err, domainauth.ErrInvalidCredentials):
		return http.StatusUnauthorized, apierr.CodeInvalidCredentials
	case errors.Is(err, mfadom.ErrRequired):
		return http.StatusUnauthorized, apierr.CodeMFARequired
	case errors.Is(err, mfadom.ErrInvalidCode):
		return http.StatusUnauthorized, apierr.CodeMFAInvalidCode
	case errors.Is(err, mfadom.ErrLocked):
		return http.StatusTooManyRequests, apierr.CodeTooManyRequests
	case errors.Is(err, mfadom.ErrSelfLockout):
		return http.StatusBadRequest, apierr.CodeSelfLockout
	case errors.Is(err, mfadom.ErrSetupRequired):
		return http.StatusForbidden, apierr.CodeMFASetupRequired
	case errors.Is(err, mfadom.ErrSetupNotRequired):
		return http.StatusForbidden, apierr.CodeForbidden
	case errors.Is(err, mfadom.ErrIPNotAllowed):
		return http.StatusForbidden, apierr.CodeIPNotAllowed
	case errors.Is(err, mfadom.ErrPasswordLoginDisabled):
		return http.StatusForbidden, apierr.CodePasswordLoginDisabled
	case errors.Is(err, mfadom.ErrSSOOnlyNoProvider):
		return http.StatusBadRequest, apierr.CodeSSOOnlyNoProvider
	case errors.Is(err, mfadom.ErrAlreadyEnabled):
		return http.StatusConflict, apierr.CodeMFAAlreadyEnabled
	case errors.Is(err, mfadom.ErrNotEnabled):
		return http.StatusConflict, apierr.CodeMFANotEnabled
	case errors.Is(err, automationdom.ErrSecretsReentryRequired):
		return http.StatusBadRequest, apierr.CodeAutomationSecretsReentryRequired
	case errors.Is(err, secret.ErrNotConfigured):
		return http.StatusServiceUnavailable, apierr.CodeEncryptionNotConfigured
	case errors.Is(err, mfadom.ErrUnavailable):
		return http.StatusServiceUnavailable, apierr.CodeMFAUnavailable
	case errors.Is(err, mfadom.ErrPasskeyUnavailable):
		return http.StatusServiceUnavailable, apierr.CodeMFAUnavailable
	case errors.Is(err, mfadom.ErrPasskeyInvalid):
		return http.StatusBadRequest, apierr.CodePasskeyInvalid
	case errors.Is(err, mfadom.ErrPasskeyLimit):
		return http.StatusConflict, apierr.CodePasskeyLimit
	case errors.Is(err, mfadom.ErrPasskeyNotFound):
		return http.StatusNotFound, apierr.CodePasskeyNotFound
	case errors.Is(err, mfadom.ErrInvalidCIDR):
		return http.StatusBadRequest, apierr.CodeInvalidCIDR
	case errors.Is(err, domainauth.ErrTokenInvalid):
		return http.StatusUnauthorized, apierr.CodeTokenInvalid
	case errors.Is(err, domainauth.ErrSessionNotFound):
		return http.StatusNotFound, apierr.CodeSessionNotFound
	case errors.Is(err, domainauth.ErrSessionInvalidated):
		return http.StatusUnauthorized, apierr.CodeTokenInvalid
	case errors.Is(err, userdom.ErrNotFound):
		return http.StatusNotFound, apierr.CodeUserNotFound
	case errors.Is(err, userdom.ErrUsernameTaken):
		return http.StatusConflict, apierr.CodeUsernameTaken
	case errors.Is(err, userdom.ErrEmailTaken):
		return http.StatusConflict, apierr.CodeEmailTaken
	case errors.Is(err, userdom.ErrInvalidCursor):
		return http.StatusBadRequest, apierr.CodeUserInvalidCursor
	case errors.Is(err, userdom.ErrForbidden):
		return http.StatusForbidden, apierr.CodeForbidden
	case errors.Is(err, userdom.ErrInvalidCurrentPassword):
		return http.StatusUnprocessableEntity, apierr.CodeInvalidCurrentPassword
	case errors.Is(err, userdom.ErrPasswordSetTokenInvalid):
		return http.StatusUnprocessableEntity, apierr.CodePasswordSetTokenInvalid
	case errors.Is(err, attachmentdom.ErrInvalidCursor):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, taskdom.ErrInvalidCursor):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, roledom.ErrInvalidCursor):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, roledom.ErrNotFound):
		return http.StatusNotFound, apierr.CodeRoleNotFound
	case errors.Is(err, roledom.ErrNameTaken):
		return http.StatusConflict, apierr.CodeRoleNameTaken
	case errors.Is(err, roledom.ErrNameInvalid):
		return http.StatusBadRequest, apierr.CodeRoleNameInvalid
	case errors.Is(err, roledom.ErrSystemRole):
		return http.StatusConflict, apierr.CodeRoleIsSystem
	case errors.Is(err, roledom.ErrIsDefault):
		return http.StatusConflict, apierr.CodeRoleIsDefault
	case errors.Is(err, roledom.ErrUsedByProjectGroup):
		return http.StatusConflict, apierr.CodeRoleUsedByProjectGroup
	case errors.Is(err, roledom.ErrLastWildcard):
		return http.StatusConflict, apierr.CodeRoleLastAdmin
	case errors.Is(err, roledom.ErrNotAttachable):
		return http.StatusUnprocessableEntity, apierr.CodeRoleNotAttachable
	case errors.Is(err, roledom.ErrNoDefault):
		return http.StatusConflict, apierr.CodeRoleNoDefault
	case errors.Is(err, roledom.ErrRoleRequired):
		return http.StatusBadRequest, apierr.CodeRoleRequired
	case errors.Is(err, roledom.ErrUserNotFound):
		return http.StatusNotFound, apierr.CodeUserNotFound
	case errors.Is(err, accountdom.ErrServiceAccountNotFound), errors.Is(err, roledom.ErrServiceAccountNotFound):
		return http.StatusNotFound, apierr.CodeServiceAccountNotFound
	case errors.Is(err, accountdom.ErrNameInvalid):
		return http.StatusBadRequest, apierr.CodeServiceAccountNameInvalid
	case errors.Is(err, accountdom.ErrDescriptionTooLong):
		return http.StatusBadRequest, apierr.CodeServiceAccountDescriptionTooLong
	case errors.Is(err, roledom.ErrAgentNotFound):
		return http.StatusNotFound, apierr.CodeAgentNotFound
	case errors.Is(err, roledom.ErrProjectNotFound):
		return http.StatusNotFound, apierr.CodeProjectNotFound
	case errors.Is(err, roledom.ErrMemberNotFound):
		return http.StatusNotFound, apierr.CodeProjectMemberNotFound
	case errors.Is(err, projectdom.ErrNotFound):
		return http.StatusNotFound, apierr.CodeProjectNotFound
	case errors.Is(err, projectdom.ErrNameTaken):
		return http.StatusConflict, apierr.CodeProjectNameTaken
	case errors.Is(err, projectdom.ErrNameInvalid):
		return http.StatusBadRequest, apierr.CodeProjectNameInvalid
	case errors.Is(err, projectdom.ErrPrefixTaken):
		return http.StatusConflict, apierr.CodeProjectPrefixTaken
	case errors.Is(err, projectdom.ErrPrefixInvalid):
		return http.StatusBadRequest, apierr.CodeProjectPrefixInvalid
	case errors.Is(err, projectdom.ErrSettingsInvalid):
		return http.StatusBadRequest, apierr.CodeProjectSettingsInvalid
	case errors.Is(err, ssodom.ErrProviderNotFound):
		return http.StatusNotFound, apierr.CodeSSOProviderNotFound
	case errors.Is(err, ssodom.ErrSlugTaken):
		return http.StatusConflict, apierr.CodeSSOProviderSlugTaken
	case errors.Is(err, ssodom.ErrInvalidProvider):
		return http.StatusBadRequest, apierr.CodeSSOProviderInvalid
	case errors.Is(err, ssodom.ErrDiscoveryFailed):
		return http.StatusBadRequest, apierr.CodeSSODiscoveryFailed
	case errors.Is(err, settingsdom.ErrInvalidColor):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, settingsdom.ErrBrandNameTooLong):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, settingsdom.ErrInvalidRedirectURI):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, projectdom.ErrInvalidMemberCursor):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, projectdom.ErrMemberNotFound):
		return http.StatusNotFound, apierr.CodeProjectMemberNotFound
	case errors.Is(err, projectdom.ErrMemberAlreadyAdded):
		return http.StatusConflict, apierr.CodeProjectMemberAlreadyAdded
	case errors.Is(err, projectdom.ErrMemberFromGroup):
		return http.StatusConflict, apierr.CodeProjectMemberFromGroup
	case errors.Is(err, projectdom.ErrAgentNotInvitable):
		return http.StatusConflict, apierr.CodeProjectAgentNotInvitable
	case errors.Is(err, taskdom.ErrVersionConflict), errors.Is(err, sprintdom.ErrVersionConflict), errors.Is(err, docdom.ErrVersionConflict):
		return http.StatusPreconditionFailed, apierr.CodeVersionConflict
	case errors.Is(err, taskdom.ErrTaskNotFound):
		return http.StatusNotFound, apierr.CodeTaskNotFound
	case errors.Is(err, initiativedom.ErrNotFound):
		return http.StatusNotFound, apierr.CodeInitiativeNotFound
	case errors.Is(err, initiativedom.ErrTitleInvalid):
		return http.StatusBadRequest, apierr.CodeInitiativeTitleInvalid
	case errors.Is(err, initiativedom.ErrStatusInvalid):
		return http.StatusBadRequest, apierr.CodeInitiativeStatusInvalid
	case errors.Is(err, initiativedom.ErrDatesInvalid):
		return http.StatusBadRequest, apierr.CodeInitiativeDatesInvalid
	case errors.Is(err, initiativedom.ErrMetricInvalid),
		errors.Is(err, initiativedom.ErrOwnerInvalid),
		errors.Is(err, initiativedom.ErrInvalidCursor):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, projectgroupdom.ErrNotFound):
		return http.StatusNotFound, apierr.CodeProjectGroupNotFound
	case errors.Is(err, projectgroupdom.ErrNameInvalid):
		return http.StatusBadRequest, apierr.CodeProjectGroupNameInvalid
	case errors.Is(err, projectgroupdom.ErrHasMembers):
		return http.StatusConflict, apierr.CodeProjectGroupHasMembers
	case errors.Is(err, taskdom.ErrTaskTitleInvalid):
		return http.StatusBadRequest, apierr.CodeTaskTitleInvalid
	case errors.Is(err, taskdom.ErrEpicCannotHaveParent):
		return http.StatusBadRequest, apierr.CodeEpicCannotHaveParent
	case errors.Is(err, taskdom.ErrTaskCannotBeOwnParent):
		return http.StatusBadRequest, apierr.CodeTaskCannotBeOwnParent
	case errors.Is(err, taskdom.ErrTaskParentCycleDetected):
		return http.StatusBadRequest, apierr.CodeTaskParentCycleDetected
	case errors.Is(err, taskdom.ErrTaskParentNotInProject):
		return http.StatusBadRequest, apierr.CodeTaskParentNotInProject
	case errors.Is(err, taskdom.ErrTaskRefNotInProject):
		return http.StatusBadRequest, apierr.CodeTaskRefNotInProject
	case errors.Is(err, taskdom.ErrTaskLinkCycle):
		return http.StatusConflict, apierr.CodeTaskLinkCycle
	case errors.Is(err, taskdom.ErrTaskBlockedByOpenTasks):
		return http.StatusConflict, apierr.CodeTaskBlockedByOpenTasks
	case errors.Is(err, taskdom.ErrTaskAssignmentModeInvalid):
		return http.StatusBadRequest, apierr.CodeTaskAssignmentModeInvalid
	case errors.Is(err, taskdom.ErrTypeNotFound):
		return http.StatusNotFound, apierr.CodeTaskTypeNotFound
	case errors.Is(err, taskdom.ErrTypeNameInvalid):
		return http.StatusBadRequest, apierr.CodeTaskTypeNameInvalid
	case errors.Is(err, taskdom.ErrTypeIsSystem):
		return http.StatusForbidden, apierr.CodeTaskTypeIsSystem
	case errors.Is(err, taskdom.ErrTypeNameReserved):
		return http.StatusConflict, apierr.CodeTaskTypeNameReserved
	case errors.Is(err, taskdom.ErrTypeIsDefault):
		return http.StatusConflict, apierr.CodeTaskTypeIsDefault
	case errors.Is(err, taskdom.ErrStatusNotFound):
		return http.StatusNotFound, apierr.CodeTaskStatusNotFound
	case errors.Is(err, taskdom.ErrStatusNameInvalid):
		return http.StatusBadRequest, apierr.CodeTaskStatusNameInvalid
	case errors.Is(err, taskdom.ErrStatusCategoryInvalid):
		return http.StatusBadRequest, apierr.CodeTaskStatusCategoryInvalid
	case errors.Is(err, taskdom.ErrStatusReorderInvalid):
		return http.StatusBadRequest, apierr.CodeTaskStatusReorderInvalid
	case errors.Is(err, taskdom.ErrStatusInUseByAutomation):
		return http.StatusConflict, apierr.CodeTaskStatusInUseByAutomation
	case errors.Is(err, taskdom.ErrStatusIsDefault):
		return http.StatusConflict, apierr.CodeTaskStatusIsDefault
	case errors.Is(err, sprintdom.ErrSprintNotFound):
		return http.StatusNotFound, apierr.CodeSprintNotFound
	case errors.Is(err, sprintdom.ErrSprintNameInvalid):
		return http.StatusBadRequest, apierr.CodeSprintNameInvalid
	case errors.Is(err, sprintdom.ErrSprintStatusInvalid):
		return http.StatusBadRequest, apierr.CodeSprintStatusInvalid
	case errors.Is(err, sprintdom.ErrSprintDateRangeInvalid):
		return http.StatusBadRequest, apierr.CodeSprintDateRangeInvalid
	case errors.Is(err, sprintdom.ErrSprintAlreadyComplete):
		return http.StatusConflict, apierr.CodeSprintAlreadyComplete
	case errors.Is(err, sprintdom.ErrViewNotFound):
		return http.StatusNotFound, apierr.CodeViewNotFound
	case errors.Is(err, sprintdom.ErrViewNameInvalid):
		return http.StatusBadRequest, apierr.CodeViewNameInvalid
	case errors.Is(err, sprintdom.ErrViewTypeInvalid):
		return http.StatusBadRequest, apierr.CodeViewTypeInvalid
	case errors.Is(err, sprintdom.ErrViewIsLastView):
		return http.StatusConflict, apierr.CodeViewIsLastView
	case errors.Is(err, sprintdom.ErrViewReorderInvalid):
		return http.StatusBadRequest, apierr.CodeViewReorderInvalid
	case errors.Is(err, sprintdom.ErrViewPluginConfigRequired):
		return http.StatusBadRequest, apierr.CodeViewPluginConfigRequired
	case errors.Is(err, sprintdom.ErrViewNoteTypeChange):
		return http.StatusBadRequest, apierr.CodeViewNoteTypeChange
	case errors.Is(err, taskdom.ErrCustomFieldNotFound):
		return http.StatusNotFound, apierr.CodeCustomFieldNotFound
	case errors.Is(err, taskdom.ErrCustomFieldKeyInvalid):
		return http.StatusBadRequest, apierr.CodeCustomFieldKeyInvalid
	case errors.Is(err, taskdom.ErrCustomFieldKeyTaken):
		return http.StatusConflict, apierr.CodeCustomFieldKeyTaken
	case errors.Is(err, taskdom.ErrCustomFieldTypeInvalid):
		return http.StatusBadRequest, apierr.CodeCustomFieldTypeInvalid
	case errors.Is(err, taskdom.ErrCustomFieldNameInvalid):
		return http.StatusBadRequest, apierr.CodeCustomFieldNameInvalid
	case errors.Is(err, filedom.ErrNodeNotFound), errors.Is(err, filedom.ErrUploadScopeMismatch),
		errors.Is(err, attachmentdom.ErrFolderNotInTask):
		return http.StatusNotFound, apierr.CodeFileNodeNotFound
	case errors.Is(err, filedom.ErrNameInvalid):
		return http.StatusBadRequest, apierr.CodeFileNameInvalid
	case errors.Is(err, filedom.ErrNodeLocked), errors.Is(err, filedom.ErrMoveAcrossTask):
		return http.StatusConflict, apierr.CodeFileNodeLocked
	case errors.Is(err, filedom.ErrNotFolder):
		return http.StatusBadRequest, apierr.CodeFileNotFolder
	case errors.Is(err, filedom.ErrNotFile):
		return http.StatusBadRequest, apierr.CodeFileNotFile
	case errors.Is(err, filedom.ErrMoveIntoSelf):
		return http.StatusBadRequest, apierr.CodeFileMoveIntoSelf
	case errors.Is(err, filedom.ErrNodeTrashed):
		return http.StatusConflict, apierr.CodeFileNodeTrashed
	case errors.Is(err, filedom.ErrNodeNotTrashed):
		return http.StatusConflict, apierr.CodeFileNodeNotTrashed
	case errors.Is(err, filedom.ErrFolderNotEmpty):
		return http.StatusConflict, apierr.CodeFileFolderNotEmpty
	case errors.Is(err, filedom.ErrUploadNotComplete):
		return http.StatusConflict, apierr.CodeFileUploadIncomplete
	case errors.Is(err, filedom.ErrFileTooLarge):
		return http.StatusRequestEntityTooLarge, apierr.CodeFileTooLarge
	case errors.Is(err, filedom.ErrInvalidType):
		return http.StatusBadRequest, apierr.CodeFileTypeInvalid
	case errors.Is(err, attachmentdom.ErrFileNotFound):
		return http.StatusNotFound, apierr.CodeFileNotFound
	case errors.Is(err, attachmentdom.ErrAttachmentNotFound):
		return http.StatusNotFound, apierr.CodeAttachmentNotFound
	case errors.Is(err, attachmentdom.ErrTaskNotInProject):
		return http.StatusNotFound, apierr.CodeTaskNotFound
	case errors.Is(err, attachmentdom.ErrDocNotInProject):
		return http.StatusNotFound, apierr.CodeDocNotFound
	case errors.Is(err, attachmentdom.ErrUploadNotPending):
		return http.StatusConflict, apierr.CodeUploadNotPending
	case errors.Is(err, attachmentdom.ErrFileSizeZero),
		errors.Is(err, attachmentdom.ErrFileNameEmpty),
		errors.Is(err, attachmentdom.ErrContentTypeEmpty):
		return http.StatusBadRequest, apierr.CodeAttachmentInvalid
	case errors.Is(err, attachmentdom.ErrDocFileMismatch):
		return http.StatusNotFound, apierr.CodeFileNotFound
	case errors.Is(err, attachmentdom.ErrMultipartUploadIDRequired):
		return http.StatusBadRequest, apierr.CodeMultipartUploadIDRequired
	case errors.Is(err, attachmentdom.ErrNotMultipartUpload):
		return http.StatusBadRequest, apierr.CodeNotMultipartUpload
	case errors.Is(err, attachmentdom.ErrUploadIDMismatch):
		return http.StatusBadRequest, apierr.CodeUploadIDMismatch
	case errors.Is(err, attachmentdom.ErrMultipartPartsEmpty):
		return http.StatusBadRequest, apierr.CodeMultipartPartsEmpty
	case errors.Is(err, attachmentdom.ErrAvatarTooLarge),
		errors.Is(err, attachmentdom.ErrAvatarContentTypeInvalid),
		errors.Is(err, attachmentdom.ErrAvatarDecodeFailed),
		errors.Is(err, attachmentdom.ErrAvatarDimensionsTooLarge):
		return http.StatusBadRequest, apierr.CodeAttachmentInvalid
	case errors.Is(err, attachmentdom.ErrAvatarOwnerMismatch):
		return http.StatusNotFound, apierr.CodeFileNotFound
	case errors.Is(err, attachmentdom.ErrAttachmentContentTooLarge):
		return http.StatusRequestEntityTooLarge, apierr.CodeAttachmentTooLarge
	case errors.Is(err, taskdom.ErrActivityNotFound):
		return http.StatusNotFound, apierr.CodeActivityNotFound
	case errors.Is(err, taskdom.ErrActivityForbidden):
		return http.StatusForbidden, apierr.CodeActivityForbidden
	case errors.Is(err, taskdom.ErrActivityNotAComment):
		return http.StatusBadRequest, apierr.CodeActivityNotAComment
	case errors.Is(err, taskdom.ErrCommentContentInvalid):
		return http.StatusBadRequest, apierr.CodeCommentContentInvalid
	case errors.Is(err, taskdom.ErrCommentActorUnidentified):
		return http.StatusBadRequest, apierr.CodeCommentActorUnidentified
	case errors.Is(err, taskdom.ErrTaskLinkNotFound):
		return http.StatusNotFound, apierr.CodeTaskLinkNotFound
	case errors.Is(err, taskdom.ErrTaskLinkSelf):
		return http.StatusBadRequest, apierr.CodeTaskLinkSelf
	case errors.Is(err, taskdom.ErrTaskLinkDuplicate):
		return http.StatusConflict, apierr.CodeTaskLinkDuplicate
	case errors.Is(err, taskdom.ErrTaskLinkCrossProject):
		return http.StatusBadRequest, apierr.CodeTaskLinkCrossProject
	case errors.Is(err, environmentdom.ErrInvalidCursor):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, agentdom.ErrInvalidCursor):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, sprintdom.ErrInvalidCursor):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, apikeydom.ErrInvalidCursor):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, accountdom.ErrInvalidCursor):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, automationdom.ErrInvalidCursor):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, activitydom.ErrInvalidCursor):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, docdom.ErrInvalidCursor):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, docdom.ErrTooManyDocIDs):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, docdom.ErrDocNotFound):
		return http.StatusNotFound, apierr.CodeDocNotFound
	case errors.Is(err, docdom.ErrDocTitleInvalid):
		return http.StatusBadRequest, apierr.CodeDocTitleInvalid
	case errors.Is(err, docdom.ErrDocLocked):
		return http.StatusConflict, apierr.CodeDocLocked
	case errors.Is(err, docdom.ErrDocLockForbidden):
		return http.StatusForbidden, apierr.CodeDocLockForbidden
	case errors.Is(err, docdom.ErrDocLockNeedsSource):
		return http.StatusBadRequest, apierr.CodeDocLockNeedsSource
	case errors.Is(err, docdom.ErrNoteViewInvalid):
		return http.StatusBadRequest, apierr.CodeDocNoteViewInvalid
	case errors.Is(err, docdom.ErrNoteViewTaken):
		return http.StatusConflict, apierr.CodeDocNoteViewTaken
	case errors.Is(err, docdom.ErrNoteInFolder):
		return http.StatusBadRequest, apierr.CodeDocNoteInFolder
	case errors.Is(err, docdom.ErrDocPathInvalid):
		return http.StatusBadRequest, apierr.CodeDocPathInvalid
	case errors.Is(err, docdom.ErrDocPathIsFolder):
		return http.StatusConflict, apierr.CodeDocPathIsFolder
	case errors.Is(err, docdom.ErrDocPathChanged):
		return http.StatusConflict, apierr.CodeDocPathChanged
	case errors.Is(err, docdom.ErrDocSourceInvalid):
		return http.StatusBadRequest, apierr.CodeDocSourceInvalid
	case errors.Is(err, docdom.ErrFolderNotFound):
		return http.StatusNotFound, apierr.CodeDocFolderNotFound
	case errors.Is(err, docdom.ErrFolderNameInvalid):
		return http.StatusBadRequest, apierr.CodeDocFolderNameInvalid
	case errors.Is(err, docdom.ErrFolderNotInProject):
		return http.StatusBadRequest, apierr.CodeDocFolderNotInProject
	case errors.Is(err, docdom.ErrFolderSelfParent):
		return http.StatusBadRequest, apierr.CodeDocFolderSelfParent
	case errors.Is(err, docdom.ErrFolderCycle):
		return http.StatusBadRequest, apierr.CodeDocFolderCycle
	case errors.Is(err, docdom.ErrSnapshotNotFound):
		return http.StatusNotFound, apierr.CodeDocSnapshotNotFound
	case errors.Is(err, docdom.ErrActivityNotFound):
		return http.StatusNotFound, apierr.CodeDocActivityNotFound
	case errors.Is(err, docdom.ErrActivityForbidden):
		return http.StatusForbidden, apierr.CodeDocActivityForbidden
	case errors.Is(err, docdom.ErrActivityNotAComment):
		return http.StatusBadRequest, apierr.CodeDocActivityNotAComment
	case errors.Is(err, docdom.ErrCommentContentInvalid):
		return http.StatusBadRequest, apierr.CodeDocCommentContentInvalid
	case errors.Is(err, docdom.ErrCommentActorUnidentified):
		return http.StatusBadRequest, apierr.CodeDocCommentActorUnidentified
	case errors.Is(err, notificationdom.ErrNotificationNotFound):
		return http.StatusNotFound, apierr.CodeNotificationNotFound
	case errors.Is(err, notificationdom.ErrInvalidCursor):
		return http.StatusBadRequest, apierr.CodeNotificationInvalidCursor
	case errors.Is(err, apikeydom.ErrNotFound):
		return http.StatusNotFound, apierr.CodeAPIKeyNotFound
	case errors.Is(err, apikeydom.ErrRevoked):
		return http.StatusUnauthorized, apierr.CodeAPIKeyRevoked
	case errors.Is(err, apikeydom.ErrExpired):
		return http.StatusUnauthorized, apierr.CodeAPIKeyExpired
	case errors.Is(err, apikeydom.ErrNameInvalid):
		return http.StatusBadRequest, apierr.CodeAPIKeyNameInvalid
	case errors.Is(err, apikeydom.ErrNameTooLong):
		return http.StatusBadRequest, apierr.CodeAPIKeyNameTooLong
	case errors.Is(err, apikeydom.ErrForbidden):
		return http.StatusForbidden, apierr.CodeForbidden
	case errors.Is(err, pluginom.ErrNotFound):
		return http.StatusNotFound, apierr.CodePluginNotFound
	case errors.Is(err, pluginom.ErrNameTaken):
		return http.StatusConflict, apierr.CodePluginNameTaken
	// --- Agent errors -------------------------------------------------------
	case errors.Is(err, agentdom.ErrAgentNotFound):
		return http.StatusNotFound, apierr.CodeAgentNotFound
	case errors.Is(err, agentdom.ErrAgentHandleTaken):
		return http.StatusConflict, apierr.CodeAgentHandleTaken
	case errors.Is(err, agentdom.ErrAgentHandleInvalid):
		return http.StatusBadRequest, apierr.CodeAgentHandleInvalid
	case errors.Is(err, agentdom.ErrAgentNameInvalid):
		return http.StatusBadRequest, apierr.CodeAgentNameInvalid
	case errors.Is(err, agentdom.ErrProjectNotAllowed):
		return http.StatusForbidden, apierr.CodeAgentProjectNotAllowed
	case errors.Is(err, agentdom.ErrAgentTypeInvalid):
		return http.StatusBadRequest, apierr.CodeAgentTypeInvalid
	case errors.Is(err, agentdom.ErrACPProviderInvalid):
		return http.StatusBadRequest, apierr.CodeAgentACPProviderInvalid
	case errors.Is(err, agentdom.ErrACPCommandRequired):
		return http.StatusBadRequest, apierr.CodeAgentACPCommandRequired
	case errors.Is(err, agentdom.ErrACPModelInvalid):
		return http.StatusBadRequest, apierr.CodeAgentACPModelInvalid
	case errors.Is(err, agentdom.ErrFieldNotSupportedForAgentType):
		return http.StatusBadRequest, apierr.CodeAgentFieldNotSupportedForType
	case errors.Is(err, agentdom.ErrMCPServerNotFound):
		return http.StatusNotFound, apierr.CodeAgentMCPServerNotFound
	case errors.Is(err, agentdom.ErrSkillNotFound):
		return http.StatusNotFound, apierr.CodeAgentSkillNotFound
	case errors.Is(err, agentdom.ErrSkillNameReserved):
		return http.StatusBadRequest, apierr.CodeAgentSkillNameReserved
	case errors.Is(err, agentdom.ErrSkillNameInvalid):
		return http.StatusBadRequest, apierr.CodeAgentSkillNameInvalid
	case errors.Is(err, agentdom.ErrNotSupportedForACPAgent):
		return http.StatusBadRequest, apierr.CodeAgentNotSupportedForACPAgent
	case errors.Is(err, agentdom.ErrHookNotFound):
		return http.StatusNotFound, apierr.CodeAgentHookNotFound
	case errors.Is(err, agentdom.ErrHookCommandRequired):
		return http.StatusBadRequest, apierr.CodeAgentHookCommandRequired
	case errors.Is(err, agentdom.ErrHookEventInvalid):
		return http.StatusBadRequest, apierr.CodeAgentHookEventInvalid
	case errors.Is(err, agentdom.ErrHookTimeoutInvalid):
		return http.StatusBadRequest, apierr.CodeAgentHookTimeoutInvalid
	case errors.Is(err, agentdom.ErrHookOnErrorInvalid):
		return http.StatusBadRequest, apierr.CodeAgentHookOnErrorInvalid
	case errors.Is(err, agentdom.ErrHookPositionInvalid):
		return http.StatusBadRequest, apierr.CodeAgentHookPositionInvalid
	case errors.Is(err, agentdom.ErrHookBlockingInvalid):
		return http.StatusBadRequest, apierr.CodeAgentHookBlockingInvalid
	case errors.Is(err, agentdom.ErrHookNotSupportedForAgentType):
		return http.StatusBadRequest, apierr.CodeAgentHookNotSupportedForAgentType
	case errors.Is(err, agentdom.ErrConversationNotFound):
		return http.StatusNotFound, apierr.CodeAgentConversationNotFound
	case errors.Is(err, agentdom.ErrConversationNotRunning):
		return http.StatusConflict, apierr.CodeAgentConversationNotRunning
	case errors.Is(err, agentdom.ErrConversationAlreadyStopped):
		return http.StatusConflict, apierr.CodeAgentConversationAlreadyStopped
	case errors.Is(err, agentdom.ErrPermissionRequestNotFound):
		return http.StatusNotFound, apierr.CodeAgentPermissionRequestNotFound
	case errors.Is(err, agentdom.ErrPermissionRequestClosed):
		return http.StatusConflict, apierr.CodeAgentPermissionRequestClosed
	case errors.Is(err, agentdom.ErrPermissionOptionInvalid):
		return http.StatusBadRequest, apierr.CodeAgentPermissionOptionInvalid
	case errors.Is(err, agentdom.ErrConversationBusy):
		return http.StatusConflict, apierr.CodeAgentConversationBusy
	case errors.Is(err, agentdom.ErrConversationNotRetryable):
		return http.StatusConflict, apierr.CodeAgentConversationNotRetryable
	case errors.Is(err, agentdom.ErrConversationRetryInProgress):
		return http.StatusConflict, apierr.CodeAgentConversationRetryInProgress
	case errors.Is(err, agentdom.ErrConversationInvalidCursor):
		return http.StatusBadRequest, apierr.CodeAgentConversationInvalidCursor
	case errors.Is(err, agentdom.ErrConversationEventInvalidCursor):
		return http.StatusBadRequest, apierr.CodeAgentConversationEventInvalidCursor
	case errors.Is(err, agentdom.ErrChatSessionNotFound):
		return http.StatusNotFound, apierr.CodeAgentChatSessionNotFound
	case errors.Is(err, agentdom.ErrEnvVarNotFound):
		return http.StatusNotFound, apierr.CodeAgentEnvVarNotFound
	case errors.Is(err, agentdom.ErrEnvVarKeyTaken):
		return http.StatusConflict, apierr.CodeAgentEnvVarKeyTaken
	case errors.Is(err, agentdom.ErrEnvVarKeyInvalid):
		return http.StatusBadRequest, apierr.CodeAgentEnvVarKeyInvalid
	case errors.Is(err, agentdom.ErrAPIKeyReentryRequired):
		return http.StatusBadRequest, apierr.CodeAgentAPIKeyReentryRequired
	case errors.Is(err, agentdom.ErrEnvVarRedirectsAPIKey):
		return http.StatusBadRequest, apierr.CodeAgentEnvVarRedirectsAPIKey
	case errors.Is(err, agentdom.ErrMCPSecretsReentryRequired):
		return http.StatusBadRequest, apierr.CodeAgentMCPSecretsReentryRequired
	case errors.Is(err, projectdom.ErrJevAPIKeyReentryRequired):
		return http.StatusBadRequest, apierr.CodeProjectJevAPIKeyReentryRequired
	case errors.Is(err, ssodom.ErrSecretReentryRequired):
		return http.StatusBadRequest, apierr.CodeSSOClientSecretReentryRequired
	case errors.Is(err, agentdom.ErrEnvVarKeyReserved):
		return http.StatusBadRequest, apierr.CodeAgentEnvVarKeyReserved
	case errors.Is(err, agentdom.ErrDefaultEnvironmentInvalid):
		return http.StatusBadRequest, apierr.CodeAgentDefaultEnvironmentInvalid
	case errors.Is(err, agentdom.ErrDefaultFolderInvalid):
		return http.StatusBadRequest, apierr.CodeAgentDefaultFolderInvalid
	case errors.Is(err, agentdom.ErrParallelismLimitRequiresIsolatedSandbox):
		return http.StatusBadRequest, apierr.CodeAgentParallelismLimitUnsupported
	case errors.Is(err, agentdom.ErrOnBusyInvalid):
		return http.StatusBadRequest, apierr.CodeAgentOnBusyInvalid
	case errors.Is(err, agentdom.ErrCLIProviderInvalid):
		return http.StatusBadRequest, apierr.CodeAgentCLIProviderInvalid
	case errors.Is(err, agentdom.ErrCLIAuthModeInvalid):
		return http.StatusBadRequest, apierr.CodeAgentCLIAuthModeInvalid
	case errors.Is(err, agentdom.ErrCLIProviderNoAPIKeyAuth):
		return http.StatusBadRequest, apierr.CodeAgentCLIProviderNoAPIKeyAuth
	case errors.Is(err, agentdom.ErrDefaultEnvironmentRequiredForCLIProvider):
		return http.StatusBadRequest, apierr.CodeAgentDefaultEnvironmentRequiredForCLIProvider
	case errors.Is(err, agentdom.ErrCLIProviderNotSupportedForGlobalAgents):
		return http.StatusBadRequest, apierr.CodeAgentCLIProviderNotSupportedForGlobalAgents
	case errors.Is(err, agentdom.ErrAgentNotProviderCLI):
		return http.StatusBadRequest, apierr.CodeAgentNotProviderCLI
	// --- Git integration errors ---------------------------------------------
	case errors.Is(err, gitdom.ErrNotFound):
		return http.StatusNotFound, apierr.CodeGitNotFound
	case errors.Is(err, gitdom.ErrAlreadyLinked):
		return http.StatusConflict, apierr.CodeGitAlreadyLinked
	case errors.Is(err, gitdom.ErrDescriptionTooLong):
		return http.StatusBadRequest, apierr.CodeGitDescriptionTooLong
	case errors.Is(err, gitdom.ErrIdentityExists):
		return http.StatusConflict, apierr.CodeGitIdentityExists
	case errors.Is(err, gitdom.ErrIdentityRequired):
		return http.StatusConflict, apierr.CodeGitIdentityRequired
	case errors.Is(err, gitdom.ErrSetupExpired):
		return http.StatusBadRequest, apierr.CodeGitSetupInvalid
	case errors.Is(err, gitdom.ErrPublicURLRequired):
		return http.StatusUnprocessableEntity, apierr.CodeGitPublicURLRequired
	case errors.Is(err, gitdom.ErrInvalidReturnURL):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, gitdom.ErrNoIdentity):
		return http.StatusConflict, apierr.CodeGitNoIdentity
	case errors.Is(err, gitdom.ErrAccessNotGranted):
		return http.StatusConflict, apierr.CodeGitAccessNotGranted
	case errors.Is(err, gitdom.ErrNotVisible):
		return http.StatusConflict, apierr.CodeGitRepositoryNotVisible
	case errors.Is(err, gitdom.ErrProviderUnavailable):
		return http.StatusServiceUnavailable, apierr.CodeGitProviderUnavailable
	case errors.Is(err, gitdom.ErrInvalidSignature):
		return http.StatusUnauthorized, apierr.CodeUnauthenticated
	case errors.Is(err, gitdom.ErrInvalidInput), errors.Is(err, gitdom.ErrUnsupported):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, gitdom.ErrRateLimited):
		return http.StatusTooManyRequests, apierr.CodeTooManyRequests
	// --- Environment errors -------------------------------------------------
	case errors.Is(err, environmentdom.ErrEnvironmentNotFound):
		return http.StatusNotFound, apierr.CodeEnvironmentNotFound
	case errors.Is(err, environmentdom.ErrEnvironmentSlugTaken):
		return http.StatusConflict, apierr.CodeEnvironmentSlugTaken
	case errors.Is(err, environmentdom.ErrEnvironmentNameInvalid):
		return http.StatusBadRequest, apierr.CodeEnvironmentNameInvalid
	case errors.Is(err, environmentdom.ErrEnvironmentNotRunning):
		return http.StatusConflict, apierr.CodeEnvironmentNotRunning
	case errors.Is(err, environmentdom.ErrEnvironmentBusy):
		return http.StatusConflict, apierr.CodeEnvironmentBusy
	case errors.Is(err, environmentdom.ErrEnvironmentCPULimitInvalid):
		return http.StatusBadRequest, apierr.CodeEnvironmentCPULimitInvalid
	case errors.Is(err, environmentdom.ErrEnvironmentMemoryLimitInvalid):
		return http.StatusBadRequest, apierr.CodeEnvironmentMemoryLimitInvalid
	case errors.Is(err, environmentdom.ErrEnvironmentResourceLimitExceeded):
		return http.StatusBadRequest, apierr.CodeEnvironmentResourceLimitExceeded
	case errors.Is(err, environmentdom.ErrEnvironmentImageNotAllowed):
		return http.StatusBadRequest, apierr.CodeEnvironmentImageNotAllowed
	case errors.Is(err, environmentdom.ErrFolderNotFound):
		return http.StatusNotFound, apierr.CodeEnvironmentFolderNotFound
	case errors.Is(err, environmentdom.ErrFolderPathTaken):
		return http.StatusConflict, apierr.CodeEnvironmentFolderPathTaken
	case errors.Is(err, environmentdom.ErrFolderPathInvalid):
		return http.StatusBadRequest, apierr.CodeEnvironmentFolderPathInvalid
	case errors.Is(err, environmentdom.ErrSSHKeyNotFound):
		return http.StatusNotFound, apierr.CodeEnvironmentSSHKeyNotFound
	case errors.Is(err, environmentdom.ErrSSHKeyInvalid):
		return http.StatusBadRequest, apierr.CodeEnvironmentSSHKeyInvalid
	case errors.Is(err, environmentdom.ErrSSHKeyFingerprintTaken):
		return http.StatusConflict, apierr.CodeEnvironmentSSHKeyFingerprintTaken
	case errors.Is(err, environmentdom.ErrPortForwardNotFound):
		return http.StatusNotFound, apierr.CodeEnvironmentPortForwardNotFound
	case errors.Is(err, environmentdom.ErrPortForwardContainerPortInvalid):
		return http.StatusBadRequest, apierr.CodeEnvironmentPortForwardContainerPortInvalid
	case errors.Is(err, environmentdom.ErrPortForwardContainerPortTaken):
		return http.StatusConflict, apierr.CodeEnvironmentPortForwardContainerPortTaken
	// --- Automation errors -----------------------------------------------------
	case errors.Is(err, automationdom.ErrNotFound):
		return http.StatusNotFound, apierr.CodeAutomationNotFound
	case errors.Is(err, automationdom.ErrNameInvalid):
		return http.StatusBadRequest, apierr.CodeAutomationNameInvalid
	case errors.Is(err, automationdom.ErrNodeNotFound):
		return http.StatusNotFound, apierr.CodeAutomationNodeNotFound
	case errors.Is(err, automationdom.ErrNodeInvalidKind):
		return http.StatusBadRequest, apierr.CodeAutomationNodeInvalidKind
	case errors.Is(err, automationdom.ErrNodeInvalidType):
		return http.StatusBadRequest, apierr.CodeAutomationNodeInvalidType
	case errors.Is(err, automationdom.ErrNodeConfigInvalid):
		return http.StatusBadRequest, apierr.CodeAutomationNodeConfigInvalid
	case errors.Is(err, automationdom.ErrNodeCrossProject):
		return http.StatusBadRequest, apierr.CodeAutomationNodeCrossProject
	case errors.Is(err, automationdom.ErrEdgeNotFound):
		return http.StatusNotFound, apierr.CodeAutomationEdgeNotFound
	case errors.Is(err, automationdom.ErrRunNotFound):
		return http.StatusNotFound, apierr.CodeAutomationRunNotFound
	case errors.Is(err, automationdom.ErrEdgeSelfLoop):
		return http.StatusBadRequest, apierr.CodeAutomationEdgeSelfLoop
	case errors.Is(err, automationdom.ErrEdgeCrossAutomation):
		return http.StatusBadRequest, apierr.CodeAutomationEdgeCrossAutomation
	case errors.Is(err, automationdom.ErrEdgeCycle):
		return http.StatusBadRequest, apierr.CodeAutomationEdgeCycle
	case errors.Is(err, automationdom.ErrEdgeIntoTrigger):
		return http.StatusBadRequest, apierr.CodeAutomationEdgeIntoTrigger
	case errors.Is(err, automationdom.ErrEdgeDuplicate):
		return http.StatusConflict, apierr.CodeAutomationEdgeDuplicate
	case errors.Is(err, automationdom.ErrEdgeRequiresTargetTask):
		return http.StatusBadRequest, apierr.CodeAutomationEdgeRequiresTargetTask
	case errors.Is(err, automationdom.ErrEdgeHandleRequired):
		return http.StatusBadRequest, apierr.CodeAutomationEdgeHandleRequired
	case errors.Is(err, automationdom.ErrEdgeHandleNotAllowed):
		return http.StatusBadRequest, apierr.CodeAutomationEdgeHandleNotAllowed
	case errors.Is(err, automationdom.ErrActivateNoTrigger):
		return http.StatusBadRequest, apierr.CodeAutomationActivateNoTrigger
	case errors.Is(err, automationdom.ErrActivateNoAction):
		return http.StatusBadRequest, apierr.CodeAutomationActivateNoAction
	case errors.Is(err, automationdom.ErrWebhookTokenInvalid):
		return http.StatusUnauthorized, apierr.CodeAutomationWebhookTokenInvalid
	case errors.Is(err, automationdom.ErrUpdateTaskSelfParent):
		return http.StatusBadRequest, apierr.CodeAutomationUpdateTaskSelfParent
	case errors.Is(err, annotationdom.ErrAnnotationNotFound):
		return http.StatusNotFound, apierr.CodeAnnotationNotFound
	case errors.Is(err, annotationdom.ErrAnnotationBodyEmpty),
		errors.Is(err, annotationdom.ErrCommentBodyEmpty):
		return http.StatusBadRequest, apierr.CodeAnnotationBodyEmpty
	case errors.Is(err, annotationdom.ErrAnnotationAlreadyHasTask):
		return http.StatusConflict, apierr.CodeAnnotationAlreadyHasTask
	case errors.Is(err, annotationdom.ErrAnnotationTaskCreationInProgress):
		return http.StatusConflict, apierr.CodeAnnotationTaskCreationInProgress
	case errors.Is(err, annotationdom.ErrAnnotationScreenshotNotUploaded):
		return http.StatusNotFound, apierr.CodeAnnotationScreenshotNotUploaded
	case errors.Is(err, annotationdom.ErrAnnotationScreenshotMismatch):
		return http.StatusNotFound, apierr.CodeAnnotationScreenshotMismatch
	case errors.Is(err, annotationdom.ErrPortForwardNotFound):
		return http.StatusNotFound, apierr.CodePortForwardNotFound
	default:
		return http.StatusInternalServerError, apierr.CodeInternalError
	}
}

// httpStatusForCode maps an apierr.Code to its conventional HTTP status code.
func httpStatusForCode(code apierr.Code) int {
	switch code {
	case apierr.CodeInvalidCredentials,
		apierr.CodeMissingToken,
		apierr.CodeTokenInvalid,
		apierr.CodeUnauthenticated:
		return http.StatusUnauthorized
	case apierr.CodeUserNotFound, apierr.CodeSSOProviderNotFound, apierr.CodeServiceAccountNotFound:
		return http.StatusNotFound
	case apierr.CodeSSOProviderSlugTaken:
		return http.StatusConflict
	case apierr.CodeSSOProviderInvalid, apierr.CodeSSODiscoveryFailed:
		return http.StatusBadRequest
	case apierr.CodeUsernameTaken,
		apierr.CodeEmailTaken,
		apierr.CodeAgentConversationBusy,
		apierr.CodeAgentParallelismLimitReached,
		apierr.CodeAgentEnvironmentFolderBusy:
		return http.StatusConflict
	case apierr.CodeForbidden:
		return http.StatusForbidden
	case apierr.CodeUnsupportedMediaType:
		return http.StatusUnsupportedMediaType
	case apierr.CodeRoleNotFound:
		return http.StatusNotFound
	case apierr.CodeRoleNameTaken, apierr.CodeRoleIsSystem, apierr.CodeRoleIsDefault, apierr.CodeRoleLastAdmin,
		apierr.CodeRoleUsedByProjectGroup,
		apierr.CodeRoleNoDefault:
		return http.StatusConflict
	case apierr.CodeRoleNameInvalid, apierr.CodeRoleRequired:
		return http.StatusBadRequest
	case apierr.CodeRolePolicyInvalid, apierr.CodeRoleNotAttachable:
		return http.StatusUnprocessableEntity
	case apierr.CodeProjectNotFound:
		return http.StatusNotFound
	case apierr.CodeProjectNameTaken, apierr.CodeProjectPrefixTaken:
		return http.StatusConflict
	case apierr.CodeProjectNameInvalid,
		apierr.CodeProjectPrefixInvalid,
		apierr.CodeProjectSettingsInvalid:
		return http.StatusBadRequest
	case apierr.CodeProjectMemberNotFound:
		return http.StatusNotFound
	case apierr.CodeProjectMemberAlreadyAdded,
		apierr.CodeProjectMemberFromGroup,
		apierr.CodeProjectGroupHasMembers,
		apierr.CodeProjectAgentNotInvitable:
		return http.StatusConflict
	case apierr.CodeProjectMembershipRequired:
		return http.StatusForbidden
	case apierr.CodeInitiativeNotFound:
		return http.StatusNotFound
	case apierr.CodeInitiativeTitleInvalid,
		apierr.CodeInitiativeStatusInvalid,
		apierr.CodeInitiativeDatesInvalid:
		return http.StatusBadRequest
	case apierr.CodeProjectGroupNotFound:
		return http.StatusNotFound
	case apierr.CodeProjectGroupNameInvalid:
		return http.StatusBadRequest
	case apierr.CodeTaskNotFound,
		apierr.CodeTaskTypeNotFound,
		apierr.CodeTaskStatusNotFound,
		apierr.CodeSprintNotFound,
		apierr.CodeTaskLinkNotFound,
		apierr.CodeViewNotFound,
		apierr.CodeCustomFieldNotFound,
		apierr.CodeFileNotFound,
		apierr.CodeAttachmentNotFound:
		return http.StatusNotFound
	case apierr.CodeUploadNotPending,
		apierr.CodeAttachmentInvalid,
		apierr.CodeMultipartUploadIDRequired,
		apierr.CodeNotMultipartUpload,
		apierr.CodeUploadIDMismatch,
		apierr.CodeMultipartPartsEmpty,
		apierr.CodeTaskTitleInvalid,
		apierr.CodeEpicCannotHaveParent,
		apierr.CodeTaskCannotBeOwnParent,
		apierr.CodeTaskParentCycleDetected,
		apierr.CodeTaskParentNotInProject,
		apierr.CodeTaskLinkSelf,
		apierr.CodeTaskLinkCrossProject,
		apierr.CodeTaskTypeNameInvalid,
		apierr.CodeTaskStatusNameInvalid,
		apierr.CodeTaskStatusCategoryInvalid,
		apierr.CodeTaskStatusReorderInvalid,
		apierr.CodeSprintNameInvalid,
		apierr.CodeSprintStatusInvalid,
		apierr.CodeViewNameInvalid,
		apierr.CodeViewTypeInvalid,
		apierr.CodeViewReorderInvalid,
		apierr.CodeViewPluginConfigRequired,
		apierr.CodeCustomFieldKeyInvalid,
		apierr.CodeCustomFieldTypeInvalid,
		apierr.CodeCustomFieldNameInvalid,
		apierr.CodeActivityNotAComment,
		apierr.CodeCommentContentInvalid,
		apierr.CodeCommentActorUnidentified:
		return http.StatusBadRequest
	case apierr.CodeActivityNotFound:
		return http.StatusNotFound
	case apierr.CodeActivityForbidden:
		return http.StatusForbidden
	case apierr.CodeViewIsLastView,
		apierr.CodeSprintAlreadyComplete,
		apierr.CodeTaskLinkDuplicate,
		apierr.CodeTaskLinkCycle,
		apierr.CodeTaskBlockedByOpenTasks,
		apierr.CodeCustomFieldKeyTaken,
		apierr.CodeTaskTypeNameReserved,
		apierr.CodeTaskStatusInUseByAutomation:
		return http.StatusConflict
	case apierr.CodeTaskTypeIsSystem:
		return http.StatusForbidden
	case apierr.CodeDocNotFound,
		apierr.CodeDocFolderNotFound,
		apierr.CodeDocSnapshotNotFound,
		apierr.CodeDocActivityNotFound:
		return http.StatusNotFound
	case apierr.CodeDocTitleInvalid,
		apierr.CodeDocNoteInvalid,
		apierr.CodeDocFolderNameInvalid,
		apierr.CodeDocFolderNotInProject,
		apierr.CodeDocFolderSelfParent,
		apierr.CodeDocFolderCycle,
		apierr.CodeDocActivityNotAComment,
		apierr.CodeDocCommentContentInvalid,
		apierr.CodeDocCommentActorUnidentified:
		return http.StatusBadRequest
	case apierr.CodeDocActivityForbidden:
		return http.StatusForbidden
	case apierr.CodeNotificationNotFound:
		return http.StatusNotFound
	case apierr.CodeGitHubIntegrationNotFound,
		apierr.CodeGitHubRepositoryNotFound,
		apierr.CodeGitHubPRNotFound,
		apierr.CodeGitHubPRLinkNotFound:
		return http.StatusNotFound
	case apierr.CodeGitHubPRAlreadyLinked,
		apierr.CodeGitHubBranchAlreadyLinked:
		return http.StatusConflict
	case apierr.CodeGitHubInvalidToken:
		return http.StatusUnprocessableEntity
	case apierr.CodeGitHubWebhookURLRequired:
		return http.StatusInternalServerError
	case apierr.CodeGitHubRepoNotAccessible:
		return http.StatusNotFound
	case apierr.CodeGitHubRepoAlreadyLinked:
		return http.StatusConflict
	case apierr.CodeGitHubWebhookCreationFailed:
		return http.StatusBadRequest
	case apierr.CodeGitHubWebhookURLNotPublic:
		return http.StatusUnprocessableEntity
	case apierr.CodeGitHubTokenInsufficientPermissions:
		return http.StatusForbidden
	case apierr.CodeAPIKeyNotFound:
		return http.StatusNotFound
	case apierr.CodeAPIKeyRevoked, apierr.CodeAPIKeyExpired:
		return http.StatusUnauthorized
	case apierr.CodeAPIKeyNameInvalid, apierr.CodeAPIKeyNameTooLong:
		return http.StatusBadRequest
	case apierr.CodePluginNotFound, apierr.CodePluginOutboundHostNotFound:
		return http.StatusNotFound
	case apierr.CodePluginNameTaken,
		apierr.CodePluginPermissionApprovalRequired,
		apierr.CodePluginAlreadyUpToDate,
		apierr.CodePluginDowngradeNotAllowed,
		apierr.CodePluginIncompatibleHostVersion:
		return http.StatusConflict
	case apierr.CodePayloadTooLarge:
		return http.StatusRequestEntityTooLarge
	case apierr.CodeAgentNotFound,
		apierr.CodeAgentTypeNotFound,
		apierr.CodeAgentMCPServerNotFound,
		apierr.CodeAgentSkillNotFound,
		apierr.CodeAgentHookNotFound,
		apierr.CodeAgentConversationNotFound,
		apierr.CodeAgentChatSessionNotFound,
		apierr.CodeAgentEnvVarNotFound:
		return http.StatusNotFound
	case apierr.CodeAgentProjectNotAllowed:
		return http.StatusForbidden
	case apierr.CodeAgentHandleTaken,
		apierr.CodeAgentConversationNotRunning,
		apierr.CodeAgentConversationAlreadyStopped,
		apierr.CodeAgentEnvVarKeyTaken:
		return http.StatusConflict
	case apierr.CodeAgentHandleInvalid,
		apierr.CodeAgentNameInvalid,
		apierr.CodeAgentTypeInvalid,
		apierr.CodeAgentACPProviderInvalid,
		apierr.CodeAgentACPCommandRequired,
		apierr.CodeAgentACPModelInvalid,
		apierr.CodeAgentFieldNotSupportedForType,
		apierr.CodeAgentEnvVarKeyInvalid,
		apierr.CodeAgentEnvVarKeyReserved,
		apierr.CodeAgentSkillNameReserved,
		apierr.CodeAgentSkillNameInvalid,
		apierr.CodeAgentNotSupportedForACPAgent,
		apierr.CodeAgentHookCommandRequired,
		apierr.CodeAgentHookEventInvalid,
		apierr.CodeAgentHookTimeoutInvalid,
		apierr.CodeAgentHookOnErrorInvalid,
		apierr.CodeAgentHookPositionInvalid,
		apierr.CodeAgentHookBlockingInvalid,
		apierr.CodeAgentHookNotSupportedForAgentType,
		apierr.CodeAgentConversationInvalidCursor,
		apierr.CodeAgentDefaultEnvironmentInvalid,
		apierr.CodeAgentDefaultFolderInvalid,
		apierr.CodeAgentParallelismLimitUnsupported,
		apierr.CodeAgentOnBusyInvalid,
		apierr.CodeAgentCLIProviderInvalid,
		apierr.CodeAgentCLIAuthModeInvalid,
		apierr.CodeAgentCLIProviderNoAPIKeyAuth,
		apierr.CodeAgentDefaultEnvironmentRequiredForCLIProvider,
		apierr.CodeAgentCLIProviderNotSupportedForGlobalAgents,
		apierr.CodeAgentNotProviderCLI:
		return http.StatusBadRequest
	case apierr.CodeProjectExportNotFound:
		return http.StatusNotFound
	case apierr.CodeProjectExportInProgress,
		apierr.CodeProjectExportNotReady:
		return http.StatusConflict
	case apierr.CodeProjectExportExpired:
		return http.StatusGone
	case apierr.CodeProjectImportNotFound:
		return http.StatusNotFound
	case apierr.CodeProjectImportNotRetryable:
		return http.StatusConflict
	case apierr.CodeProjectImportUnavailable:
		return http.StatusServiceUnavailable
	case apierr.CodeImportSourceInvalid, apierr.CodeImportSourceUnauthorized, apierr.CodeImportSourceNotFound:
		// Not 401/404: the caller is signed in and the route exists; it is
		// the source that refused.
		return http.StatusUnprocessableEntity
	case apierr.CodeImportSourceUnavailable:
		return http.StatusBadGateway
	case apierr.CodeGitNotFound:
		return http.StatusNotFound
	case apierr.CodeGitAlreadyLinked, apierr.CodeGitNoIdentity, apierr.CodeGitIdentityExists, apierr.CodeGitAccessNotGranted, apierr.CodeGitRepositoryNotVisible:
		return http.StatusConflict
	case apierr.CodeGitSetupInvalid:
		return http.StatusBadRequest
	case apierr.CodeGitPublicURLRequired:
		return http.StatusUnprocessableEntity
	case apierr.CodeGitProviderUnavailable:
		return http.StatusServiceUnavailable
	case apierr.CodeGitProviderRejected:
		return http.StatusUnprocessableEntity
	case apierr.CodeEnvironmentNotFound,
		apierr.CodeEnvironmentFolderNotFound,
		apierr.CodeEnvironmentSSHKeyNotFound,
		apierr.CodeEnvironmentPortForwardNotFound:
		return http.StatusNotFound
	case apierr.CodeEnvironmentSlugTaken,
		apierr.CodeEnvironmentBusy,
		apierr.CodeEnvironmentNotRunning,
		apierr.CodeEnvironmentFolderPathTaken,
		apierr.CodeEnvironmentSSHKeyFingerprintTaken,
		apierr.CodeEnvironmentPortForwardContainerPortTaken:
		return http.StatusConflict
	case apierr.CodeEnvironmentNameInvalid,
		apierr.CodeEnvironmentFolderPathInvalid,
		apierr.CodeEnvironmentSSHKeyInvalid,
		apierr.CodeEnvironmentPortForwardContainerPortInvalid,
		apierr.CodeEnvironmentCPULimitInvalid,
		apierr.CodeEnvironmentMemoryLimitInvalid,
		apierr.CodeEnvironmentResourceLimitExceeded,
		apierr.CodeEnvironmentImageNotAllowed:
		return http.StatusBadRequest
	case apierr.CodeAutomationNotFound,
		apierr.CodeAutomationNodeNotFound,
		apierr.CodeAutomationEdgeNotFound:
		return http.StatusNotFound
	case apierr.CodeAutomationEdgeDuplicate:
		return http.StatusConflict
	case apierr.CodeAutomationNameInvalid,
		apierr.CodeAutomationNodeInvalidKind,
		apierr.CodeAutomationNodeInvalidType,
		apierr.CodeAutomationNodeConfigInvalid,
		apierr.CodeAutomationNodeCrossProject,
		apierr.CodeAutomationEdgeSelfLoop,
		apierr.CodeAutomationEdgeCrossAutomation,
		apierr.CodeAutomationEdgeCycle,
		apierr.CodeAutomationEdgeIntoTrigger,
		apierr.CodeAutomationEdgeHandleRequired,
		apierr.CodeAutomationEdgeHandleNotAllowed,
		apierr.CodeAutomationActivateNoTrigger,
		apierr.CodeAutomationActivateNoAction:
		return http.StatusBadRequest
	case apierr.CodeAnnotationNotFound,
		apierr.CodeAnnotationScreenshotNotUploaded,
		apierr.CodeAnnotationScreenshotMismatch,
		apierr.CodePortForwardNotFound:
		return http.StatusNotFound
	case apierr.CodeAnnotationBodyEmpty:
		return http.StatusBadRequest
	case apierr.CodeAnnotationAlreadyHasTask:
		return http.StatusConflict
	case apierr.CodeBadRequest:
		return http.StatusBadRequest
	case apierr.CodeTooManyRequests:
		return http.StatusTooManyRequests
	case apierr.CodePasswordChangeRequired:
		return http.StatusForbidden
	case apierr.CodeInvalidCurrentPassword:
		return http.StatusUnprocessableEntity
	case apierr.CodeInternalError:
		return http.StatusInternalServerError
	default:
		return http.StatusInternalServerError
	}
}
