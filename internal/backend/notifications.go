package backend

import (
	"errors"
	"fmt"

	"github.com/lugvitc/whats4linux/internal/misc"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/settings"
	"github.com/lugvitc/whats4linux/shared/socket"
)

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
func notificationsStateMessage(enabled bool) string {
	if enabled {
		return trayNotifStateOn
	}
	return trayNotifStateOff
}

// traySocket is the systray IPC endpoint (*socket.UnixSocket).
type traySocket interface {
	SetCommandHandler(handler socket.CommandHandler)
	ListenAndServe() error
	SendCommand(cmd string) error
	Close() error
}

// ErrTrayStarted is returned by a second StartTray.
var ErrTrayStarted = errors.New("backend: tray already started")

// StartTray opens the systray socket and launches the tray helper process.
// It can be called once; Close shuts the tray down.
// Performs process and socket I/O; never call it on the GTK main thread.
func (b *Backend) StartTray() error {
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
	b.tray = us
	go func() {
		if err := us.ListenAndServe(); err != nil {
			b.log.Warnf("tray socket: %v", err)
		}
	}()
	if err := startHelper(); err != nil {
		b.log.Warnf("start systray: %v", err)
	}
	return nil
}

// trayCommandHandler handles commands arriving from the systray helper;
// replies keep the tray checkbox in sync.
func (b *Backend) trayCommandHandler(cmd string) (string, bool) {
	switch cmd {
	case trayCmdShow:
		b.windowCommand(model.WindowShow)
		return "", true
	case trayCmdHide:
		b.windowCommand(model.WindowHide)
		return "", true
	case trayCmdQuit:
		b.windowCommand(model.WindowQuit)
		return "", true
	case trayCmdToggleNotifications:
		// SetNotificationsEnabled pushes the new state to the tray itself.
		if err := b.SetNotificationsEnabled(!settings.GetNotificationsEnabled()); err != nil {
			b.log.Warnf("toggle notifications: %v", err)
		}
		return "", true
	case trayCmdGetNotifState:
		return notificationsStateMessage(settings.GetNotificationsEnabled()), true
	}
	return "", false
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

// NotificationsEnabled reports the global desktop notification switch.
func (b *Backend) NotificationsEnabled() bool { return settings.GetNotificationsEnabled() }

// SetNotificationsEnabled flips the global notification switch, persists
// it (app_settings.json), publishes EventNotificationsToggled and keeps the
// systray checkbox in sync.
// Performs disk and socket I/O; never call it on the GTK main thread.
func (b *Backend) SetNotificationsEnabled(enabled bool) error {
	if err := settings.SetNotificationsEnabled(enabled); err != nil {
		return err
	}
	b.publish(model.Event{Type: model.EventNotificationsToggled, Enabled: enabled})
	b.lifecycleMu.Lock()
	tray := b.tray
	b.lifecycleMu.Unlock()
	if tray != nil {
		_ = tray.SendCommand(notificationsStateMessage(enabled)) // best effort
	}
	return nil
}
