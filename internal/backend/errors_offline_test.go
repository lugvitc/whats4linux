package backend

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
)

func TestErrNotReadyIsOffline(t *testing.T) {
	if ErrNotReady.Error() != "backend: not ready" {
		t.Fatalf("text changed: %q", ErrNotReady.Error())
	}
	if !errors.Is(ErrNotReady, model.ErrOffline) {
		t.Fatal("ErrNotReady must match model.ErrOffline")
	}
	var err error = ErrNotReady
	if err != ErrNotReady || !errors.Is(err, ErrNotReady) {
		t.Fatal("ErrNotReady must stay comparable")
	}
	wrapped := fmt.Errorf("%w: pairing in progress", ErrNotReady)
	if !errors.Is(wrapped, ErrNotReady) || !errors.Is(wrapped, model.ErrOffline) {
		t.Fatalf("wrapped: %v", wrapped)
	}
	if ErrClosed.Error() != "backend: closed" {
		t.Fatalf("ErrClosed text changed: %q", ErrClosed.Error())
	}
	var closedErr error = ErrClosed
	if closedErr != ErrClosed || !errors.Is(closedErr, model.ErrClosed) || errors.Is(closedErr, model.ErrOffline) {
		t.Fatalf("ErrClosed must be comparable and match model.ErrClosed, not offline: %v", closedErr)
	}
	if errSessionEnded.Error() != "backend: not ready: session ended (logged out)" {
		t.Fatalf("errSessionEnded text changed: %q", errSessionEnded.Error())
	}
	if !errors.Is(errSessionEnded, ErrNotReady) || !errors.Is(errSessionEnded, model.ErrOffline) ||
		!errors.Is(errSessionEnded, model.ErrSessionEnded) ||
		errors.Is(errSessionEnded, ErrClosed) || errors.Is(errSessionEnded, model.ErrClosed) {
		t.Fatalf("ended session must match ErrNotReady/ErrOffline/ErrSessionEnded, not closed: %v", errSessionEnded)
	}
	for _, other := range []error{ErrClosed, model.ErrClosed, model.ErrSessionEnded, model.ErrInvalid, model.ErrNotFound, model.ErrUnsupported, errors.New("backend: not ready")} {
		if errors.Is(other, model.ErrOffline) {
			t.Errorf("%v must not match ErrOffline", other)
		}
		if errors.Is(ErrNotReady, other) {
			t.Errorf("ErrNotReady must not match %v", other)
		}
	}
}

func TestMarkOffline(t *testing.T) {
	if markOffline(nil) != nil {
		t.Fatal("nil stays nil")
	}
	offline := []error{
		whatsmeow.ErrNotConnected,
		whatsmeow.ErrNotLoggedIn,
		whatsmeow.ErrIQTimedOut,
		whatsmeow.ErrIQDisconnected,
		whatsmeow.ErrMessageTimedOut,
		context.DeadlineExceeded,
		fmt.Errorf("send: %w", whatsmeow.ErrNotConnected),
		fmt.Errorf("iq: %w", context.DeadlineExceeded),
	}
	for _, in := range offline {
		got := markOffline(in)
		if !errors.Is(got, model.ErrOffline) {
			t.Errorf("%v: not offline", in)
		}
		if !errors.Is(got, in) {
			t.Errorf("%v: cause lost", in)
		}
		if got.Error() != in.Error() {
			t.Errorf("text changed: %q -> %q", in.Error(), got.Error())
		}
		// Wrapping again keeps both matches.
		outer := fmt.Errorf("backend: op: %w", got)
		if !errors.Is(outer, model.ErrOffline) || !errors.Is(outer, in) {
			t.Errorf("%v: outer wrap lost a match", in)
		}
	}
	// Already offline: returned unchanged (no double wrap).
	for _, in := range []error{ErrNotReady, model.ErrOffline, fmt.Errorf("x: %w", ErrNotReady)} {
		if got := markOffline(in); got != in {
			t.Errorf("%v rewrapped", in)
		}
	}
	// Anything else is untouched.
	boom := errors.New("boom")
	for _, in := range []error{boom, context.Canceled, model.ErrInvalid, ErrClosed, whatsmeow.ErrServerReturnedError} {
		if got := markOffline(in); got != in || errors.Is(got, model.ErrOffline) {
			t.Errorf("%v marked offline", in)
		}
	}
}
