// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"testing"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// composerState is what the composer area shows: the blocked bar, the
// send lock's line, whether the input row is shown and whether it is
// locked.
type composerState struct {
	bar, lockText string
	unblock       bool
	row, locked   bool
}

func composerStateOf(u *ui) composerState {
	var st composerState
	if b := bannerOf(u); b != nil && b.root.Visible() {
		st.bar, st.unblock = b.label.Text(), b.unblock.Visible()
	}
	if l := sendLockOf(u.c.host()); l != nil && l.label.Visible() {
		st.lockText = l.label.Text()
	}
	st.row = u.chatView.input.row.Visible()
	st.locked = u.c.host().composerLocked()
	return st
}

func stepComposer(name string, want composerState) uiStep {
	return uiStep{name, func(u *ui) bool { return composerStateOf(u) == want }}
}

// M5 integration (controller decision): a blocked contact gets ONE bar in
// place of the composer ("You blocked this contact." + Unblock), never the
// send lock's line as well; unblocking brings the composer back live and
// blocking again replaces it again. Left and admins-only groups keep the
// send lock's line with the input row shown but disabled, and no bar.
func TestBlockedBarReplacesComposer(t *testing.T) {
	setupChatInfo(t)
	registerSendLock()
	fb := newM5(t)
	ctx := context.Background()
	blocked := composerState{bar: bannerBlocked, unblock: true, row: false, locked: true}
	free := composerState{row: true}
	runUISteps(t, fb, Options{}, steps(
		patient(stepLoaded, 3),
		stepOpenSlow(fake.M5BlockedID),
		patient(stepComposer("blocked: one bar", blocked), 2),
		uiStep{"unblock from the bar", func(u *ui) bool {
			bannerOf(u).unblock.Emit("clicked")
			d := confirmOf(u)
			if d == nil || d.confirm == nil {
				return false
			}
			d.confirm.Emit("clicked")
			return true
		}},
		patient(stepComposer("unblocked: composer back", free), 2),
		uiStep{"type and send works again", func(u *ui) bool {
			return u.chatView.input.row.Sensitive() && u.chatView.input.row.Visible()
		}},
		uiStep{"block again on the phone", func(u *ui) bool {
			go fb.SetBlocked(ctx, fake.M5BlockedID, true)
			return true
		}},
		patient(stepComposer("blocked again: bar back", blocked), 2),
		stepOpenSlow(fake.M5ContactID),
		patient(stepComposer("other contact: composer", free), 2),
		stepOpenSlow(fake.M5GroupID),
		patient(stepComposer("member: composer", free), 2),
		uiStep{"admins only", func(u *ui) bool {
			dispatchEvent(extensions, u.c.Host(), model.Event{Type: model.EventGroupUpdate, ChatID: fake.M5GroupID,
				Group: &model.GroupInfo{JID: fake.M5GroupID, SelfIsMember: true, Announce: true}})
			return true
		}},
		stepComposer("admins only: send lock line", composerState{lockText: sendLockText(lockAdminsOnly), row: true, locked: true}),
		uiStep{"leave on the phone", func(u *ui) bool {
			go fb.LeaveGroup(ctx, fake.M5GroupID)
			return true
		}},
		patient(stepComposer("left: send lock line, no bar", composerState{lockText: sendLockText(lockLeft), row: true, locked: true}), 2),
		stepOpenSlow(fake.M5BlockedID),
		patient(stepComposer("back to the blocked contact", blocked), 2),
		stepOpenSlow(fake.M5ContactID),
		patient(stepComposer("row shown again after the blocked contact", free), 2),
	)...)
}
