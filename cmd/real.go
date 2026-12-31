package cmd

// real.go: the default run path — the GTK UI on the real WhatsApp backend.

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	waLog "go.mau.fi/whatsmeow/util/log"

	"github.com/lugvitc/whats4linux/internal/accounts"
	"github.com/lugvitc/whats4linux/internal/backend"
	"github.com/lugvitc/whats4linux/internal/desktop"
	"github.com/lugvitc/whats4linux/internal/fileopen"
	"github.com/lugvitc/whats4linux/internal/logredact"
	"github.com/lugvitc/whats4linux/internal/misc"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/settings"
	gtkui "github.com/lugvitc/whats4linux/internal/ui/gtk"
	"github.com/lugvitc/whats4linux/internal/wake"
)

// dataDirs are the config and cache directories of the real backend.
type dataDirs struct{ config, cache string }

// defaultDataDirs: $XDG_CONFIG_HOME/whats4linux (misc.ConfigDir, shared with
// the settings files) and $XDG_CACHE_HOME/whats4linux.
func defaultDataDirs() (dataDirs, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return dataDirs{}, fmt.Errorf("locate cache dir: %w", err)
	}
	return dataDirs{config: misc.ConfigDir, cache: filepath.Join(cache, misc.APP_NAME)}, nil
}

// Seams for tests: the GTK runner and the backend constructor.
var (
	runGTK           = gtkui.RunOpen
	newBackend       = func(opts backend.Options) (model.Backend, error) { return backend.New(opts) }
	loadAppSettings  = settings.LoadSettings
	integrateDesktop = desktop.Integrate
)

// runReal runs the GTK UI on the real backend and returns the exit code.
// The backend is opened only by the primary instance (a second launch just
// presents the running window), after the one-time legacy data cleanup.
func runReal(cfg gtkConfig, dirs dataDirs, log waLog.Logger) int {
	baseConfigDir := dirs.config
	acctID := accounts.NormalizeID(cfg.opts.AccountID)
	acct := accounts.Account{ID: acctID, Name: acctID, Color: accounts.DefaultColor}
	if acctID == accounts.DefaultID {
		acct.Name = accounts.DefaultName
	}
	if reg, err := accounts.Load(baseConfigDir); err != nil {
		log.Warnf("accounts: load %s: %v", baseConfigDir, err)
	} else {
		if found, ok := reg.Find(acctID); ok {
			acct = found
		} else if acctID != accounts.DefaultID {
			acct = reg.Upsert(accounts.Account{ID: acctID, Name: acctID, Color: accounts.DefaultColor})
			if err := accounts.Save(baseConfigDir, reg); err != nil {
				log.Warnf("accounts: save %s: %v", baseConfigDir, err)
			}
		}
	}
	cfg.opts.BaseConfigDir = baseConfigDir
	cfg.opts.AccountID = acct.ID
	cfg.opts.AccountName = acct.Name
	cfg.opts.AccountColor = acct.Color
	dirs.config, dirs.cache = accounts.Dirs(dirs.config, dirs.cache, acct.ID)

	cfg.opts.Unique = true
	// GApplication normally delegates to the session bus. Desktop ports
	// without D-Bus must still keep two processes out of one account.
	var lock *os.File
	var b model.Backend
	code := runGTK(func() (model.Backend, error) {
		var err error
		if err := misc.EnsurePrivateDir(dirs.config); err != nil {
			return nil, err
		}
		lock, err = fileopen.Lock(filepath.Join(dirs.config, "instance.lock"))
		if err != nil {
			return nil, fmt.Errorf("cannot lock account directory (is Whats4Linux already running?): %w", err)
		}
		b, err = openReal(dirs, log)
		if err != nil {
			return nil, err
		}
		// Only the primary instance reaches here. Do this before the
		// first window is mapped so the shell can resolve its icon.
		if cfg.opts.Screenshot == "" {
			if err := integrateDesktop(); err != nil {
				log.Warnf("desktop integration: %v", err)
			}
		}
		return b, nil
	}, cfg.opts)
	if b != nil {
		if err := b.Close(); err != nil {
			log.Warnf("close backend: %v", err)
		}
	}
	if lock != nil {
		lock.Close()
	}
	return code
}

// openReal loads app_settings.json, deletes the Wails app's data once
// (before the new databases are opened) and opens the backend.
func openReal(dirs dataDirs, log waLog.Logger) (model.Backend, error) {
	if err := loadAppSettings(); err != nil {
		return nil, fmt.Errorf("load app settings: %w", err)
	}
	removed, err := backend.RemoveLegacyData(dirs.config, dirs.cache)
	for _, p := range removed {
		log.Infof("removed legacy data: %s", p)
	}
	logCleanupErrors(log, err)
	b, err := newBackend(backend.Options{ConfigDir: dirs.config, CacheDir: dirs.cache, Log: log, Wake: wake.Watch})
	if err != nil {
		return nil, fmt.Errorf("open backend: %w", err)
	}
	return b, nil
}

// logCleanupErrors logs RemoveLegacyData's errors one by one: a refused
// symlink is reported on every start while it exists, so it is only INFO;
// anything else is a WARN.
func logCleanupErrors(log waLog.Logger, err error) {
	if err == nil {
		return
	}
	errs := []error{err}
	if j, ok := err.(interface{ Unwrap() []error }); ok {
		errs = j.Unwrap()
	}
	for _, e := range errs {
		if errors.Is(e, backend.ErrSymlinkRefused) {
			log.Infof("legacy data cleanup: %v", e)
		} else {
			log.Warnf("legacy data cleanup: %v", e)
		}
	}
}

// Log levels of settings.GetLogLevel, lowest first.
var logLevels = map[string]int{"DEBUG": 0, "INFO": 1, "WARN": 2, "ERROR": 3}

// textLogger is a waLog.Logger writing "15:04:05.000 [Module LEVEL] msg"
// lines (whatsmeow's Stdout format, without color) to w, usually stderr.
type textLogger struct {
	mu     *sync.Mutex
	w      io.Writer
	module string
	min    int
	now    func() time.Time
}

// newTextLogger logs at level ("DEBUG", "INFO", "WARN", "ERROR"; anything
// else means INFO) and above, without WhatsApp IDs (package logredact).
func newTextLogger(w io.Writer, module, level string) waLog.Logger {
	min, ok := logLevels[strings.ToUpper(level)]
	if !ok {
		min = logLevels["INFO"]
	}
	return &textLogger{mu: &sync.Mutex{}, w: logredact.NewWriter(w), module: module, min: min, now: time.Now}
}

func (l *textLogger) outputf(level, msg string, args ...any) {
	if logLevels[level] < l.min {
		return
	}
	line := fmt.Sprintf("%s [%s %s] %s\n", l.now().Format("15:04:05.000"), l.module, level, fmt.Sprintf(msg, args...))
	l.mu.Lock()
	defer l.mu.Unlock()
	_, _ = io.WriteString(l.w, line)
}

func (l *textLogger) Errorf(msg string, args ...any) { l.outputf("ERROR", msg, args...) }
func (l *textLogger) Warnf(msg string, args ...any)  { l.outputf("WARN", msg, args...) }
func (l *textLogger) Infof(msg string, args ...any)  { l.outputf("INFO", msg, args...) }
func (l *textLogger) Debugf(msg string, args ...any) { l.outputf("DEBUG", msg, args...) }

func (l *textLogger) Sub(module string) waLog.Logger {
	return &textLogger{mu: l.mu, w: l.w, module: l.module + "/" + module, min: l.min, now: l.now}
}
