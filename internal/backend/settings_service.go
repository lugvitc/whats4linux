package backend

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/settings"
)

var _ model.SettingsService = (*Backend)(nil)

// settingsSvcMu serialises SaveSettings and LoadSettings' server sync
// (process-wide, like the settings package).
var settingsSvcMu sync.Mutex

// newAutostartFn builds the autostart manager (tests substitute one in a
// temp home).
var newAutostartFn = func() autostart { return newAutostart(os.Getenv, os.Executable) }

// localSettings is LoadSettings without network: the stored values, the
// notification switch and whether our autostart entry exists.
func (b *Backend) localSettings() model.Settings {
	s := settingsFromMap(settings.Snapshot())
	s.MessageNotifications = settings.GetNotificationsEnabled()
	s.StartAtLogin = newAutostartFn().Enabled()
	return s
}

// publishSettings publishes EventSettingsChanged with a fresh copy.
func (b *Backend) publishSettings(s model.Settings) {
	cp := settingsSvcClone(s)
	b.publish(model.Event{Type: model.EventSettingsChanged, Settings: &cp})
}

// LoadSettings returns the saved settings: file values, MessageNotifications
// from the global switch, StartAtLogin from the autostart entry, and the
// privacy switches from the server when logged in and online. A server
// value that differs from the stored one is persisted and
// EventSettingsChanged published; a failed fetch returns the stored values
// without error. Works before login. Disk and network I/O (≤ 5 s); never
// call it on the GTK main thread.
func (b *Backend) LoadSettings(ctx context.Context) (model.Settings, error) {
	if err := ctx.Err(); err != nil {
		return model.Settings{}, err
	}
	if b.isClosing() {
		return model.Settings{}, ErrClosed
	}
	settingsSvcMu.Lock()
	defer settingsSvcMu.Unlock()
	s := b.localSettings()
	octx, done, err := b.op(ctx)
	if err != nil {
		return s, nil // ended session: the stored values
	}
	defer done()
	base := privacyOf(s)
	st, err := b.fetchPrivacy(octx, base)
	if err != nil {
		if !errors.Is(err, ErrNotReady) && !errors.Is(err, model.ErrUnsupported) {
			b.log.Warnf("settings: %v", err)
		}
		return s, nil
	}
	if st == base {
		return s, nil
	}
	s.ReadReceipts, s.BlockUnknown = st.ReadReceipts, st.BlockUnknown
	if err := settings.Update(func(m map[string]any) {
		m[keyReadReceipts], m[keyBlockUnknown] = st.ReadReceipts, st.BlockUnknown
	}); err != nil {
		b.log.Warnf("settings: store the server's privacy settings: %v", err)
	}
	b.publishSettings(s)
	return s, nil
}

// SaveSettings validates s (model.ErrInvalid), applies what changed and
// persists it, in this order: privacy on the server (an error there
// persists nothing), the autostart entry (an error rolls privacy back and
// persists nothing), then one atomic write of app_settings.json including
// the notification switch (an error rolls both back). ctx ending before
// that write aborts cleanly. EventSettingsChanged follows (and
// EventNotificationsToggled when the switch changed). Disk and network
// I/O; never call it on the GTK main thread.
func (b *Backend) SaveSettings(ctx context.Context, s model.Settings) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.Validate(); err != nil {
		return err
	}
	if b.isClosing() {
		return ErrClosed
	}
	s = settingsSvcClone(s)
	settingsSvcMu.Lock()
	defer settingsSvcMu.Unlock()
	old := b.localSettings()
	oldP, newP := privacyOf(old), privacyOf(s)
	if oldP != newP {
		octx, done, err := b.op(ctx)
		if err != nil {
			return err
		}
		err = b.applyPrivacy(octx, oldP, newP)
		done()
		if err != nil {
			return err
		}
	}
	undo := func(autostartToo bool) {
		b.privacyUndo(newP, oldP)
		if autostartToo {
			if err := newAutostartFn().Set(old.StartAtLogin); err != nil {
				b.log.Warnf("settings: roll back start at login: %v", err)
			}
		}
	}
	autoChanged := s.StartAtLogin != old.StartAtLogin
	if autoChanged {
		if err := newAutostartFn().Set(s.StartAtLogin); err != nil {
			undo(false)
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		undo(autoChanged)
		return err
	}
	switchChanged := s.MessageNotifications != old.MessageNotifications
	err := settings.Update(func(m map[string]any) {
		next := settingsToMap(m, s)
		clear(m)
		maps.Copy(m, next)
		if switchChanged {
			m[settingsSvcNotificationsKey] = s.MessageNotifications
		}
	})
	if err != nil {
		undo(autoChanged)
		return fmt.Errorf("backend: save settings: %w", err)
	}
	if switchChanged {
		b.notificationsToggled(s.MessageNotifications)
	}
	b.publishSettings(s)
	return nil
}

// settingsSvcNotificationsKey is the settings package's key of the
// global notification switch (Update keeps it unless set).
const settingsSvcNotificationsKey = "notifications_enabled"

// CustomCSS returns the custom stylesheet ("" = none). A file over
// model.MaxCustomCSS is model.ErrInvalid; a symlinked one
// settings.ErrSymlink. Disk I/O.
func (b *Backend) CustomCSS(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if b.isClosing() {
		return "", ErrClosed
	}
	css, err := settings.ReadCustomCSS()
	switch {
	case errors.Is(err, settings.ErrTooLarge):
		return "", fmt.Errorf("backend: custom.css is larger than %d bytes: %w", model.MaxCustomCSS, model.ErrInvalid)
	case err != nil:
		return "", fmt.Errorf("backend: read custom.css: %w", err)
	case len(css) > model.MaxCustomCSS:
		return "", fmt.Errorf("backend: custom.css is %d bytes (max %d): %w", len(css), model.MaxCustomCSS, model.ErrInvalid)
	}
	return css, nil
}

// SetCustomCSS stores the custom stylesheet: at most model.MaxCustomCSS
// bytes of valid UTF-8 without NUL (model.ErrInvalid otherwise). Disk I/O.
func (b *Backend) SetCustomCSS(ctx context.Context, css string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	switch {
	case len(css) > model.MaxCustomCSS:
		return fmt.Errorf("backend: custom CSS is %d bytes (max %d): %w", len(css), model.MaxCustomCSS, model.ErrInvalid)
	case !utf8.ValidString(css) || strings.ContainsRune(css, 0):
		return fmt.Errorf("backend: custom CSS is not valid text: %w", model.ErrInvalid)
	}
	if b.isClosing() {
		return ErrClosed
	}
	if err := settings.WriteCustomCSS(css); err != nil {
		return fmt.Errorf("backend: write custom.css: %w", err)
	}
	return nil
}
