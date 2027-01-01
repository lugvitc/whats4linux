package gtkui

// The sounds that can be chosen in Settings → Notifications: one of ours, or a
// file of the user's own. Such a file is copied to
// <config>/whats4linux/sounds/<call|message>-<SHA-256>/<its name>, so that it
// still plays when the original is moved, and a new file always has a new path.
// The settings have what follows sounds/: the folders above may change.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/misc"
	"github.com/lugvitc/whats4linux/internal/model"
)

const maxCustomSoundBytes = 10 << 20

// customSoundTypes are the files that can be chosen (every package has the
// decoders).
var customSoundTypes = []string{"wav", "ogg", "oga", "opus", "mp3", "flac", "m4a", "aac"}

var customSoundMu sync.Mutex // one file is stored at a time

// errCustomSoundType refuses a file that is no sound, or too large.
var errCustomSoundType = fmt.Errorf("not a sound of 1 to %d bytes", maxCustomSoundBytes)

// Seams (tests replace them).
var (
	settingsSoundChooseFile = chooseSoundFile
	settingsSoundPreview    = previewSound
	settingsSoundStopped    = func() { sounds.stopPreview() }
)

// settingsSound is a sound that can be chosen.
type settingsSound struct {
	kind   soundKind // soundRing or soundIncoming
	dir    string    // what the directory of its file starts with
	values []string  // the names in the settings; labels are for the user
	labels []string
	fields func(*model.Settings) (name, file *string)
}

// in gives the chosen name and file.
func (c settingsSound) in(s model.Settings) (name, file string) {
	n, f := c.fields(&s)
	return *n, *f
}

// settingsSoundRow lets the user choose c from a list, and hear it. Below it is
// their own file, while it is what they chose.
func settingsSoundRow(id, title string, c settingsSound) settingsRow {
	return settingsRow{ID: id, Title: title, Keywords: c.labels, New: func(sc *settingsCtx) gtk.Widgetter {
		r := &settingsSoundChoice{settingsSound: c, sc: sc}
		return r.build(title)
	}}
}

// settingsSoundChoice is the row of settingsSoundRow.
type settingsSoundChoice struct {
	settingsSound
	sc     *settingsCtx
	dd     *settingsDropdown
	own    *gtk.Box // the user's file
	file   *gtk.Label
	choose *gtk.Button
	left   bool // the page is gone
}

func (r *settingsSoundChoice) build(title string) gtk.Widgetter {
	r.dd = newSettingsDropdown(title, r.labels, 0, r.pick)
	gtk.BaseWidget(r.dd.Widget()).SetHExpand(true)

	play := gtk.NewButtonFromIconName("audio-volume-high-symbolic")
	play.AddCSSClass("settings-sound-preview")
	play.SetVAlign(gtk.AlignEnd) // beside the list, not its title
	play.SetTooltipText(i18n.T("Play sound"))
	setAccessibleLabel(play, i18n.T("Play sound")+": "+title)
	play.ConnectClicked(r.preview)

	top := gtk.NewBox(gtk.OrientationHorizontal, 8)
	top.Append(r.dd.Widget())
	top.Append(play)

	r.file = gtk.NewLabel("")
	r.file.AddCSSClass("settings-row-desc")
	r.file.AddCSSClass("settings-sound-file")
	r.file.SetXAlign(0)
	r.file.SetHExpand(true)
	r.file.SetEllipsize(pango.EllipsizeMiddle)
	r.choose = gtk.NewButtonWithLabel(i18n.T("Change…"))
	r.choose.AddCSSClass("settings-cancel") // the look of a secondary button
	r.choose.AddCSSClass("settings-sound-choose")
	setAccessibleLabel(r.choose, i18n.T("Choose a sound file")+": "+title)
	r.choose.ConnectClicked(r.chooseFile)
	r.own = gtk.NewBox(gtk.OrientationHorizontal, 8)
	r.own.Append(r.file)
	r.own.Append(r.choose)

	body := gtk.NewBox(gtk.OrientationVertical, 8)
	body.Append(top)
	body.Append(r.own)
	r.show(r.sc.Prefs.Current())
	r.sc.OnLeave(r.sc.Host.OnPrefsChanged(r.show))
	r.sc.OnLeave(func() {
		r.left = true
		settingsSoundStopped()
	})
	return body
}

// show shows what s has chosen.
func (r *settingsSoundChoice) show(s model.Settings) {
	name, file := r.in(s)
	r.dd.Set(slices.Index(r.values, name))
	r.own.SetVisible(name == model.SoundPresetCustom)
	if file != "" {
		r.file.SetText(filepath.Base(file))
		r.file.SetTooltipText(filepath.Base(file))
	}
}

// pick is a choice in the list. The user's own file is chosen first if there is
// none yet.
func (r *settingsSoundChoice) pick(i int) {
	cur := r.sc.Prefs.Current()
	if _, file := r.in(cur); r.values[i] == model.SoundPresetCustom && file == "" {
		r.show(cur)
		r.chooseFile()
		return
	}
	r.sc.Prefs.Update(func(s model.Settings) model.Settings {
		name, _ := r.fields(&s)
		*name = r.values[i]
		return s
	}, nil)
}

// preview plays what is chosen.
func (r *settingsSoundChoice) preview() {
	kind, path := selectedSound(r.sc.Prefs.Current(), r.kind)
	settingsSoundPreview(r.sc.Host, kind, path, func() { r.sc.Prefs.toast(i18n.T("Couldn't play this sound")) })
}

// chooseFile lets the user choose a file of their own, stores it and plays it,
// if they are still here and no call rings: they hear at once whether it is the
// right one.
func (r *settingsSoundChoice) chooseFile() {
	h := r.sc.Host
	settingsSoundChooseFile(h, func(source string) {
		if source == "" {
			r.sc.Prefs.toast(i18n.T("Choose a file on this computer"))
			return
		}
		_, before := r.in(r.sc.Prefs.Current())
		r.choose.SetSensitive(false)
		go func() {
			stored, err := storeCustomSound(source, r.dir, before)
			hostPost(h)(func() {
				r.choose.SetSensitive(true)
				if err != nil {
					log.Printf("custom sound: %v", customSoundCause(err))
					msg := i18n.T("Couldn't save this sound")
					if errors.Is(err, errCustomSoundType) {
						msg = i18n.T("Choose a WAV, OGG, Opus, MP3, FLAC, M4A or AAC file of up to 10 MB")
					}
					r.sc.Prefs.toast(msg)
					return
				}
				r.sc.Prefs.Update(func(s model.Settings) model.Settings {
					name, file := r.fields(&s)
					*name, *file = model.SoundPresetCustom, stored
					return s
				}, nil)
				if !r.left && !soundLoops() {
					r.preview()
				}
			})
		}()
	})
}

// customSoundCause is what went wrong, without the names of files, for the log.
func customSoundCause(err error) error {
	for e := errors.Unwrap(err); e != nil; e = errors.Unwrap(err) {
		err = e
	}
	return err
}

// chooseSoundFile opens the file dialog; done gets the path, "" when the file is
// not on this computer. Nothing happens when the user closes it.
func chooseSoundFile(h *Host, done func(string)) {
	dialog := gtk.NewFileDialog()
	dialog.SetModal(true)
	dialog.SetTitle(i18n.T("Choose a sound file"))
	filter := gtk.NewFileFilter()
	for _, ext := range customSoundTypes { // Windows' own dialog knows no MIME types
		filter.AddSuffix(ext)
	}
	filter.SetName(i18n.T("Sound files"))
	filters := gio.NewListStore(gtk.GTypeFileFilter)
	filters.Append(filter.Object)
	dialog.SetFilters(filters)
	dialog.SetDefaultFilter(filter)
	dialog.Open(context.Background(), h.Window(), func(res gio.AsyncResulter) {
		file, err := dialog.OpenFinish(res)
		if err != nil || file == nil {
			return
		}
		go func() { // a GVfs location can block
			paths := gfilePaths([]*gio.File{file})
			hostPost(h)(func() { done(paths[0]) })
		}()
	})
}

// customSoundPath is where file of the settings is.
func customSoundPath(file string) string {
	return filepath.Join(misc.ConfigDir, "sounds", filepath.FromSlash(file))
}

// storeCustomSound copies source for the sound named kind ("call", "message")
// into the user's configuration and gives its name for the settings. before is
// the one in the settings: it stays until the next one, as the settings may
// still fail to be saved.
func storeCustomSound(source, kind, before string) (string, error) {
	customSoundMu.Lock()
	defer customSoundMu.Unlock()
	if misc.ConfigDir == "" {
		return "", errors.New("no configuration folder")
	}
	data, err := readCustomSound(source)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	own := kind + "-" + hex.EncodeToString(sum[:])
	// The settings file holds text only.
	stored := own + "/" + strings.ToValidUTF8(filepath.Base(source), "_")
	path := customSoundPath(stored)
	if err := misc.EnsurePrivateDir(filepath.Dir(path)); err != nil {
		return "", err
	}
	// Windows does not replace a file that is still open, as it may be after it
	// was played.
	if old, err := readCustomSound(path); err != nil || !bytes.Equal(old, data) {
		if err := writeFileAtomic(path, data); err != nil {
			return "", err
		}
	}
	entries, _ := os.ReadDir(customSoundPath(""))
	for _, e := range entries { // best effort: the next file tries again
		if n := e.Name(); strings.HasPrefix(n, kind+"-") && n != own && !strings.HasPrefix(before, n+"/") {
			_ = os.RemoveAll(customSoundPath(n))
		}
	}
	return stored, nil
}

// readCustomSound reads a file that may be a sound.
func readCustomSound(source string) ([]byte, error) {
	if !slices.Contains(customSoundTypes, strings.ToLower(strings.TrimPrefix(filepath.Ext(source), "."))) {
		return nil, errCustomSoundType
	}
	// Before it is opened: opening a pipe would wait for its other end.
	if st, err := os.Stat(source); err != nil {
		return nil, err
	} else if !st.Mode().IsRegular() {
		return nil, errCustomSoundType
	}
	in, err := os.Open(source)
	if err != nil {
		return nil, err
	}
	defer in.Close()
	data, err := io.ReadAll(io.LimitReader(in, maxCustomSoundBytes+1))
	if err == nil && (len(data) == 0 || len(data) > maxCustomSoundBytes) {
		err = errCustomSoundType
	}
	return data, err
}
