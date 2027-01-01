//go:build !race

package gtkui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/misc"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/settings"
	"github.com/lugvitc/whats4linux/internal/updater"
)

// updTestInit gives the test its own settings file, registries and a recorded
// quit, and returns the opened links.
func updTestInit(t *testing.T) (links *[]string, quits *int) {
	t.Helper()
	links = setTestIsolate(t)
	registerStartup("updates", startUpdates)
	dir := misc.ConfigDir
	misc.ConfigDir = t.TempDir()
	settings.LoadSettings()
	quits = new(int)
	prev := quitForUpdate
	quitForUpdate = func(*Host) func() { return func() { *quits++ } }
	t.Cleanup(func() {
		quitForUpdate = prev
		_ = settings.CloseSettings()
		misc.ConfigDir = dir
	})
	return links, quits
}

// updTestButtons returns the visible buttons of the section by label ("(off)"
// after an insensitive one).
func updTestButtons(u *ui) (labels []string, byLabel map[string]*gtk.Button) {
	byLabel = map[string]*gtk.Button{}
	for _, class := range []string{"themesel-save", "themesel-reset"} {
		for _, w := range setTestFind(setTestFind(setTestPage(u).body, "settings-updates")[0], class) {
			b := setTestAs[*gtk.Button](w)
			if !b.Visible() {
				continue
			}
			label := b.Label()
			byLabel[label] = b
			if !b.Sensitive() {
				label += " (off)"
			}
			labels = append(labels, label)
		}
	}
	return labels, byLabel
}

func updTestStatus(u *ui) string {
	l := setTestAs[*gtk.Label](setTestFind(setTestPage(u).body, "settings-update-status")[0])
	if !l.Visible() {
		return ""
	}
	return l.Text()
}

// stepUpd waits until the section shows the status (a part of it) and exactly
// these buttons.
func stepUpd(name, status string, buttons ...string) uiStep {
	return uiStep{name, func(u *ui) bool {
		labels, _ := updTestButtons(u)
		got := updTestStatus(u)
		return slices.Equal(labels, buttons) && strings.Contains(got, status) && (status != "" || got == "")
	}}
}

func stepUpdClick(label string) uiStep {
	return uiStep{"click " + label, func(u *ui) bool {
		_, b := updTestButtons(u)
		if b[label] == nil {
			failf("no button %q", label)
			return true
		}
		b[label].Emit("clicked")
		return true
	}}
}

func stepUpdOpen(u *ui) bool { openSettings(u.c.host()).Select("help"); return true }

func stepConfirm(title string, ok bool) []uiStep {
	return []uiStep{
		{"asks " + title, func(u *ui) bool { d := confirmOf(u); return d != nil && d.spec.Title == title }},
		{"answer", func(u *ui) bool {
			b := confirmOf(u).cancel
			if ok {
				b = confirmOf(u).confirm
			}
			b.Emit("clicked")
			return true
		}},
		{"closed", func(u *ui) bool { return confirmOf(u) == nil }},
	}
}

func TestUpdateFromSettings(t *testing.T) {
	links, quits := updTestInit(t)
	src := &fake.Updates{Step: 60 * time.Millisecond, Steps: 30}
	m := updater.NewManager(src, "0.1.0", updater.Stable)
	runUISteps(t, newExtBackend(), Options{Version: "0.1.0", Updates: m}, steps(stepLoaded,
		uiStep{"no check on its own", func(u *ui) bool { stepUpdOpen(u); return m.Snapshot().State == updater.Idle }},
		stepUpd("start", "", "Check for updates"),
		stepUpdClick("Check for updates"),
		stepUpd("found", "Version 9.9.9 is available.", "Download update", "Release notes"),
		stepUpdClick("Release notes"),
		stepUpdClick("Download update"),
		stepUpd("downloading", " of 20.0 MB", "Cancel", "Release notes"),
		uiStep{"the bar moves", func(u *ui) bool {
			bar := setTestAs[*gtk.ProgressBar](setTestFind(setTestPage(u).body, "settings-update-progress")[0])
			return bar.Visible() && bar.Fraction() > 0.1
		}},
		// Another screen and back: the same download goes on, and is shown.
		uiStep{"leave", func(u *ui) bool { setTestPage(u).Select("account"); return true }},
		uiStep{"and return", func(u *ui) bool { setTestPage(u).Select("help"); return true }},
		stepUpd("still downloading", " of 20.0 MB", "Cancel", "Release notes"),
		stepUpdClick("Cancel"),
		stepUpd("cancelled", "Version 9.9.9 is available.", "Download update", "Release notes"),
		stepUpdClick("Download update"),
		stepUpd("ready", "Restart Whats4Linux to use it.", "Restart now", "Release notes"),
		uiStep{"never quits by itself", func(*ui) bool {
			if *quits != 0 {
				failf("quit without a click")
			}
			src.Err = errors.New("read-only folder")
			return true
		}},
		stepUpdClick("Restart now"),
		stepUpd("failed", "Couldn't install the update.", "Restart now", "Release notes"),
		stepUpdClick("Restart now"),
		stepUpd("restarting", "Restarting…", "Restart now (off)", "Release notes"),
		uiStep{"quits", func(*ui) bool { return *quits == 1 }},
	)...)
	if !slices.Equal(*links, []string{"https://github.com/lugvitc/whats4linux/releases"}) {
		t.Errorf("opened %q", *links)
	}
}

// The bar is ours alone, whatever the system's theme paints, and Cancel does
// not look like the thing to do.
func TestUpdateProgressLook(t *testing.T) {
	updTestInit(t)
	themeLeakProbe(t, "progressbar > trough { border: 1px solid "+themeLeakColor+"; box-shadow: inset 0 0 0 1px "+themeLeakColor+"; }"+
		"progressbar > trough > progress { border: 1px solid "+themeLeakColor+"; box-shadow: inset 0 0 0 1px "+themeLeakColor+"; background-image: none; }")
	m := updater.NewManager(&fake.Updates{Step: 100 * time.Millisecond, Steps: 30}, "0.1.0", updater.Stable)
	primary := func(name, label string, want bool) uiStep {
		return uiStep{name, func(u *ui) bool {
			_, b := updTestButtons(u)
			return b[label] != nil && b[label].HasCSSClass("themesel-save") == want && b[label].HasCSSClass("themesel-reset") != want
		}}
	}
	runUISteps(t, newExtBackend(), Options{Version: "0.1.0", Updates: m}, steps(stepLoaded,
		uiStep{"open", stepUpdOpen}, stepUpdClick("Check for updates"),
		primary("found", "Download update", true), stepUpdClick("Download update"),
		primary("downloading", "Cancel", false), stepSettled(30),
		uiStep{"paint", func(u *ui) bool {
			p, err := paintedNRGBA(setTestFind(setTestPage(u).body, "settings-update-progress")[0], t.TempDir())
			if err != nil {
				return false // between two frames: the bar moves all the time
			}
			if n := p.leak(); n != 0 {
				failf("%d pixels of the system's theme", n)
			}
			return true
		}},
		primary("ready", "Restart now", true),
	)...)
}

// A failed check is explained, also after leaving the page.
func TestUpdateErrorStays(t *testing.T) {
	updTestInit(t)
	src := &fake.Updates{Err: errors.New("dial tcp")}
	m := updater.NewManager(src, "0.1.0", updater.Stable)
	runUISteps(t, newExtBackend(), Options{Updates: m}, steps(stepLoaded,
		uiStep{"open", stepUpdOpen},
		stepUpdClick("Check for updates"),
		stepUpd("explained", "Couldn't reach GitHub.", "Check for updates"),
		uiStep{"leave", func(u *ui) bool { setTestPage(u).Select("account"); return true }},
		uiStep{"and return", func(u *ui) bool { setTestPage(u).Select("help"); return true }},
		stepUpd("still there", "Couldn't reach GitHub.", "Check for updates"),
		stepUpdClick("Check for updates"),
		stepUpd("works again", "9.9.9 is available", "Download update", "Release notes"),
	)...)
}

// A nightly build follows its own channel, and is warned before it goes back.
func TestUpdateChannel(t *testing.T) {
	updTestInit(t)
	m := updater.NewManager(&oldStable{}, "2027.01.01.130", updater.Nightly)
	pick := func(i uint) uiStep {
		return uiStep{"pick channel", func(u *ui) bool { setTestDropdowns(setTestPage(u))[0].SetSelected(i); return true }}
	}
	seq := steps(stepLoaded,
		uiStep{"open", stepUpdOpen},
		uiStep{"follows its build", func(u *ui) bool {
			return setTestDropdowns(setTestPage(u))[0].Selected() == 1 && settings.UpdateChannel() == ""
		}},
		pick(0),
		uiStep{"saved", func(*ui) bool {
			return settings.UpdateChannel() == "stable" && m.Snapshot().Channel == updater.Stable
		}},
		stepUpdClick("Check for updates"),
		stepUpd("older", "older than the version you use now", "Download older version", "Release notes"),
		stepUpdClick("Download older version"))
	seq = append(seq, stepConfirm("Go back to an older version?", false)...)
	seq = append(seq,
		uiStep{"nothing happened", func(*ui) bool { return m.Snapshot().State == updater.Available }},
		stepUpdClick("Download older version"))
	seq = append(seq, stepConfirm("Go back to an older version?", true)...)
	seq = append(seq,
		stepUpd("downloaded", "0.1.0 is ready", "Restart now", "Release notes"),
		pick(1),
		stepUpd("the other channel again", "", "Check for updates"))
	runUISteps(t, newExtBackend(), Options{Updates: m}, seq...)
}

// oldStable has a stable release from before the running nightly build.
type oldStable struct{ fake.Updates }

func (o *oldStable) Latest(_ context.Context, ch updater.Channel) (updater.Release, error) {
	return updater.Release{Channel: ch, Version: "0.1.0", Page: "https://x", Published: time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)}, nil
}

func TestUpdatePackagedBuild(t *testing.T) {
	links, _ := updTestInit(t)
	if err := settings.SetUpdateChannel("nightly"); err != nil { // from an AppImage used before
		t.Fatal(err)
	}
	m := updater.NewManager(&fake.Updates{Packaged: true}, "0.1.0", updater.Stable)
	runUISteps(t, newExtBackend(), Options{Updates: m}, steps(stepLoaded,
		uiStep{"open", stepUpdOpen},
		uiStep{"no channel to choose", func(u *ui) bool {
			return len(setTestDropdowns(setTestPage(u))) == 0 && m.Snapshot().Channel == updater.Stable
		}},
		stepUpdClick("Check for updates"),
		stepUpd("package manager", "with your package manager", "Open release page"),
		stepUpdClick("Open release page"),
	)...)
	if len(*links) != 1 {
		t.Errorf("opened %q", *links)
	}
}

// The daily check, its switch, and the message after a failed update.
func TestUpdateAutomatic(t *testing.T) {
	updTestInit(t)
	src := &restoredSource{}
	m := updater.NewManager(src, "0.1.0", updater.Stable)
	runUISteps(t, newExtBackend(), Options{Updates: m, AutoUpdateCheck: true}, steps(stepLoaded,
		uiStep{"told that the old version is back", func(u *ui) bool { return strings.Contains(toast(u), "previous version is back") }},
		uiStep{"switch it off", func(u *ui) bool {
			stepUpdOpen(u)
			sw := setTestSwitches(setTestPage(u))
			if len(sw) != 1 || !sw[0].Active() {
				failf("switches %d", len(sw))
				return true
			}
			sw[0].SetActive(false)
			return true
		}},
		uiStep{"saved", func(*ui) bool { return !settings.AutoCheckUpdates() }},
		uiStep{"on again", func(u *ui) bool { setTestSwitches(setTestPage(u))[0].SetActive(true); return true }},
		uiStep{"saved too", func(*ui) bool { return settings.AutoCheckUpdates() }},
		uiStep{"found on its own", func(u *ui) bool {
			return strings.Contains(toast(u), "9.9.9 is available") && !settings.LastUpdateCheck().IsZero()
		}},
	)...)
}

type restoredSource struct{ fake.Updates }

func (*restoredSource) Started() bool { return true }

// Restarting would end a call: it asks first.
func TestUpdateDuringCall(t *testing.T) {
	_, quits := updTestInit(t)
	m := updater.NewManager(&fake.Updates{}, "0.1.0", updater.Stable)
	m.Check(t.Context())
	m.Download(t.Context())
	seq := steps(stepLoaded,
		uiStep{"open", func(u *ui) bool {
			callCtlOf(u.c.host()).call = model.Call{ID: "c", State: model.CallStateActive}
			return stepUpdOpen(u)
		}},
		stepUpd("ready", "9.9.9 is ready", "Restart now", "Release notes"),
		stepUpdClick("Restart now"))
	seq = append(seq, stepConfirm("Restart during your call?", false)...)
	seq = append(seq, stepUpd("still there", "9.9.9 is ready", "Restart now", "Release notes"), stepUpdClick("Restart now"))
	seq = append(seq, stepConfirm("Restart during your call?", true)...)
	seq = append(seq, uiStep{"quits", func(*ui) bool { return *quits == 1 }})
	runUISteps(t, newExtBackend(), Options{Updates: m}, seq...)
}

// A build without an updater (local builds, tests) has no section.
func TestNoUpdates(t *testing.T) {
	updTestInit(t)
	runUISteps(t, newExtBackend(), Options{}, steps(stepLoaded,
		uiStep{"open", stepUpdOpen},
		uiStep{"no section", func(u *ui) bool { return len(setTestFind(setTestPage(u).body, "settings-updates")) == 0 }},
	)...)
	startUpdates(&Host{})
	startUpdates(nil)
}
