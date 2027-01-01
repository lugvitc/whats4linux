package model

import "context"

// ContactIdentity is a user's locally known identity for sender labels:
// the saved address book name, the name the user set and their phone.
type ContactIdentity struct {
	Name, PushName, Phone string
}

// ContactIdentityService reads a contact's identity from local storage only
// (no network). Never call on the GTK main thread.
type ContactIdentityService interface {
	ContactIdentity(ctx context.Context, jid string) (ContactIdentity, error)
}
