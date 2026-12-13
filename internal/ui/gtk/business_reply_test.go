package gtkui

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestBusinessReplyError(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{model.ErrOffline, "You're offline"},
		{context.DeadlineExceeded, "You're offline"},
		{fmt.Errorf("x: %w", model.ErrNotFound), "This message is no longer available"},
		{fmt.Errorf("x: %w", model.ErrNotAllowed), "You can't reply to this message"},
		{fmt.Errorf("x: %w", model.ErrInvalid), "This button can't be used"},
		{errors.New("boom secret-id"), "Couldn't send your reply"},
	} {
		if got := businessReplyError(tc.err); got != tc.want {
			t.Errorf("businessReplyError(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}
