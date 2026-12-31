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
	"strings"
	"time"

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
)

type appLockConfig struct {
	Hash            string `json:"hash,omitempty"`
	FailedAttempts  int    `json:"failed_attempts,omitempty"`
	LockedUntilUnix int64  `json:"locked_until_unix,omitempty"`
}

func init() {
	registerSidebarMenuItem(SidebarMenuItem{
		ID:    "app-lock",
		Label: "App lock",
		Order: 150,
		Activate: func(h *Host) {
			openAppLockDialog(h)
		},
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
				openAppLockDialog(h)
				return true
			}
			showAppLockScreen(h)
			return true
		},
	})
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
	if cfg.Hash == "" {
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

// appLockRestore holds the original main-window child while locked.
var appLockRestore gtk.Widgetter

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
				secs := int(wait.Seconds())
				if secs < 1 {
					secs = 1
				}
				errLbl.SetText(i18n.Tf("Too many attempts. Try again in %ds.", secs))
			} else {
				errLbl.SetText(i18n.T("Incorrect passcode"))
			}
			errLbl.SetVisible(true)
			entry.SetText("")
			return
		}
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
			cfg = appLockConfig{Hash: hash}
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
					secs := int(wait.Seconds())
					if secs < 1 {
						secs = 1
					}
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
