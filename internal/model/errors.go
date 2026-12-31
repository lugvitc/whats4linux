package model

import "errors"

// Sentinel errors returned by capability implementations (backend and fake).
// Implementations wrap them with detail; callers test with errors.Is.
var (
	ErrUnsupported = errors.New("not supported")     // backend/protocol cannot do it
	ErrNotAllowed  = errors.New("not allowed")       // e.g. revoke someone else's message, non-admin action
	ErrExpired     = errors.New("time limit passed") // e.g. revoke window, expired media
	ErrNotFound    = errors.New("not found")         // unknown chat/message/contact
	ErrInvalid     = errors.New("invalid input")     // validation failures (wrap with detail)
	// ErrClosed means the backend or session was closed. Retrying will not
	// help in this run.
	ErrClosed = errors.New("closed")
	// ErrSessionEnded means the account session ended (logout). Retrying
	// will not help until a new session exists.
	ErrSessionEnded = errors.New("session ended")
)
