package gtkui

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/misc"
)

const (
	appLockPBKDF2Iter    = 100_000
	appLockPBKDF2Prefix  = "pbkdf2-sha256$"
	appLockFreeAttempts  = 5
	appLockMaxBackoffSec = 300
	appLockMinPINLen     = 4
	appLockSettingsID    = "app-lock"
	appLockIdlePollSec   = 15
)

var appLockTimeoutChoices = []int{0, 1, 5, 15, 30, 60}

type appLockConfig struct {
	Hash             string `json:"hash,omitempty"`
	FailedAttempts   int    `json:"failed_attempts,omitempty"`
	LockedUntilUnix  int64  `json:"locked_until_unix,omitempty"`
	AutoLockMinutes  int    `json:"auto_lock_minutes,omitempty"`
	LockOnHide       bool   `json:"lock_on_hide,omitempty"`
	LockOnScreenLock bool   `json:"lock_on_screen_lock,omitempty"`
}

func init() {
	registerSidebarMenuItem(SidebarMenuItem{
		ID:    "app-lock",
		Label: "App lock",
		Order: 150,
		Activate: func(h *Host) {
			openAppLockSettings(h)
		},
	})
	registerSettingsScreen(settingsScreenSpec{
		ID:          appLockSettingsID,
		Label:       "App lock",
		Description: "Passcode, auto-lock, shortcuts",
		Icon:        iconSettingsLock,
		Order:       35,
		New:         newSettingsAppLock,
	})
	registerShortcut(Shortcut{
		ID:      "app-lock",
		Trigger: "<Control><Shift>l",
		Activate: func(h *Host) bool {
			if h == nil || h.Window() == nil || appLockRestore != nil {
				return false
			}
			_, cfg := loadAppLockConfig()
			if cfg.Hash == "" {
				openAppLockSettings(h)
				return true
			}
			showAppLockScreen(h)
			return true
		},
	})
	registerStartup("app-lock-watch", installAppLockWatchers)
}

func openAppLockSettings(h *Host) {
	if h == nil {
		return
	}
	sc := openSettings(h)
	if sc != nil {
		sc.Select(appLockSettingsID)
		return
	}
	openAppLockDialog(h)
}

func appLockConfigPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, misc.APP_NAME, "app_lock.json"), nil
}

func loadAppLockConfigAt(path string) appLockConfig {
	data, err := os.ReadFile(path)
	if err != nil {
		return appLockConfig{}
	}
	var cfg appLockConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return appLockConfig{}
	}
	return cfg
}

func saveAppLockConfigAt(path string, cfg appLockConfig) error {
	if cfg.Hash == "" && cfg.AutoLockMinutes == 0 && !cfg.LockOnHide && !cfg.LockOnScreenLock {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "app_lock-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func loadAppLockConfig() (string, appLockConfig) {
	path, err := appLockConfigPath()
	if err != nil {
		return "", appLockConfig{}
	}
	return path, loadAppLockConfigAt(path)
}

func hashPasscode(pin string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	dk, err := pbkdf2.Key(sha256.New, pin, salt, appLockPBKDF2Iter, 32)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s%d$%s$%s",
		appLockPBKDF2Prefix,
		appLockPBKDF2Iter,
		hex.EncodeToString(salt),
		hex.EncodeToString(dk),
	), nil
}

// verifyPasscode verifies pin against a stored PBKDF2-SHA256 hash using
// constant-time comparison. Legacy unsalted SHA-256 hashes are rejected.
func verifyPasscode(pin, stored string) bool {
	if !strings.HasPrefix(stored, appLockPBKDF2Prefix) {
		return false
	}
	parts := strings.Split(strings.TrimPrefix(stored, appLockPBKDF2Prefix), "$")
	if len(parts) != 3 {
		return false
	}
	var iter int
	if _, err := fmt.Sscanf(parts[0], "%d", &iter); err != nil || iter < 1 {
		return false
	}
	salt, err := hex.DecodeString(parts[1])
	if err != nil || len(salt) == 0 {
		return false
	}
	want, err := hex.DecodeString(parts[2])
	if err != nil || len(want) == 0 {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, pin, salt, iter, len(want))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(got, want) == 1
}

// verifyAttempt checks lockout state and verifies pin, updating FailedAttempts
// and LockedUntilUnix on failure (and resetting both on success). Both Unlock
// and Disable Lock share this method so neither bypasses rate limiting.
func (c *appLockConfig) verifyAttempt(pin string, now time.Time) (ok bool, wait time.Duration) {
	if c.LockedUntilUnix > 0 {
		until := time.Unix(c.LockedUntilUnix, 0)
		if now.Before(until) {
			return false, until.Sub(now)
		}
	}
	if verifyPasscode(pin, c.Hash) {
		c.FailedAttempts = 0
		c.LockedUntilUnix = 0
		return true, 0
	}
	c.FailedAttempts++
	if c.FailedAttempts >= appLockFreeAttempts {
		shift := c.FailedAttempts - appLockFreeAttempts
		if shift > 8 {
			shift = 8
		}
		sec := 5 << shift
		if sec > appLockMaxBackoffSec {
			sec = appLockMaxBackoffSec
		}
		wait = time.Duration(sec) * time.Second
		c.LockedUntilUnix = now.Add(wait).Unix()
	}
	return false, wait
}

func shouldAutoLockIdle(cfg appLockConfig, lastActivity, now time.Time) bool {
	if cfg.Hash == "" || cfg.AutoLockMinutes <= 0 {
		return false
	}
	return now.Sub(lastActivity) >= time.Duration(cfg.AutoLockMinutes)*time.Minute
}

func appLockTimeoutLabel(minutes int) string {
	switch minutes {
	case 0:
		return i18n.T("Never")
	case 1:
		return i18n.T("After 1 minute")
	case 60:
		return i18n.T("After 1 hour")
	default:
		return i18n.Tf("After %d minutes", minutes)
	}
}

func appLockTimeoutIndex(minutes int) int {
	if idx := slices.Index(appLockTimeoutChoices, minutes); idx >= 0 {
		return idx
	}
	return 0
}

// appLockRestore holds the original main-window child while locked.
var appLockRestore gtk.Widgetter

// appLockLastActivity stores the unix timestamp (nanos) of the last user input.
var appLockLastActivity atomic.Int64

func touchAppLockActivity() {
	appLockLastActivity.Store(time.Now().UnixNano())
}

func installAppLockWatchers(h *Host) {
	if h == nil || h.Window() == nil {
		return
	}
	win := h.Window()
	touchAppLockActivity()

	// Track keyboard, pointer motion, and click activity for idle auto-lock.
	keyCtrl := gtk.NewEventControllerKey()
	keyCtrl.SetPropagationPhase(gtk.PhaseCapture)
	keyCtrl.ConnectKeyPressed(func(uint, uint, gdk.ModifierType) bool {
		touchAppLockActivity()
		return false
	})
	win.AddController(keyCtrl)

	motionCtrl := gtk.NewEventControllerMotion()
	motionCtrl.SetPropagationPhase(gtk.PhaseCapture)
	motionCtrl.ConnectMotion(func(float64, float64) {
		touchAppLockActivity()
	})
	win.AddController(motionCtrl)

	clickCtrl := gtk.NewGestureClick()
	clickCtrl.SetPropagationPhase(gtk.PhaseCapture)
	clickCtrl.ConnectPressed(func(int, float64, float64) {
		touchAppLockActivity()
	})
	win.AddController(clickCtrl)

	// Periodic inactivity check.
	timerID := glib.TimeoutAdd(appLockIdlePollSec*1000, func() bool {
		if appLockRestore != nil {
			return true
		}
		_, cfg := loadAppLockConfig()
		last := time.Unix(0, appLockLastActivity.Load())
		if shouldAutoLockIdle(cfg, last, time.Now()) {
			showAppLockScreen(h)
		}
		return true
	})

	// Lock when hidden / closed to tray.
	win.ConnectHide(func() {
		if appLockRestore != nil {
			return
		}
		_, cfg := loadAppLockConfig()
		if cfg.Hash != "" && cfg.LockOnHide {
			showAppLockScreen(h)
		}
	})

	// Lock when minimized (Wayland/X11 toplevel state).
	var wasMinimized bool
	win.ConnectRealize(func() {
		surf := win.Surface()
		if surf == nil {
			return
		}
		base := gdk.BaseSurface(surf)
		base.NotifyProperty("state", func() {
			var st gdk.ToplevelState
			switch v := base.ObjectProperty("state").(type) {
			case gdk.ToplevelState:
				st = v
			case int:
				st = gdk.ToplevelState(v)
			case uint:
				st = gdk.ToplevelState(v)
			case int32:
				st = gdk.ToplevelState(v)
			case uint32:
				st = gdk.ToplevelState(v)
			}
			min := st&gdk.ToplevelStateMinimized != 0
			if min && !wasMinimized && appLockRestore == nil {
				_, cfg := loadAppLockConfig()
				if cfg.Hash != "" && cfg.LockOnHide {
					showAppLockScreen(h)
				}
			}
			wasMinimized = min
		})
	})

	// Lock on system screen lock (Linux D-Bus ScreenSaver; no-op elsewhere).
	stopScreen := watchScreenLock(func() {
		if h.Context() == nil {
			return
		}
		h.Context().Post(func() {
			if appLockRestore != nil {
				return
			}
			_, cfg := loadAppLockConfig()
			if cfg.Hash != "" && cfg.LockOnScreenLock {
				showAppLockScreen(h)
			}
		})
	})

	win.ConnectDestroy(func() {
		glib.SourceRemove(timerID)
		if stopScreen != nil {
			stopScreen()
		}
	})
}

func enforceAppLockOnStartup(h *Host) {
	if h == nil || h.Window() == nil {
		return
	}
	_, cfg := loadAppLockConfig()
	if cfg.Hash == "" {
		return
	}
	showAppLockScreen(h)
}

// showAppLockScreen replaces the main window's content with an in-window lock
// screen so chats and messages are completely hidden and non-interactive until
// unlocked. Safe to call both on startup (before Present) and manually.
func showAppLockScreen(h *Host) {
	if h == nil || h.Window() == nil {
		return
	}
	path, cfg := loadAppLockConfig()
	if cfg.Hash == "" {
		return
	}
	win := h.Window()
	if appLockRestore == nil {
		appLockRestore = win.Child()
	}

	outer := gtk.NewBox(gtk.OrientationVertical, 0)
	outer.SetHAlign(gtk.AlignFill)
	outer.SetVAlign(gtk.AlignFill)
	outer.SetHExpand(true)
	outer.SetVExpand(true)
	outer.AddCSSClass("app-lock-screen")

	card := gtk.NewBox(gtk.OrientationVertical, 12)
	card.SetHAlign(gtk.AlignCenter)
	card.SetVAlign(gtk.AlignCenter)
	card.SetSizeRequest(320, -1)

	title := gtk.NewLabel(i18n.T("Whats4Linux is locked"))
	title.AddCSSClass("title-3")
	card.Append(title)

	sub := gtk.NewLabel(i18n.T("Enter your passcode to unlock"))
	sub.AddCSSClass("dim-label")
	card.Append(sub)

	entry := gtk.NewPasswordEntry()
	entry.SetShowPeekIcon(true)
	card.Append(entry)

	errLbl := gtk.NewLabel("")
	errLbl.AddCSSClass("error")
	errLbl.SetVisible(false)
	errLbl.SetWrap(true)
	card.Append(errLbl)

	unlockBtn := gtk.NewButtonWithLabel(i18n.T("Unlock"))
	unlockBtn.AddCSSClass("suggested-action")
	card.Append(unlockBtn)

	tryUnlock := func() {
		ok, wait := cfg.verifyAttempt(entry.Text(), time.Now())
		if path != "" {
			if err := saveAppLockConfigAt(path, cfg); err != nil {
				log.Printf("app lock: save state: %v", err)
			}
		}
		if !ok {
			if wait > 0 {
				secs := max(int(wait.Seconds()), 1)
				errLbl.SetText(i18n.Tf("Too many attempts. Try again in %ds.", secs))
			} else {
				errLbl.SetText(i18n.T("Incorrect passcode"))
			}
			errLbl.SetVisible(true)
			entry.SetText("")
			return
		}
		touchAppLockActivity()
		restore := appLockRestore
		appLockRestore = nil
		if restore != nil {
			win.SetChild(restore)
		}
	}
	unlockBtn.ConnectClicked(tryUnlock)
	entry.ConnectActivate(tryUnlock)

	outer.Append(card)
	win.SetChild(outer)
	entry.GrabFocus()
}

// newSettingsAppLock builds the Settings → App lock management page.
func newSettingsAppLock(sc *settingsCtx) gtk.Widgetter {
	col := newSettingsColumn("settings-app-lock")
	if sc == nil || sc.Host == nil {
		return col
	}
	h := sc.Host

	var rebuild func()
	rebuild = func() {
		for child := col.FirstChild(); child != nil; {
			next := gtk.BaseWidget(child).NextSibling()
			col.Remove(child)
			child = next
		}
		path, cfg := loadAppLockConfig()
		if path == "" {
			col.Append(newSettingsTextLabel(i18n.T("App lock is unavailable")))
			return
		}

		if cfg.Hash == "" {
			sec := gtk.NewBox(gtk.OrientationVertical, 12)
			sec.AddCSSClass("settings-section")
			desc := gtk.NewLabel(i18n.T("Protect Whats4Linux with a passcode. Once enabled, you can lock immediately with Ctrl+Shift+L or configure automatic locking below."))
			desc.SetWrap(true)
			desc.SetXAlign(0)
			desc.AddCSSClass("settings-hint")
			sec.Append(desc)

			entry := gtk.NewPasswordEntry()
			entry.SetShowPeekIcon(true)
			entry.SetObjectProperty("placeholder-text", i18n.T("New passcode (at least 4 characters)"))
			sec.Append(entry)

			errLbl := gtk.NewLabel("")
			errLbl.AddCSSClass("error")
			errLbl.SetVisible(false)
			errLbl.SetWrap(true)
			errLbl.SetXAlign(0)
			sec.Append(errLbl)

			enableBtn := gtk.NewButtonWithLabel(i18n.T("Enable app lock"))
			enableBtn.AddCSSClass("suggested-action")
			enableBtn.SetHAlign(gtk.AlignStart)
			enableBtn.ConnectClicked(func() {
				pin := entry.Text()
				if len(pin) < appLockMinPINLen {
					errLbl.SetText(i18n.T("Passcode must be at least 4 characters"))
					errLbl.SetVisible(true)
					return
				}
				hash, err := hashPasscode(pin)
				if err != nil {
					errLbl.SetText(i18n.Tf("Could not save passcode: %v", err))
					errLbl.SetVisible(true)
					return
				}
				cfg.Hash = hash
				cfg.FailedAttempts = 0
				cfg.LockedUntilUnix = 0
				if err := saveAppLockConfigAt(path, cfg); err != nil {
					errLbl.SetText(i18n.Tf("Could not save passcode: %v", err))
					errLbl.SetVisible(true)
					return
				}
				h.Toast(i18n.T("App lock enabled"))
				rebuild()
			})
			sec.Append(enableBtn)
			col.Append(sec)
			return
		}

		// Enabled state: quick lock button + auto-lock rules + disable.
		actions := gtk.NewBox(gtk.OrientationVertical, 10)
		actions.AddCSSClass("settings-section")

		lockRow := gtk.NewBox(gtk.OrientationHorizontal, 12)
		lockLbl := gtk.NewLabel(i18n.T("App lock is enabled (Ctrl+Shift+L to lock now)"))
		lockLbl.SetXAlign(0)
		lockLbl.SetHExpand(true)
		lockLbl.SetWrap(true)
		lockRow.Append(lockLbl)

		lockNowBtn := gtk.NewButtonWithLabel(i18n.T("Lock now"))
		lockNowBtn.AddCSSClass("suggested-action")
		lockNowBtn.ConnectClicked(func() {
			showAppLockScreen(h)
		})
		lockRow.Append(lockNowBtn)
		actions.Append(lockRow)
		col.Append(actions)

		// Auto-lock options section.
		rules := gtk.NewBox(gtk.OrientationVertical, 10)
		rules.AddCSSClass("settings-section")

		rulesHeading := gtk.NewLabel(i18n.T("Auto-lock"))
		rulesHeading.AddCSSClass("settings-group-title")
		rulesHeading.SetXAlign(0)
		rules.Append(rulesHeading)

		// Inactivity dropdown.
		timeoutRow := gtk.NewBox(gtk.OrientationHorizontal, 12)
		timeoutLbl := gtk.NewLabel(i18n.T("Lock after inactivity"))
		timeoutLbl.SetXAlign(0)
		timeoutLbl.SetHExpand(true)
		timeoutRow.Append(timeoutLbl)

		labels := make([]string, len(appLockTimeoutChoices))
		for i, m := range appLockTimeoutChoices {
			labels[i] = appLockTimeoutLabel(m)
		}
		dd := gtk.NewDropDownFromStrings(labels)
		dd.SetSelected(uint(appLockTimeoutIndex(cfg.AutoLockMinutes)))
		dd.Connect("notify::selected", func() {
			idx := int(dd.Selected())
			if idx < 0 || idx >= len(appLockTimeoutChoices) {
				return
			}
			cfg.AutoLockMinutes = appLockTimeoutChoices[idx]
			if err := saveAppLockConfigAt(path, cfg); err != nil {
				h.Toast(i18n.Tf("Could not save app lock setting: %v", err))
			} else {
				touchAppLockActivity()
			}
		})
		timeoutRow.Append(dd)
		rules.Append(timeoutRow)

		// Lock on minimize / hide toggle.
		hideRow := gtk.NewBox(gtk.OrientationHorizontal, 12)
		hideLbl := gtk.NewLabel(i18n.T("Lock when minimized or hidden to tray"))
		hideLbl.SetXAlign(0)
		hideLbl.SetHExpand(true)
		hideLbl.SetWrap(true)
		hideRow.Append(hideLbl)

		hideSw := gtk.NewSwitch()
		hideSw.SetActive(cfg.LockOnHide)
		hideSw.SetVAlign(gtk.AlignCenter)
		hideSw.ConnectStateSet(func(state bool) bool {
			cfg.LockOnHide = state
			if err := saveAppLockConfigAt(path, cfg); err != nil {
				h.Toast(i18n.Tf("Could not save app lock setting: %v", err))
			}
			return false
		})
		hideRow.Append(hideSw)
		rules.Append(hideRow)

		// Lock on system screen lock toggle.
		screenRow := gtk.NewBox(gtk.OrientationHorizontal, 12)
		screenLbl := gtk.NewLabel(i18n.T("Lock when system screen locks"))
		screenLbl.SetXAlign(0)
		screenLbl.SetHExpand(true)
		screenLbl.SetWrap(true)
		screenRow.Append(screenLbl)

		screenSw := gtk.NewSwitch()
		screenSw.SetActive(cfg.LockOnScreenLock)
		screenSw.SetVAlign(gtk.AlignCenter)
		screenSw.ConnectStateSet(func(state bool) bool {
			cfg.LockOnScreenLock = state
			if err := saveAppLockConfigAt(path, cfg); err != nil {
				h.Toast(i18n.Tf("Could not save app lock setting: %v", err))
			}
			return false
		})
		screenRow.Append(screenSw)
		rules.Append(screenRow)

		col.Append(rules)

		// Disable section (protected by shared verifyAttempt backoff).
		dis := gtk.NewBox(gtk.OrientationVertical, 10)
		dis.AddCSSClass("settings-section")

		disLbl := gtk.NewLabel(i18n.T("Disable app lock"))
		disLbl.AddCSSClass("settings-group-title")
		disLbl.SetXAlign(0)
		dis.Append(disLbl)

		entry := gtk.NewPasswordEntry()
		entry.SetShowPeekIcon(true)
		entry.SetObjectProperty("placeholder-text", i18n.T("Current passcode"))
		dis.Append(entry)

		errLbl := gtk.NewLabel("")
		errLbl.AddCSSClass("error")
		errLbl.SetVisible(false)
		errLbl.SetWrap(true)
		errLbl.SetXAlign(0)
		dis.Append(errLbl)

		disableBtn := gtk.NewButtonWithLabel(i18n.T("Disable app lock"))
		disableBtn.AddCSSClass("destructive-action")
		disableBtn.SetHAlign(gtk.AlignStart)
		disableBtn.ConnectClicked(func() {
			ok, wait := cfg.verifyAttempt(entry.Text(), time.Now())
			if !ok {
				_ = saveAppLockConfigAt(path, cfg)
				if wait > 0 {
					secs := max(int(wait.Seconds()), 1)
					errLbl.SetText(i18n.Tf("Too many attempts. Try again in %ds.", secs))
				} else {
					errLbl.SetText(i18n.T("Incorrect passcode"))
				}
				errLbl.SetVisible(true)
				entry.SetText("")
				return
			}
			if err := saveAppLockConfigAt(path, appLockConfig{}); err != nil {
				errLbl.SetText(i18n.Tf("Could not disable app lock: %v", err))
				errLbl.SetVisible(true)
				return
			}
			h.Toast(i18n.T("App lock disabled"))
			rebuild()
		})
		dis.Append(disableBtn)
		col.Append(dis)
	}

	rebuild()
	return col
}

func newSettingsTextLabel(text string) *gtk.Label {
	lbl := gtk.NewLabel(text)
	lbl.SetXAlign(0)
	lbl.SetWrap(true)
	lbl.AddCSSClass("settings-hint")
	return lbl
}

func openAppLockDialog(h *Host) {
	if h == nil || h.Window() == nil {
		return
	}
	path, cfg := loadAppLockConfig()
	if path == "" {
		h.Toast(i18n.T("App lock is unavailable"))
		return
	}

	dlg := gtk.NewWindow()
	dlg.SetTitle(i18n.T("App lock"))
	dlg.SetTransientFor(h.Window())
	dlg.SetModal(true)
	dlg.SetDefaultSize(360, -1)

	box := gtk.NewBox(gtk.OrientationVertical, 12)
	box.SetMarginTop(16)
	box.SetMarginBottom(16)
	box.SetMarginStart(16)
	box.SetMarginEnd(16)

	errLbl := gtk.NewLabel("")
	errLbl.AddCSSClass("error")
	errLbl.SetVisible(false)
	errLbl.SetWrap(true)

	if cfg.Hash == "" {
		desc := gtk.NewLabel(i18n.T("Set a passcode (at least 4 characters) to lock Whats4Linux."))
		desc.SetWrap(true)
		desc.SetXAlign(0)
		box.Append(desc)

		entry := gtk.NewPasswordEntry()
		entry.SetShowPeekIcon(true)
		box.Append(entry)
		box.Append(errLbl)

		saveBtn := gtk.NewButtonWithLabel(i18n.T("Enable app lock"))
		saveBtn.AddCSSClass("suggested-action")
		saveBtn.ConnectClicked(func() {
			pin := entry.Text()
			if len(pin) < appLockMinPINLen {
				errLbl.SetText(i18n.T("Passcode must be at least 4 characters"))
				errLbl.SetVisible(true)
				return
			}
			hash, err := hashPasscode(pin)
			if err != nil {
				errLbl.SetText(i18n.Tf("Could not save passcode: %v", err))
				errLbl.SetVisible(true)
				return
			}
			cfg.Hash = hash
			cfg.FailedAttempts = 0
			cfg.LockedUntilUnix = 0
			if err := saveAppLockConfigAt(path, cfg); err != nil {
				errLbl.SetText(i18n.Tf("Could not save passcode: %v", err))
				errLbl.SetVisible(true)
				return
			}
			dlg.Close()
			showAppLockScreen(h)
		})
		box.Append(saveBtn)
	} else {
		desc := gtk.NewLabel(i18n.T("Lock Whats4Linux now, or enter your passcode to disable app lock."))
		desc.SetWrap(true)
		desc.SetXAlign(0)
		box.Append(desc)

		lockNowBtn := gtk.NewButtonWithLabel(i18n.T("Lock now"))
		lockNowBtn.AddCSSClass("suggested-action")
		lockNowBtn.ConnectClicked(func() {
			dlg.Close()
			showAppLockScreen(h)
		})
		box.Append(lockNowBtn)

		entry := gtk.NewPasswordEntry()
		entry.SetShowPeekIcon(true)
		box.Append(entry)
		box.Append(errLbl)

		disableBtn := gtk.NewButtonWithLabel(i18n.T("Disable app lock"))
		disableBtn.AddCSSClass("destructive-action")
		disableBtn.ConnectClicked(func() {
			ok, wait := cfg.verifyAttempt(entry.Text(), time.Now())
			if !ok {
				_ = saveAppLockConfigAt(path, cfg)
				if wait > 0 {
					secs := max(int(wait.Seconds()), 1)
					errLbl.SetText(i18n.Tf("Too many attempts. Try again in %ds.", secs))
				} else {
					errLbl.SetText(i18n.T("Incorrect passcode"))
				}
				errLbl.SetVisible(true)
				entry.SetText("")
				return
			}
			if err := saveAppLockConfigAt(path, appLockConfig{}); err != nil {
				errLbl.SetText(i18n.Tf("Could not disable app lock: %v", err))
				errLbl.SetVisible(true)
				return
			}
			dlg.Close()
			h.Toast(i18n.T("App lock disabled"))
		})
		box.Append(disableBtn)
	}

	dlg.SetChild(box)
	dlg.Present()
}
