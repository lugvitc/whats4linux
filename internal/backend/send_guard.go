package backend

import (
	"context"
	"fmt"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/types"
)

// Local send refusals (WhatsApp parity): official clients refuse locally
// to write to a contact we blocked or to a group we are no longer in. The
// UI locks the composer and hides the actions too, but its lookup runs
// off the main thread, so the backend checks again before anything is
// sent: sendAndStore (every new message: Send, SendText, SendTextWith,
// SendMedia, SendContact, SendContactCard, SendBusinessReply and each
// target of ForwardMessage), React, EditMessage and PinMessage. Send,
// SendMedia and SendBusinessReply check earlier too, before building or
// uploading anything.

// blockLoadTimeout bounds loading the blocklist before a write.
const blockLoadTimeout = 5 * time.Second

// writeRefused returns an error wrapping model.ErrNotAllowed when chat
// cannot take our messages: a direct chat (phone number or LID) with a
// user we blocked, or a group we know we left (groupLeft). Before the
// session's blocklist is loaded it is loaded first (a lookup already
// running is waited for), bounded by blockLoadTimeout; when that fails
// the write goes ahead and the server decides. Other chats pass.
func (b *Backend) writeRefused(ctx context.Context, client waClient, chat types.JID) error {
	s := b.cur()
	switch {
	case isDirect(chat):
		c := blocksOf(s)
		if !c.isLoaded() && client != nil {
			lctx, cancel := context.WithTimeout(ctx, blockLoadTimeout)
			_ = b.ensureBlocklist(lctx, c, client) // best effort: the server decides on failure
			cancel()
		}
		if !c.isLoaded() {
			return nil
		}
		_, forms := b.blockForms(chat)
		if _, blocked := c.has(forms); blocked {
			return fmt.Errorf("%w: the contact is blocked", model.ErrNotAllowed)
		}
	case chat.Server == types.GroupServer:
		if b.groupLeft(s, chat.ToNonAD().String()) {
			return fmt.Errorf("%w: not a member of the group", model.ErrNotAllowed)
		}
	}
	return nil
}

// groupLeft reports whether session s knows we are not in group id: a
// leave, removal or deletion was recorded (events, LeaveGroup,
// GroupDetails), or the last complete joined list (group sync) did not
// list it. A community's announcement group counts as joined while its
// community's row is stored, since the joined list may omit it, unless
// a leave was recorded for it. Before any sync nothing counts as left.
func (b *Backend) groupLeft(s *session, id string) bool {
	set := joinedOf(s)
	if member, ok := set.recorded(id); ok {
		return !member
	}
	if _, known := set.state(id); !known {
		return false
	}
	return !b.storedAnnouncement(id)
}

// storedAnnouncement reports whether group id is stored as the
// announcement group of a community whose row is stored too.
func (b *Backend) storedAnnouncement(id string) bool {
	c, err := b.st().Chat(id)
	if err != nil || !c.IsDefaultSub || c.ParentJID == "" {
		return false
	}
	_, err = b.st().Chat(c.ParentJID)
	return err == nil
}
