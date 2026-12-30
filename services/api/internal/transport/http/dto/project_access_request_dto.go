package dto

import (
	"time"

	"github.com/google/uuid"
)

// CreateProjectAccessRequest is the body of POST /projects/:projectId/access-requests.
type CreateProjectAccessRequest struct {
	Message string `json:"message"`
}

// ProjectAccessRequestResponse is one pending request to be let into a project.
type ProjectAccessRequestResponse struct {
	UserID         uuid.UUID `json:"user_id"`
	Username       string    `json:"username"`
	FullName       string    `json:"full_name"`
	AvatarThumbURL *string   `json:"avatar_thumb_url,omitempty"`
	Message        string    `json:"message"`
	CreatedAt      time.Time `json:"created_at"`
}

// ProjectAccessRequestsResponse lists a project's pending requests, oldest first.
type ProjectAccessRequestsResponse struct {
	Items []ProjectAccessRequestResponse `json:"items"`
}
