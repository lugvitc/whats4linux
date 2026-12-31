package backend

import (
	"context"
	"errors"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
)

// offlineSentinel is a sentinel error that also matches model.ErrOffline.
// It is used through a pointer, so `err == ErrNotReady` keeps working and
// two sentinels with the same text stay distinct.
type offlineSentinel struct{ msg string }

func (e *offlineSentinel) Error() string { return e.msg }

// Is makes errors.Is(err, model.ErrOffline) true.
func (e *offlineSentinel) Is(target error) bool { return target == model.ErrOffline }

// closedSentinel is ErrClosed: a pointer sentinel that also matches
// model.ErrClosed, while keeping `err == ErrClosed` working.
type closedSentinel struct{ msg string }

func (e *closedSentinel) Error() string        { return e.msg }
func (e *closedSentinel) Is(target error) bool { return target == model.ErrClosed }

// offlineError marks a transport error (whatsmeow's not-connected,
// not-logged-in or timeout errors) as model.ErrOffline while keeping its
// text and its own errors.Is matches.
type offlineError struct{ err error }

func (e *offlineError) Error() string   { return e.err.Error() }
func (e *offlineError) Unwrap() []error { return []error{e.err, model.ErrOffline} }

// markOffline returns err marked as model.ErrOffline when it means there
// is no usable connection right now: whatsmeow.ErrNotConnected,
// ErrNotLoggedIn, ErrIQTimedOut, ErrIQDisconnected, ErrMessageTimedOut or
// context.DeadlineExceeded (the server did not answer in time). Anything
// else — and an error that already matches — is returned unchanged; nil
// stays nil. The text is never changed.
func markOffline(err error) error {
	if err == nil || errors.Is(err, model.ErrOffline) {
		return err
	}
	for _, cause := range offlineCauses {
		if errors.Is(err, cause) {
			return &offlineError{err: err}
		}
	}
	return err
}

// offlineCauses are the errors markOffline marks.
var offlineCauses = []error{
	whatsmeow.ErrNotConnected,
	whatsmeow.ErrNotLoggedIn,
	whatsmeow.ErrIQTimedOut,
	whatsmeow.ErrIQDisconnected,
	whatsmeow.ErrMessageTimedOut,
	context.DeadlineExceeded,
}

// notAllowedError marks whatsmeow's refusal to send into a group where we
// may not send (ErrNoPermissionInGroup) as model.ErrNotAllowed while
// keeping its text and its own errors.Is matches.
type notAllowedError struct{ err error }

func (e *notAllowedError) Error() string   { return e.err.Error() }
func (e *notAllowedError) Unwrap() []error { return []error{e.err, model.ErrNotAllowed} }

// markNotAllowed returns err marked as model.ErrNotAllowed when it wraps
// whatsmeow.ErrNoPermissionInGroup. Anything else — and an error that
// already matches — is returned unchanged; nil stays nil.
func markNotAllowed(err error) error {
	if err == nil || errors.Is(err, model.ErrNotAllowed) || !errors.Is(err, whatsmeow.ErrNoPermissionInGroup) {
		return err
	}
	return &notAllowedError{err: err}
}
