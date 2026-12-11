package backend

import (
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

// StartTray opens the systray socket and launches the tray helper.
func (b *Backend) StartTray() error {
	if b.isClosing() {
		return ErrClosed
	}
	us, err := socket.NewUnixSocket()
	if err != nil {
		return fmt.Errorf("backend: tray socket: %w", err)
	}
	us.SetCommandHandler(b.trayCommandHandler)
	b.lifecycleMu.Lock()
	b.tray = us
	b.lifecycleMu.Unlock()
	go func() {
		if err := us.ListenAndServe(); err != nil {
			b.log.Warnf("tray socket: %v", err)
		}
	}()
	if err := misc.StartSystray(); err != nil {
		b.log.Warnf("start systray: %v", err)
	}
	return nil
}

// trayCommandHandler handles commands arriving from the systray helper;
// replies keep the tray checkbox in sync.
func (b *Backend) trayCommandHandler(cmd string) (string, bool) {
	switch cmd {
	case trayCmdShow, trayCmdHide, trayCmdQuit:
		// TODO(task7): window show/hide/quit are UI concerns now; the GTK UI
		// installs the handling (formerly Wails runtime.WindowUnminimise+Show,
		// runtime.Hide and runtime.Quit). Accepted so they are not logged as
		// unknown commands meanwhile.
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

// NotificationsEnabled reports the global desktop notification switch.
func (b *Backend) NotificationsEnabled() bool { return settings.GetNotificationsEnabled() }

// SetNotificationsEnabled flips the global notification switch, persists
// it (app_settings.json), publishes EventNotificationsToggled and keeps the
// systray checkbox in sync.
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
