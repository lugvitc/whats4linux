package gtkui

// Session-level UI rules: the logout confirmation, which toasts may show
// around a logout, and window focus (the "seen" rule shared with the
// backend: a message is seen only with the window focused and its chat
// open).

import (
	"errors"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// Logout confirmation texts.
const (
	logoutConfirmTitle  = "Log out?"
	logoutConfirmDetail = "This removes " + appName + " from your linked devices and deletes its chats, messages and media on this computer."
	logoutConfirmCancel = "Cancel"
	logoutConfirmOK     = "Log out"
	logoutConfirmOKIdx  = 1
)

// Logout outcomes shown as toasts.
const (
	toastLogoutFailed       = "Couldn't log out"
	toastRestartNeeded      = "Logged out. Restart " + appName + " to log in again."
	toastDeviceUnlinkFailed = "Signed out on this device, but it could not be unlinked from the server. Remove it from Linked Devices in WhatsApp on your phone."
)

// logoutFailureToast is the toast for a failed Logout: a logout that wiped
// the account but could not open a fresh session did log out (the login
// page explains a restart is needed); a failed server unlink after the
// local wipe is a warning to revoke the device from the phone; anything
// else left it logged in.
func logoutFailureToast(err error) string {
	if errors.Is(err, model.ErrRestartNeeded) {
		return toastRestartNeeded
	}
	if errors.Is(err, model.ErrDeviceUnlinkFailed) {
		return toastDeviceUnlinkFailed
	}
	return toastLogoutFailed
}

// newLogoutDialog builds the confirmation asked before Log out.
func newLogoutDialog() *gtk.AlertDialog {
	d := newAlertDialog(i18n.T(logoutConfirmTitle))
	d.SetDetail(i18n.T(logoutConfirmDetail))
	d.SetButtons([]string{i18n.T(logoutConfirmCancel), i18n.T(logoutConfirmOK)})
	d.SetCancelButton(0)
	d.SetDefaultButton(0) // Enter does not log out by accident
	d.SetModal(true)
	return d
}

// confirmLogout asks before logging out (app.logout); only "Log out"
// proceeds. A logout already running is not asked about again. Main thread.
func (u *ui) confirmLogout() {
	if u.loggingOut.busy {
		return
	}
	ask := u.askLogout
	if ask == nil {
		ask = u.askLogoutDialog
	}
	ask(func(ok bool) {
		if ok {
			u.logout()
		}
	})
}

// askLogoutDialog shows the confirmation dialog and reports the choice.
// Main thread.
func (u *ui) askLogoutDialog(done func(ok bool)) {
	d := newLogoutDialog()
	d.Choose(u.ctx, &u.window.Window, func(res gio.AsyncResulter) {
		idx, err := d.ChooseFinish(res)
		done(err == nil && idx == logoutConfirmOKIdx)
	})
}

// chatToast shows a toast from a chat component (a send or chat-menu
// failure) unless it belongs to an account that is logging out or gone:
// such failures are expected (their operations were cancelled) and
// meaningless on the login page. Main thread.
func (u *ui) chatToast(text string) {
	if u.loggingOut.busy || u.pages == nil || u.pages.VisibleChildName() != PageMain {
		return
	}
	u.toast(text)
}

// focusChanged follows the window's focus. Unfocused, the open chat's new
// messages count as unread in the list (as in the backend); focused again
// with a chat open, that chat's notification is withdrawn (its messages
// are on screen; the count clears once their receipts flush). Main thread.
func (u *ui) focusChanged(active bool) {
	u.sidebar.setWindowFocused(active)
	if active {
		if id := u.chatView.ChatID(); id != "" {
			u.withdrawNotification(id)
		}
	}
}

// setWindowFocused records window focus for unread counting. Main thread.
func (s *Sidebar) setWindowFocused(focused bool) { s.list.unfocused = !focused }

// chatChanged updates the open chat's header from a changed chat
// (EventChatUpdate: a name learned or changed). Main thread.
func (v *ChatView) chatChanged(c *model.Chat) {
	if c == nil || c.ID == "" || c.ID != v.ChatID() || c.Name == "" || c.Name == v.name.Text() {
		return
	}
	v.name.SetText(c.Name)
	v.avatar.Update(c.ID, c.Name) // initials follow the name; the picture is reloaded
}

// followChannel keeps the view's own value of an open channel current from
// EventChatMuted and EventChatUpdate: Host.OpenChat answers with it, as the
// chat list has no channels. Main thread.
func (v *ChatView) followChannel(ev model.Event) {
	if id := eventChatID(ev); id == "" || id != v.ChatID() || !isChannelID(id) {
		return
	}
	chat := &v.ctl.chat
	switch c := ev.Chat; {
	case c != nil:
		chat.Muted, chat.MutedUntil = c.Muted, c.MutedUntil
		if strings.TrimSpace(c.Name) != "" {
			chat.Name = c.Name
		}
	case ev.Type == model.EventChatMuted:
		chat.Muted, chat.MutedUntil = ev.Muted, time.Time{}
	}
	if v.channel.bell != nil {
		v.channelMuteIcon(chat.Muted)
	}
}

// pictureChanged loads jid's picture again (EventPictureUpdate) in the open
// chat's header, the typing line and beside messages. Main thread.
func (v *ChatView) pictureChanged(jid string) {
	if jid == "" {
		return
	}
	if jid == v.ChatID() {
		v.avatar.Reload()
	}
	for _, a := range v.typingAvatars {
		if a.id == jid {
			a.Reload()
		}
	}
	for _, w := range v.items {
		w.pictureChanged(jid)
	}
}
