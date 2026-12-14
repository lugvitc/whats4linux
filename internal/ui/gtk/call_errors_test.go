package gtkui

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

// TestCallErrorToasts: offline is recognised by model.ErrOffline (or a
// deadline) only, never by error text.
func TestCallErrorToasts(t *testing.T) {
	offline := fmt.Errorf("place: %w", model.ErrOffline)
	place := []struct {
		err  error
		want string
	}{
		{fmt.Errorf("x: %w", model.ErrUnsupported), "Calls aren't available"},
		{offline, "You're offline"},
		{context.DeadlineExceeded, "You're offline"},
		{errors.New("websocket not connected"), "Couldn't start the call"},
		{errors.New("boom"), "Couldn't start the call"},
	}
	for _, c := range place {
		if got := callPlaceError(c.err); got != c.want {
			t.Errorf("place %v: %q, want %q", c.err, got, c.want)
		}
	}
	action := []struct {
		b    callButton
		err  error
		want string
	}{
		{callAnswer, model.ErrUnsupported, "Calls aren't available"},
		{callAnswer, offline, "You're offline"},
		{callReject, offline, "You're offline"},
		{callHangUp, offline, "You're offline"},
		{callAnswer, errors.New("not connected"), "Couldn't answer the call"},
		{callReject, errors.New("boom"), "Couldn't decline the call"},
		{callHangUp, errors.New("boom"), "Couldn't end the call"},
	}
	for _, c := range action {
		if got := callActionError(c.b, c.err); got != c.want {
			t.Errorf("action %v %v: %q, want %q", c.b, c.err, got, c.want)
		}
	}
}
