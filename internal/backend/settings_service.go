package backend

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/settings"
	"go.mau.fi/whatsmeow/types"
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
	forgetGen := rrForgetGen.Load() // a logout meanwhile: write nothing
	s := b.localSettings()
	octx, done, err := b.op(ctx)
	if err != nil {
		return s, nil // ended session: the stored values
	}
	defer done()
	base := privacyOf(s)
	st, rrKnown, err := b.fetchPrivacyKnown(octx, base)
	if err != nil {
		if !errors.Is(err, ErrNotReady) && !errors.Is(err, model.ErrUnsupported) {
			b.log.Warnf("settings: %v", err)
		}
		return s, nil
	}
	// A read-receipt value the file does not hold yet (fresh pairing, a
	// lost or corrupt file) is stored as soon as the server reports one:
	// receipts fail closed until then (readReceiptsKnownOn).
	rrMissing := rrKnown && !readReceiptsStored()
	if st == base && !rrMissing {
		return s, nil
	}
	if rrForgetGen.Load() != forgetGen {
		return s, nil // fetched for an account logged out meanwhile
	}
	s.ReadReceipts, s.BlockUnknown = st.ReadReceipts, st.BlockUnknown
	if err := settings.Update(func(m map[string]any) {
		if rrKnown {
			m[keyReadReceipts] = st.ReadReceipts
		}
		if st.BlockUnknown != base.BlockUnknown {
			m[keyBlockUnknown] = st.BlockUnknown
		}
	}); err != nil {
		b.log.Warnf("settings: store the server's privacy settings: %v", err)
	} else if rrKnown {
		rrForgotten.Store(false) // this account's value is stored now
	}
	if st != base { // a value only learned (the shown default) changes nothing
		b.publishSettings(s)
	}
	return s, nil
}

// SaveSettings validates s (model.ErrInvalid), applies what changed and
// persists it, in this order: privacy on the server (an error there
// persists nothing), the autostart entry (an error rolls privacy back and
// persists nothing), then one atomic write of app_settings.json including
// the notification switch (an error rolls both back). ctx ending before
// that write aborts cleanly. EventSettingsChanged follows (and
// EventNotificationsToggled when the switch changed). Disk and network
// I/O; never call it on the GTK main thread. Callers that know the
// settings they edited use SaveSettingsFrom (compare-and-set privacy).
// Language is stored as a code: a display name ("English", any case) is
// normalised first (i18n.Normalize).
//
// Plain SaveSettings has no base: it applies the privacy switches exactly
// as given, so a caller holding a stale value (the default shown while
// read receipts were unknown) could turn receipts on. It stays for the
// model.SettingsService contract only: the one UI caller (the settings
// page, settings_prefs.go) uses SaveSettingsFrom whenever the service
// implements model.SettingsBaseSaver, which this Backend does, and falls
// back to SaveSettings only for services without it (the fake). New
// callers must use SaveSettingsFrom.
func (b *Backend) SaveSettings(ctx context.Context, s model.Settings) error {
	_, err := b.saveSettings(ctx, nil, s)
	return err
}

var _ model.SettingsBaseSaver = (*Backend)(nil)

// SaveSettingsFrom implements model.SettingsBaseSaver: SaveSettings where
// a privacy switch only changes when s changes it from base and base
// still holds the stored value (privacyCAS). A UI holding a stale value
// (the default shown while read receipts were unknown, then learned as off
// by the sync after connect) can therefore never turn receipts on by
// saving something else.
func (b *Backend) SaveSettingsFrom(ctx context.Context, base, s model.Settings) (model.Settings, error) {
	return b.saveSettings(ctx, &base, s)
}

// privacyCAS is the value of one privacy switch after a save: want when
// the caller changed it (want != base) from the current value (base ==
// cur), else cur.
func privacyCAS(base, want, cur bool) bool {
	if want != base && base == cur {
		return want
	}
	return cur
}

func (b *Backend) saveSettings(ctx context.Context, base *model.Settings, s model.Settings) (model.Settings, error) {
	if err := ctx.Err(); err != nil {
		return model.Settings{}, err
	}
	s.Language = i18n.Normalize(s.Language) // a display name is stored as its code
	if err := s.Validate(); err != nil {
		return model.Settings{}, err
	}
	if b.isClosing() {
		return model.Settings{}, ErrClosed
	}
	s = settingsSvcClone(s)
	settingsSvcMu.Lock()
	defer settingsSvcMu.Unlock()
	old := b.localSettings()
	// An unknown read-receipt setting shows (and old holds) the default
	// "on": a rollback must never send that to the server.
	rrKnown := readReceiptsStored()
	if base != nil {
		s.ReadReceipts = privacyCAS(base.ReadReceipts, s.ReadReceipts, old.ReadReceipts)
		s.BlockUnknown = privacyCAS(base.BlockUnknown, s.BlockUnknown, old.BlockUnknown)
	}
	oldP, newP := privacyOf(old), privacyOf(s)
	if oldP != newP {
		octx, done, err := b.op(ctx)
		if err != nil {
			return model.Settings{}, err
		}
		err = b.applyPrivacyKnown(octx, oldP, newP, rrKnown)
		done()
		b.privacy.noteSave() // a phone change captured before this is older
		if err != nil {
			return model.Settings{}, err
		}
	}
	undo := func(autostartToo bool) {
		b.privacyUndoKnown(newP, oldP, rrKnown)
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
			return model.Settings{}, err
		}
	}
	if err := ctx.Err(); err != nil {
		undo(autoChanged)
		return model.Settings{}, err
	}
	switchChanged := s.MessageNotifications != old.MessageNotifications
	rrKept := s.ReadReceipts == old.ReadReceipts
	rrForgottenNow := rrForgotten.Load()
	err := settings.Update(func(m map[string]any) {
		_, rrHad := m[keyReadReceipts].(bool)
		if rrForgottenNow {
			rrHad = false
		}
		next := settingsToMap(m, s)
		if !rrHad && rrKept {
			// Unknown read-receipt setting the user did not touch: the
			// default must not be stored as if it were known.
			delete(next, keyReadReceipts)
		}
		clear(m)
		maps.Copy(m, next)
		if switchChanged {
			m[settingsSvcNotificationsKey] = s.MessageNotifications
		}
	})
	if err != nil {
		undo(autoChanged)
		return model.Settings{}, fmt.Errorf("backend: save settings: %w", err)
	}
	if !rrKept {
		rrForgotten.Store(false)
	}
	if switchChanged {
		b.notificationsToggled(s.MessageNotifications)
	}
	b.publishSettings(s)
	return settingsSvcClone(s), nil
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

// readReceiptsStored reports whether app_settings.json holds a usable
// read-receipt value.
func readReceiptsStored() bool {
	if rrForgotten.Load() {
		return false // a logout forgot it (forgetAccountPrivacy)
	}
	_, ok := settings.Snapshot()[keyReadReceipts].(bool)
	return ok
}

// readReceiptsKnownOn is the read-receipt setting for SENDING receipts: on
// only when app_settings.json holds true. A missing key, a wrong type or
// an unreadable file count as off (fail closed): model.DefaultSettings'
// true must never turn into a real "read" receipt. Tests replace it.
var readReceiptsKnownOn = func() bool {
	v, ok := settings.Snapshot()[keyReadReceipts].(bool)
	return ok && v
}

// receiptSendTimeout bounds the receipt sends made under settingsSvcMu
// (whatsmeow's MarkRead may round-trip the privacy settings, 75 s by
// default), so a slow server cannot hold the settings lock for long.
// Tests shorten it.
var receiptSendTimeout = 10 * time.Second

// readReceiptType is the explicit receipt type for something read: "read"
// when the setting is known on, else "read-self" (only our own devices
// learn it). Callers hold settingsSvcMu across this and the send, so a
// concurrent SaveSettings cannot slip a "read" through after turning
// receipts off.
func readReceiptType() types.ReceiptType {
	if !rrForgotten.Load() && readReceiptsKnownOn() {
		return types.ReceiptTypeRead
	}
	return types.ReceiptTypeReadSelf
}
