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
	appLockIdlePollSec   = 5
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

// isAppLocked reports whether the in-window lock screen is currently active.
func isAppLocked() bool { return appLockRestore != nil }

func newAppLockEmblem(iconSize int, small bool) *gtk.Box {
	emblem := gtk.NewBox(gtk.OrientationHorizontal, 0)
	emblem.AddCSSClass("app-lock-emblem")
	if small {
		emblem.AddCSSClass("small")
	}
	emblem.SetHAlign(gtk.AlignCenter)
	emblem.SetVAlign(gtk.AlignCenter)
	ic := newIcon(iconSettingsLock, iconSize, "")
	ic.SetHAlign(gtk.AlignCenter)
	ic.SetVAlign(gtk.AlignCenter)
	ic.SetHExpand(true)
	ic.SetVExpand(true)
	emblem.Append(ic)
	return emblem
}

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

	// Track keyboard, pointer motion (>4px jitter guard), and click activity.
	keyCtrl := gtk.NewEventControllerKey()
	keyCtrl.SetPropagationPhase(gtk.PhaseCapture)
	keyCtrl.ConnectKeyPressed(func(uint, uint, gdk.ModifierType) bool {
		touchAppLockActivity()
		return false
	})
	win.AddController(keyCtrl)

	var lastX, lastY float64
	motionCtrl := gtk.NewEventControllerMotion()
	motionCtrl.SetPropagationPhase(gtk.PhaseCapture)
	motionCtrl.ConnectMotion(func(x, y float64) {
		dx, dy := x-lastX, y-lastY
		if dx*dx+dy*dy < 16 {
			return
		}
		lastX, lastY = x, y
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
			log.Printf("app lock: locking due to inactivity (%dm)", cfg.AutoLockMinutes)
			showAppLockScreen(h)
		}
		return true
	})

	lockIfHideEnabled := func(reason string) {
		if appLockRestore != nil {
			return
		}
		_, cfg := loadAppLockConfig()
		if cfg.Hash != "" && cfg.LockOnHide {
			log.Printf("app lock: locking due to %s", reason)
			showAppLockScreen(h)
		}
	}

	// Lock when hidden / unmapped / closed to tray.
	win.ConnectHide(func() { lockIfHideEnabled("hide") })
	win.ConnectUnmap(func() { lockIfHideEnabled("unmap") })

	// Lock when minimized or suspended (Wayland KWin reports suspended on minimize/hide).
	var wasHiddenState bool
	attachSurfaceWatch := func() {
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
			case int64:
				st = gdk.ToplevelState(v)
			case uint64:
				st = gdk.ToplevelState(v)
			}
			hidden := st&(gdk.ToplevelStateMinimized|gdk.ToplevelStateSuspended) != 0
			if hidden && !wasHiddenState {
				lockIfHideEnabled("toplevel state")
			}
			wasHiddenState = hidden
		})
	}
	if win.Realized() {
		attachSurfaceWatch()
	} else {
		win.ConnectRealize(attachSurfaceWatch)
	}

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

	card := gtk.NewBox(gtk.OrientationVertical, 14)
	card.SetHAlign(gtk.AlignCenter)
	card.SetVAlign(gtk.AlignCenter)
	card.AddCSSClass("app-lock-card")

	emblem := newAppLockEmblem(32, false)
	card.Append(emblem)

	title := gtk.NewLabel(i18n.T("Whats4Linux is locked"))
	title.AddCSSClass("app-lock-heading")
	card.Append(title)

	sub := gtk.NewLabel(i18n.T("Enter your passcode to continue to your chats"))
	sub.AddCSSClass("app-lock-subtitle")
	sub.SetWrap(true)
	sub.SetJustify(gtk.JustifyCenter)
	card.Append(sub)

	entry := gtk.NewPasswordEntry()
	entry.SetShowPeekIcon(true)
	entry.SetObjectProperty("placeholder-text", i18n.T("Passcode"))
	entry.AddCSSClass("app-lock-entry")
	card.Append(entry)

	errLbl := gtk.NewLabel("")
	errLbl.AddCSSClass("app-lock-err")
	errLbl.SetVisible(false)
	errLbl.SetWrap(true)
	errLbl.SetJustify(gtk.JustifyCenter)
	card.Append(errLbl)

	unlockBtn := gtk.NewButtonWithLabel(i18n.T("Unlock"))
	unlockBtn.AddCSSClass("app-lock-primary")
	unlockBtn.SetCursorFromName("pointer")
	card.Append(unlockBtn)

	hint := gtk.NewLabel(i18n.T("Press Enter to unlock"))
	hint.AddCSSClass("app-lock-hint")
	card.Append(hint)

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
			hero := gtk.NewBox(gtk.OrientationVertical, 14)
			hero.AddCSSClass("app-lock-settings-card")

			head := gtk.NewBox(gtk.OrientationHorizontal, 14)
			emblem := newAppLockEmblem(20, true)
			head.Append(emblem)

			meta := gtk.NewBox(gtk.OrientationVertical, 2)
			meta.SetHExpand(true)
			meta.SetVAlign(gtk.AlignCenter)
			st := gtk.NewLabel(i18n.T("App lock is off"))
			st.AddCSSClass("app-lock-row-title")
			st.SetXAlign(0)
			meta.Append(st)
			sd := gtk.NewLabel(i18n.T("Set a passcode to lock your chats on demand (Ctrl+Shift+L) or automatically."))
			sd.AddCSSClass("app-lock-row-desc")
			sd.SetWrap(true)
			sd.SetXAlign(0)
			meta.Append(sd)
			head.Append(meta)
			hero.Append(head)

			entry := gtk.NewPasswordEntry()
			entry.SetShowPeekIcon(true)
			entry.SetObjectProperty("placeholder-text", i18n.T("New passcode (at least 4 characters)"))
			entry.AddCSSClass("app-lock-entry")
			hero.Append(entry)

			errLbl := gtk.NewLabel("")
			errLbl.AddCSSClass("app-lock-err")
			errLbl.SetVisible(false)
			errLbl.SetWrap(true)
			errLbl.SetXAlign(0)
			hero.Append(errLbl)

			enableBtn := gtk.NewButtonWithLabel(i18n.T("Enable app lock"))
			enableBtn.AddCSSClass("app-lock-primary")
			enableBtn.SetHAlign(gtk.AlignStart)
			enableBtn.SetCursorFromName("pointer")

			tryEnable := func() {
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
			}
			enableBtn.ConnectClicked(tryEnable)
			entry.ConnectActivate(tryEnable)
			hero.Append(enableBtn)
			col.Append(hero)
			return
		}

		// Enabled status hero card.
		hero := gtk.NewBox(gtk.OrientationHorizontal, 14)
		hero.AddCSSClass("app-lock-settings-card")

		emblem := newAppLockEmblem(20, true)
		hero.Append(emblem)

		meta := gtk.NewBox(gtk.OrientationVertical, 2)
		meta.SetHExpand(true)
		meta.SetVAlign(gtk.AlignCenter)
		st := gtk.NewLabel(i18n.T("App lock is on"))
		st.AddCSSClass("app-lock-row-title")
		st.SetXAlign(0)
		meta.Append(st)
		sd := gtk.NewLabel(i18n.T("Press Ctrl+Shift+L anytime to lock immediately"))
		sd.AddCSSClass("app-lock-row-desc")
		sd.SetWrap(true)
		sd.SetXAlign(0)
		meta.Append(sd)
		hero.Append(meta)

		lockNowBtn := gtk.NewButtonWithLabel(i18n.T("Lock now"))
		lockNowBtn.AddCSSClass("app-lock-primary")
		lockNowBtn.SetVAlign(gtk.AlignCenter)
		lockNowBtn.SetCursorFromName("pointer")
		lockNowBtn.ConnectClicked(func() {
			showAppLockScreen(h)
		})
		hero.Append(lockNowBtn)
		col.Append(hero)

		// Auto-lock rules card.
		autoLbl := gtk.NewLabel(i18n.T("AUTO-LOCK"))
		autoLbl.AddCSSClass("app-lock-section-label")
		autoLbl.SetXAlign(0)
		col.Append(autoLbl)

		rules := gtk.NewBox(gtk.OrientationVertical, 0)
		rules.AddCSSClass("app-lock-settings-card")

		makeRow := func(title, desc string, ctrl gtk.Widgetter) *gtk.Box {
			r := gtk.NewBox(gtk.OrientationHorizontal, 14)
			txt := gtk.NewBox(gtk.OrientationVertical, 2)
			txt.SetHExpand(true)
			txt.SetVAlign(gtk.AlignCenter)
			tl := gtk.NewLabel(title)
			tl.AddCSSClass("app-lock-row-title")
			tl.SetXAlign(0)
			txt.Append(tl)
			dl := gtk.NewLabel(desc)
			dl.AddCSSClass("app-lock-row-desc")
			dl.SetXAlign(0)
			dl.SetWrap(true)
			txt.Append(dl)
			r.Append(txt)
			r.Append(ctrl)
			return r
		}
		sep := func() *gtk.Box {
			d := gtk.NewBox(gtk.OrientationHorizontal, 0)
			d.AddCSSClass("app-lock-divider")
			return d
		}

		labels := make([]string, len(appLockTimeoutChoices))
		for i, m := range appLockTimeoutChoices {
			labels[i] = appLockTimeoutLabel(m)
		}
		dd := gtk.NewDropDownFromStrings(labels)
		dd.SetSelected(uint(appLockTimeoutIndex(cfg.AutoLockMinutes)))
		dd.SetVAlign(gtk.AlignCenter)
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
		rules.Append(makeRow(
			i18n.T("Lock after inactivity"),
			i18n.T("Automatically lock when you stop using Whats4Linux"),
			dd,
		))
		rules.Append(sep())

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
		rules.Append(makeRow(
			i18n.T("Lock when minimized or hidden"),
			i18n.T("Lock immediately when minimized or closed to the system tray"),
			hideSw,
		))
		rules.Append(sep())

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
		rules.Append(makeRow(
			i18n.T("Lock with system screen"),
			i18n.T("Lock automatically whenever your desktop session locks"),
			screenSw,
		))
		col.Append(rules)

		// Disable section card (protected by shared verifyAttempt backoff).
		secLbl := gtk.NewLabel(i18n.T("PASSCODE"))
		secLbl.AddCSSClass("app-lock-section-label")
		secLbl.SetXAlign(0)
		col.Append(secLbl)

		dis := gtk.NewBox(gtk.OrientationVertical, 10)
		dis.AddCSSClass("app-lock-settings-card")

		disDesc := gtk.NewLabel(i18n.T("Enter your current passcode to turn off app lock."))
		disDesc.AddCSSClass("app-lock-row-desc")
		disDesc.SetXAlign(0)
		disDesc.SetWrap(true)
		dis.Append(disDesc)

		entry := gtk.NewPasswordEntry()
		entry.SetShowPeekIcon(true)
		entry.SetObjectProperty("placeholder-text", i18n.T("Current passcode"))
		entry.AddCSSClass("app-lock-entry")
		dis.Append(entry)

		errLbl := gtk.NewLabel("")
		errLbl.AddCSSClass("app-lock-err")
		errLbl.SetVisible(false)
		errLbl.SetWrap(true)
		errLbl.SetXAlign(0)
		dis.Append(errLbl)

		disableBtn := gtk.NewButtonWithLabel(i18n.T("Disable app lock"))
		disableBtn.AddCSSClass("app-lock-danger")
		disableBtn.SetHAlign(gtk.AlignStart)
		disableBtn.SetCursorFromName("pointer")

		tryDisable := func() {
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
		}
		disableBtn.ConnectClicked(tryDisable)
		entry.ConnectActivate(tryDisable)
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
