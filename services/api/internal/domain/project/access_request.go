package projectdom

import (
	"time"

	"github.com/google/uuid"
)

// MaxAccessRequestMessage is the longest message, in characters, that may come
// with an access request.
const MaxAccessRequestMessage = 500

// AccessRequest is a person's pending request to be let into a project.
type AccessRequest struct {
	AccountID      uuid.UUID `db:"account_id"`
	Username       string    `db:"username"`
	FullName       string    `db:"full_name"`
	AvatarThumbKey *string   `db:"avatar_thumb_key"`
	Message        string    `db:"message"`
	CreatedAt      time.Time `db:"created_at"`
}
