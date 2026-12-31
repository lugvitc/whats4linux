package model

import "context"

// GroupNamer is an optional backend capability: the display name of a
// group JID (including a group linked to a community we have not joined),
// or "" when no clean display name is known. It reads local data and may
// use the network and disk, so it may block; never call it on the GTK main
// thread. Errors are non-fatal for callers: a mention simply keeps its
// fallback when no name is returned.
type GroupNamer interface {
	GroupName(ctx context.Context, jid string) (string, error)
}
