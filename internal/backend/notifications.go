package backend

import (
	"errors"
	"fmt"
	"time"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/misc"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/settings"
	"github.com/lugvitc/whats4linux/shared/socket"
)

// notifyState is what notifyRule needs besides the message and its chat.
type notifyState struct {
	Live       bool      // a live message (history sync never notifies)
	Focused    bool      // the main window has focus
	ActiveChat string    // the chat open in the window ("" = none)
	Now        time.Time // for timed mutes
}

// notifyRule decides whether an incoming message is announced
// (EventNotify): the message is live, not our own (sent from another
// device), a kind worth announcing, in a chat that is not a channel or
// broadcast, not archived and not muted, and not already on screen (window
// focused with that chat open). The global switch is not part of the rule:
// it only hides the banner, which the UI decides from
// Settings.MessageNotifications, while the incoming sound follows
// Settings.IncomingSounds either way. Pure.
func notifyRule(m model.Message, c model.Chat, s notifyState) bool {
	switch {
	case !s.Live, m.FromMe, m.Kind.IsNotice():
		return false
	case m.Kind == model.KindPoll, m.Kind == model.KindUnsupported, m.Kind == model.KindDeleted, m.Deleted:
		return false
	case c.Kind == model.ChatNewsletter, c.Kind == model.ChatBroadcast:
		return false
	case c.Archived, chatMuted(c, s.Now):
		return false
	case s.Focused && s.ActiveChat != "" && s.ActiveChat == m.ChatID:
		return false
	}
	return true
}

// chatMuted reports whether c is muted at now: forever (zero MutedUntil)
// or until a time still in the future.
func chatMuted(c model.Chat, now time.Time) bool {
	return c.Muted && (c.MutedUntil.IsZero() || c.MutedUntil.After(now))
}

// notificationFor builds the notification of message m in chat c: the
// chat's name as title; in groups the body names the sender. With
// notification previews off (settings.ShowPreviews) the body is just
// "New message".
func notificationFor(m model.Message, c model.Chat) model.Notification {
	title := c.Name
	if title == "" {
		title = m.SenderName
	}
	if title == "" {
		title = i18n.T("New message")
	}
	if !settings.ShowPreviews() {
		// Previews off: nothing of the message (nor its sender) shows.
		return model.Notification{ChatID: m.ChatID, MessageID: m.ID, Title: title, Body: i18n.T("New message")}
	}
	body := previewText(m)
	if c.Kind != model.ChatDirect && m.SenderName != "" && m.SenderName != title {
		body = m.SenderName + ": " + body
	}
	return model.Notification{ChatID: m.ChatID, MessageID: m.ID, Title: title, Body: body}
}

// Systray socket protocol for the notifications toggle.
const (
	trayCmdShow                = "show"
	trayCmdHide                = "hide"
	trayCmdQuit                = "quit"
	trayCmdToggleNotifications = "toggle_notifications"
	trayCmdGetNotifState       = "get_notifications_state"
	trayNotifStateOn           = "notifications_state:on"
	trayNotifStateOff          = "notifications_state:off"
)

// notificationsStateMessage encodes the global switch for the systray.
func notificationsStateMessage() string {
	if settings.GetNotificationsEnabled() {
		return trayNotifStateOn
	}
	return trayNotifStateOff
}

// traySocket is the systray IPC endpoint (*socket.UnixSocket).
type traySocket interface {
	SetCommandHandler(handler socket.CommandHandler)
	Listen() error
	Serve() error
	SendCommand(cmd string) error
	Close() error
}

// ErrTrayStarted is returned by a second StartTray.
var ErrTrayStarted = errors.New("backend: tray already started")

// ErrTrayHelper is returned by StartTray when the tray helper process did
// not start (no tray icon; close-to-tray must not hide the window).
var ErrTrayHelper = errors.New("backend: tray helper did not start")

// StartTray opens the systray socket and launches the tray helper process.
// The socket is listening before the helper starts, so the helper's first
// connect cannot race it; a socket another running instance serves is an
// error and starts no helper. It can be called once; Close shuts the tray
// down.
// Performs process and socket I/O; never call it on the GTK main thread.
func (b *Backend) StartTray(env []string) error {
	b.lifecycleMu.Lock()
	defer b.lifecycleMu.Unlock()
	if b.isClosing() {
		return ErrClosed
	}
	if b.tray != nil {
		return ErrTrayStarted
	}
	newSocket, startHelper := b.newTraySocket, b.startSystray
	if newSocket == nil {
		newSocket = func() (traySocket, error) { return socket.NewUnixSocket() }
	}
	if startHelper == nil {
		startHelper = misc.StartSystray
	}
	us, err := newSocket()
	if err != nil {
		return fmt.Errorf("backend: tray socket: %w", err)
	}
	us.SetCommandHandler(b.trayCommandHandler)
	if err := us.Listen(); err != nil {
		_ = us.Close()
		return fmt.Errorf("backend: tray socket: %w", err)
	}
	b.tray = us
	go func() {
		if err := us.Serve(); err != nil {
			b.log.Warnf("tray socket: %v", err)
		}
	}()
	if err := startHelper(env); err != nil {
		// The socket stays (a second StartTray is ErrTrayStarted), but
		// without a helper there is no tray to bring the window back:
		// the UI must not hide the window to it.
		return fmt.Errorf("%w: %w", ErrTrayHelper, err)
	}
	return nil
}

// trayCommandHandler handles commands arriving from the systray helper.
func (b *Backend) trayCommandHandler(cmd string) bool {
	switch cmd {
	case trayCmdShow:
		b.windowCommand(model.WindowShow)
	case trayCmdHide:
		b.windowCommand(model.WindowHide)
	case trayCmdQuit:
		b.windowCommand(model.WindowQuit)
	case trayCmdToggleNotifications:
		// SetNotificationsEnabled pushes the new state to the tray itself.
		if err := b.SetNotificationsEnabled(!settings.GetNotificationsEnabled()); err != nil {
			b.log.Warnf("toggle notifications: %v", err)
		}
	case trayCmdGetNotifState:
		b.sendTray(notificationsStateMessage)
	case socket.CmdGetWindowState:
		b.sendTray(b.windowStateMessage)
	case socket.CmdGetTrayIcon:
		b.sendTray(b.trayIconMessage)
	default:
		return false
	}
	return true
}

// SetWindowHandler installs the handler for the tray's show, hide and quit
// commands (nil removes it). The handler runs on the tray socket goroutine:
// it must marshal any GTK work onto the main loop. Cheap; safe anywhere.
func (b *Backend) SetWindowHandler(h func(model.WindowCommand)) {
	if h == nil {
		b.window.Store(nil)
		return
	}
	b.window.Store(&h)
}

// windowCommand forwards a tray command to the UI; without a handler it is
// logged and dropped.
func (b *Backend) windowCommand(c model.WindowCommand) {
	if h := b.window.Load(); h != nil {
		(*h)(c)
		return
	}
	b.log.Debugf("tray window command %d: no UI handler", c)
}

// SetWindowVisible tells the tray whether the main window is visible, so its
// menu offers Open or Hide correctly.
// Performs socket I/O; never call it on the GTK main thread.
func (b *Backend) SetWindowVisible(visible bool) {
	if b.windowVisible.Swap(visible) != visible {
		b.sendTray(b.windowStateMessage)
	}
}

func (b *Backend) windowStateMessage() string {
	return socket.WindowStateMessage(b.windowVisible.Load())
}

// SetTrayIcon tells the tray which icon to show, one of trayicon.Styles.
// Performs socket I/O; never call it on the GTK main thread.
func (b *Backend) SetTrayIcon(style string) {
	if b.trayIcon.Swap(style) != style {
		b.sendTray(b.trayIconMessage)
	}
}

// trayIconMessage is "" until the UI has chosen an icon, which sends it.
func (b *Backend) trayIconMessage() string {
	if style, ok := b.trayIcon.Load().(string); ok {
		return socket.TrayIconMessage(style)
	}
	return ""
}

// sendTray sends a state to the tray, if one runs ("" = nothing to send). The
// state is read under the lock, so the last message sent is always the latest
// state.
func (b *Backend) sendTray(state func() string) {
	b.lifecycleMu.Lock()
	tray := b.tray
	b.lifecycleMu.Unlock()
	if tray == nil {
		return
	}
	b.trayStateMu.Lock()
	defer b.trayStateMu.Unlock()
	if msg := state(); msg != "" {
		_ = tray.SendCommand(msg) // best effort: a new helper asks
	}
}

// NotificationsEnabled reports the global desktop notification switch.
func (b *Backend) NotificationsEnabled() bool { return settings.GetNotificationsEnabled() }

// SetNotificationsEnabled flips the global notification switch, persists
// it (app_settings.json), publishes EventNotificationsToggled and keeps the
// systray checkbox in sync; EventSettingsChanged follows so an open
// Settings page shows the new state.
// Performs disk and socket I/O; never call it on the GTK main thread.
func (b *Backend) SetNotificationsEnabled(enabled bool) error {
	if err := settings.SetNotificationsEnabled(enabled); err != nil {
		return err
	}
	b.notificationsToggled(enabled)
	b.publishSettings(b.localSettings())
	return nil
}

// notificationsToggled announces a persisted switch change: the
// EventNotificationsToggled event and the systray checkbox.
func (b *Backend) notificationsToggled(enabled bool) {
	b.publish(model.Event{Type: model.EventNotificationsToggled, Enabled: enabled})
	b.sendTray(notificationsStateMessage)
}
