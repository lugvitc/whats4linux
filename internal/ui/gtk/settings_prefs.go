package gtkui

// The preference controller of the settings page (React
// useAppSettingsStore.ts updateSetting): a change applies at once
// (Host.ApplyPrefs), then is saved off the main thread. Saves are
// serialised; while one runs, newer changes wait as a single queued save
// (latest wins). A failed save restores the last saved settings and
// explains with a toast, unless a newer change is queued (that save
// carries the failed change again).

import (
	"context"
	"errors"
	"log"
	"reflect"
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// Timeouts of the settings I/O: a save can change privacy settings on
// the server.
const (
	settingsSaveTimeout      = 30 * time.Second
	settingsPrefsLoadTimeout = 5 * time.Second
)

// settingsPrefsKey is the Host.Ext key of the controller.
const settingsPrefsKey = "m6.settings-prefs"

// Toasts of the controller.
const (
	settingsToastNoService = "Settings can't be saved"
	settingsToastLanguage  = "Restart Whats4Linux to change the language"
	settingsToastRenderer  = "Restart Whats4Linux to use the new renderer"
)

// settingsSave is one queued save.
type settingsSave struct {
	s         model.Settings
	base      model.Settings // the saved state when the save started
	busy      func(bool)
	errText   func(error) string
	announced bool            // busy(true) was called
	eff       *model.Settings // what the backend saved (SaveSettingsFrom), nil: s
}

// settingsPrefs is the per-Host preference controller. Main thread only
// (the save runs on a goroutine and reports back through post).
type settingsPrefs struct {
	h     *Host
	svc   model.SettingsService // nil: changes last for the session only
	saved model.Settings        // last saved (or loaded) settings

	inFlight *settingsSave // the save running, nil when idle
	pending  *settingsSave // the newest change waiting for it
	warned   bool          // the "can't be saved" toast was shown

	// Seams for tests.
	post  func(func())           // back onto the main thread
	spawn func(func())           // runs a save off the main thread
	toast func(string)           // shows a toast
	ctx   func() context.Context // parent of the save contexts
	apply func(model.Settings)   // Host.ApplyPrefs
	cur   func() model.Settings  // Host.Prefs
	save  func(context.Context, model.Settings) error
	// saveFrom saves relative to the base the change was made from
	// (model.SettingsBaseSaver: the privacy switches are compare-and-set);
	// nil: save.
	saveFrom func(ctx context.Context, base, s model.Settings) (model.Settings, error)
}

// settingsPrefsOf returns h's controller, creating it on first use from
// the Host (its backend's SettingsService, if any, and the applied
// settings as the saved state).
func settingsPrefsOf(h *Host) *settingsPrefs {
	return hostExt(h, settingsPrefsKey, func() *settingsPrefs { return newSettingsPrefs(h) })
}

func newSettingsPrefs(h *Host) *settingsPrefs {
	p := &settingsPrefs{
		h:     h,
		saved: h.Prefs(),
		spawn: func(f func()) { go f() },
		toast: h.Toast,
		apply: h.ApplyPrefs,
		cur:   h.Prefs,
		post:  func(func()) {}, // no main loop: results are dropped
		ctx:   context.Background,
	}
	if c := h.Context(); c != nil {
		if c.Post != nil {
			p.post = c.Post
		}
		if c.Ctx != nil {
			p.ctx = func() context.Context { return c.Ctx }
		}
	}
	if svc, ok := h.Backend().(model.SettingsService); ok {
		p.svc = svc
		p.save = svc.SaveSettings
		if bs, ok := svc.(model.SettingsBaseSaver); ok {
			p.saveFrom = bs.SaveSettingsFrom
		}
	}
	return p
}

// Current is the settings in effect (the last applied).
func (p *settingsPrefs) Current() model.Settings { return p.cur() }

// Saved is the last saved settings.
func (p *settingsPrefs) Saved() model.Settings { return p.saved }

// Busy reports whether a save runs or waits.
func (p *settingsPrefs) Busy() bool { return p.inFlight != nil || p.pending != nil }

// Update applies f(Current()) immediately, then saves it off the main
// thread (see the file comment). busy (optional) is called with true
// before the save and false when it ends or is superseded. A failure
// toasts settingsSaveError(err).
func (p *settingsPrefs) Update(f func(model.Settings) model.Settings, busy func(bool)) {
	p.UpdateWith(f, busy, nil)
}

// UpdateWith is Update with errText (nil = settingsSaveError) choosing
// the failure toast.
func (p *settingsPrefs) UpdateWith(f func(model.Settings) model.Settings, busy func(bool), errText func(error) string) {
	if f == nil {
		return
	}
	prev := p.Current()
	next := f(prev)
	if settingsEqual(prev, next) {
		return
	}
	if busy == nil {
		busy = func(bool) {}
	}
	if errText == nil {
		errText = settingsSaveError
	}
	p.apply(next)
	if p.save == nil {
		if !p.warned {
			p.warned = true
			p.toast(i18n.T(settingsToastNoService))
		}
		return
	}
	job := &settingsSave{s: next, busy: busy, errText: errText}
	if p.inFlight != nil {
		if old := p.pending; old != nil {
			old.busy(false) // superseded: never saved on its own
		}
		p.pending = job
		job.announced = true
		job.busy(true)
		return
	}
	p.start(job)
}

// restartNotice toasts when a saved setting applies at the next start.
func (p *settingsPrefs) restartNotice(prev, next model.Settings) {
	switch {
	case prev.Language != next.Language:
		p.toast(i18n.T(settingsToastLanguage))
	case prev.Renderer != next.Renderer:
		p.toast(i18n.T(settingsToastRenderer))
	}
}

// start runs job's save off the main thread.
func (p *settingsPrefs) start(job *settingsSave) {
	p.inFlight = job
	job.base = p.saved
	if !job.announced {
		job.announced = true
		job.busy(true)
	}
	parent := p.ctx()
	save, saveFrom, base := p.save, p.saveFrom, job.base
	p.spawn(func() {
		ctx, cancel := context.WithTimeout(parent, settingsSaveTimeout)
		var eff *model.Settings
		var err error
		if saveFrom != nil {
			var got model.Settings
			if got, err = saveFrom(ctx, base, job.s); err == nil {
				eff = &got
			}
		} else {
			err = save(ctx, job.s)
		}
		cancel()
		p.post(func() {
			job.eff = eff
			p.finished(job, err)
		})
	})
}

// finished ends job's save. Success makes it the saved state (and
// toasts a restart notice for language or renderer). A failure undoes the
// failed change: alone, by restoring the saved state; with a newer change
// queued, only in the fields the failed save changed and the queued change
// still holds at the failed value, so the queued change survives. The
// failure toasts the failed save's own text; the queued save starts next.
func (p *settingsPrefs) finished(job *settingsSave, err error) {
	if p.inFlight != job {
		return // stale (after a reset)
	}
	p.inFlight = nil
	job.busy(false)
	if err == nil {
		p.saved = job.s
		if job.eff != nil && !settingsEqual(*job.eff, job.s) {
			p.refused(job, *job.eff)
		}
		p.restartNotice(job.base, job.s)
	} else {
		log.Printf("settings: save: %v", err)
		if next := p.pending; next != nil {
			next.s = settingsUndo(next.s, job.base, job.s, p.saved)
		}
		cur := settingsUndo(p.Current(), job.base, job.s, p.saved)
		if !settingsEqual(p.Current(), cur) {
			p.apply(cur)
		}
		p.toast(job.errText(err))
	}
	if next := p.pending; next != nil {
		p.pending = nil
		if settingsEqual(next.s, p.saved) {
			next.busy(false) // nothing left to save
			return
		}
		p.start(next)
	}
}

// refused takes the fields the backend kept at their stored value instead
// of job's (a privacy switch the change did not make from the stored
// value): they become saved, and replace job's value in the applied
// settings and in a queued save wherever those still hold it.
func (p *settingsPrefs) refused(job *settingsSave, eff model.Settings) {
	p.saved = eff
	cur := p.Current()
	for _, i := range settingsDiff(job.s, eff) {
		if settingsFieldEqual(cur, job.s, i) {
			settingsSetField(&cur, eff, i)
		}
		if next := p.pending; next != nil && settingsFieldEqual(next.s, job.s, i) {
			settingsSetField(&next.s, eff, i)
		}
	}
	if !settingsEqual(p.Current(), cur) {
		p.apply(cur)
	}
}

// external takes settings saved elsewhere (EventSettingsChanged: the tray,
// another screen, the server's privacy settings, or our own save's echo):
// they become the saved state. Idle, they are applied. While a save runs
// or waits, they are merged field by field: a field that changed outside
// and that our change does not touch takes the outside value — in the
// applied settings and in the save that will run last, so the running
// save does not overwrite it — and a field our change touches keeps ours.
func (p *settingsPrefs) external(s model.Settings) {
	old := p.saved
	p.saved = s
	if !p.Busy() {
		if !settingsEqual(p.Current(), s) {
			p.apply(s)
		}
		return
	}
	ours := p.inFlight
	if p.pending != nil {
		ours = p.pending
	}
	merged := ours.s
	cur := p.Current()
	for _, i := range settingsDiff(old, s) {
		if settingsFieldEqual(merged, s, i) || !settingsFieldEqual(merged, old, i) {
			continue // already equal, or changed by us: ours wins
		}
		if p.inFlight != nil && settingsFieldEqual(s, p.inFlight.s, i) {
			continue // the running save's own echo (a queued change undid it)
		}
		settingsSetField(&merged, s, i)
		settingsSetField(&cur, s, i)
	}
	if settingsEqual(merged, ours.s) {
		return
	}
	if p.pending != nil {
		p.pending.s = merged
	} else {
		// Only the running save: it would write the old value back, so
		// the merged state is saved after it.
		p.pending = &settingsSave{s: merged, busy: func(bool) {}, errText: settingsSaveError, announced: true}
	}
	if !settingsEqual(p.Current(), cur) {
		p.apply(cur)
	}
}

// loaded takes the settings read at startup (as external, but only while
// nothing was changed meanwhile).
func (p *settingsPrefs) loaded(s model.Settings) {
	if p.Busy() {
		return
	}
	p.external(s)
}

// settingsEqual compares two settings (ThemeColors by content).
func settingsEqual(a, b model.Settings) bool { return reflect.DeepEqual(a, b) }

// settingsField is field i of s.
func settingsField(s model.Settings, i int) reflect.Value { return reflect.ValueOf(s).Field(i) }

// settingsFieldEqual compares field i of a and b (maps by content).
func settingsFieldEqual(a, b model.Settings, i int) bool {
	return reflect.DeepEqual(settingsField(a, i).Interface(), settingsField(b, i).Interface())
}

// settingsSetField copies field i of src into dst.
func settingsSetField(dst *model.Settings, src model.Settings, i int) {
	reflect.ValueOf(dst).Elem().Field(i).Set(reflect.ValueOf(src).Field(i))
}

// settingsDiff lists the indexes of the fields that differ between a and
// b (ThemeColors by content).
func settingsDiff(a, b model.Settings) []int {
	var out []int
	for i := range reflect.TypeFor[model.Settings]().NumField() {
		if !settingsFieldEqual(a, b, i) {
			out = append(out, i)
		}
	}
	return out
}

// settingsUndo undoes a failed change in s: every field the failed save
// changed (base → failed) that s still holds at the failed value goes
// back to saved. Fields changed since keep their newer value. Pure.
func settingsUndo(s, base, failed, saved model.Settings) model.Settings {
	for _, i := range settingsDiff(base, failed) {
		if settingsFieldEqual(s, failed, i) {
			settingsSetField(&s, saved, i)
		}
	}
	return s
}

// Save failure toasts.
const (
	settingsErrInvalid          = "That value isn't allowed"
	settingsErrOffline          = "You're offline — try again when connected"
	settingsErrUnsupported      = "Not supported on this system"
	settingsErrGeneric          = "Couldn't save the setting"
	settingsErrBlockUnknwn      = "Blocking messages from unknown accounts isn't available for this account yet"
	settingsErrAutostartForeign = "Another program's start-up entry for Whats4Linux is in the way; remove it from your autostart folder first"
)

// settingsSaveError is the toast for a failed save.
func settingsSaveError(err error) string {
	switch {
	case errors.Is(err, model.ErrInvalid):
		return i18n.T(settingsErrInvalid)
	case errors.Is(err, model.ErrUnsupported):
		return i18n.T(settingsErrUnsupported)
	case isOffline(err):
		return i18n.T(settingsErrOffline)
	}
	return i18n.T(settingsErrGeneric)
}

// isOffline reports whether err means "no connection right now": the
// capability contract's model.ErrOffline (the backend's ErrNotReady and
// its not-connected / timeout errors, the fake's offline state) or a
// deadline. Errors are never matched by text.
func isOffline(err error) bool {
	return errors.Is(err, model.ErrOffline) || errors.Is(err, context.DeadlineExceeded)
}

// settingsOffline is isOffline plus a text fallback for backend paths
// that do not wrap model.ErrOffline yet. Only M3's delete toast
// (messagemenu_delete.go) still uses it; M6 code uses isOffline.
func settingsOffline(err error) bool {
	if err == nil {
		return false
	}
	if isOffline(err) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "not ready") || strings.Contains(msg, "not connected") || strings.Contains(msg, "offline")
}

// startAtLoginSaveError is settingsSaveError for "Start at login": an
// autostart entry with our name that we did not write is never replaced
// or removed (the backend reports model.ErrNotAllowed).
func startAtLoginSaveError(err error) string {
	if errors.Is(err, model.ErrNotAllowed) {
		return i18n.T(settingsErrAutostartForeign)
	}
	return settingsSaveError(err)
}

// blockUnknownSaveError is settingsSaveError for "Block Unknown Account
// Messages": accounts without the feature report ErrUnsupported.
func blockUnknownSaveError(err error) string {
	if errors.Is(err, model.ErrUnsupported) {
		return i18n.T(settingsErrBlockUnknwn)
	}
	return settingsSaveError(err)
}

// settingsLoad reads the saved settings off the main thread at startup
// (≤ settingsPrefsLoadTimeout) and hands them to p.loaded; an error keeps
// what is applied (logged).
func (p *settingsPrefs) settingsLoad() {
	if p.svc == nil {
		return
	}
	parent, svc := p.ctx(), p.svc
	p.spawn(func() {
		ctx, cancel := context.WithTimeout(parent, settingsPrefsLoadTimeout)
		s, err := svc.LoadSettings(ctx)
		cancel()
		if err == nil {
			err = s.Validate()
		}
		if err != nil {
			if parent.Err() == nil {
				log.Printf("settings: load: %v", err)
			}
			return
		}
		p.post(func() { p.loaded(s) })
	})
}
