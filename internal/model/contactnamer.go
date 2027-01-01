package model

import "context"

// ContactNamer is an optional backend capability: the display name of a
// user JID (address book name, then push name) or of a group we have a chat
// of, or "" when only the number is known. The UI uses it to label mentions
// and typing members. It reads local data only but may block on disk; never
// call it on the GTK main thread.
type ContactNamer interface {
	ContactName(ctx context.Context, jid string) (string, error)
}
