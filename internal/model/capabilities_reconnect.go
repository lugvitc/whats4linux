package model

import "context"

// Reconnector re-initializes the WhatsApp connection (React's Advanced
// "Re-initialize connection"): the current connection is dropped and
// dialled again. EventStatus follows (LoginConnecting, then LoginConnected
// or LoginDisconnected). Network I/O; never call on the GTK main thread.
type Reconnector interface {
	// Reconnect returns an error when the backend is closed or not logged
	// in (nothing to reconnect), and ctx.Err() when ctx ends first. Being
	// offline is not an error: the connection supervisor keeps retrying.
	Reconnect(ctx context.Context) error
}
