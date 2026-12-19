package plugin

import (
	"errors"
	"fmt"
	"testing"

	userdom "github.com/Paca-AI/api/internal/domain/user"
)

func TestPasswordSetTokenIssueError(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{userdom.ErrNotFound, "password_set_token_issue: user not found"},
		{fmt.Errorf("wrapped: %w", userdom.ErrNoPendingPasswordSet), "password_set_token_issue: account has no pending password set"},
		// Anything else may carry repository/driver detail and stays generic.
		{errors.New(`pq: insert into "password_set_tokens" failed`), "password_set_token_issue: failed to issue token"},
	} {
		if got := passwordSetTokenIssueError(tc.err); got != tc.want {
			t.Errorf("passwordSetTokenIssueError(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}
