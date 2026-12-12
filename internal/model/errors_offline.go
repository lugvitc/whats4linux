package model

import "errors"

// ErrOffline means the operation needs a live WhatsApp connection and
// there is none right now: not logged in yet, disconnected, or the server
// did not answer in time. It is temporary — the same call can succeed
// once the connection is back. Implementations wrap it (the backend's
// ErrNotReady and its whatsmeow "not connected" / "not logged in" /
// timeout errors all match errors.Is(err, ErrOffline)); the UI tests with
// errors.Is and never by error text.
var ErrOffline = errors.New("offline")
