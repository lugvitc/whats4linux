package gtkui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

const maxCustomSoundBytes = 10 << 20

var (
	customSoundFileMu       sync.Mutex
	settingsSoundChooseFile = chooseSoundFile
	settingsSoundPreview    = playSoundPreview
)

func settingsSoundChoiceRow(id, title string, values, labels []string, get func(model.Settings) string, set func(*model.Settings, string), getPath func(model.Settings) string, setPath func(*model.Settings, string), kind soundKind) settingsRow {
	return settingsRow{ID: id, Title: title, Keywords: labels, New: func(sc *settingsCtx) gtk.Widgetter {
		index := func(s model.Settings) int { return slices.Index(values, get(s)) }
		var chooseFile func()
		var dropdown *settingsDropdown
		dropdown = sc.dropdown(title, labels, index, func(s *model.Settings, i int) {
			value := values[i]
			if value == model.SoundPresetCustom && getPath(*s) == "" {
				dropdown.Set(index(sc.Prefs.Current()))
				chooseFile()
				return
			}
			set(s, value)
		})

		row := gtk.NewBox(gtk.OrientationHorizontal, 8)
		gtk.BaseWidget(dropdown.Widget()).SetHExpand(true)
		row.Append(dropdown.Widget())
		preview := gtk.NewButtonFromIconName("audio-volume-high-symbolic")
		preview.AddCSSClass("flat")
		preview.AddCSSClass("settings-sound-preview")
		preview.SetTooltipText(i18n.T("Preview sound"))
		setAccessibleLabel(preview, i18n.T("Preview sound"))
		preview.ConnectClicked(func() { previewSelectedSound(sc.Host, kind) })
		row.Append(preview)

		customLabel := gtk.NewLabel("")
		customLabel.SetXAlign(0)
		customLabel.SetWrap(true)
		customLabel.AddCSSClass("settings-sound-file-label")
		updateCustomLabel := func(s model.Settings) {
			path := getPath(s)
			if path == "" {
				customLabel.SetText(i18n.T("No custom sound selected"))
				return
			}
			customLabel.SetText(i18n.Tf("Custom sound available: %s", filepath.Base(path)))
		}
		updateCustomLabel(sc.Prefs.Current())
		stop := sc.Host.OnPrefsChanged(updateCustomLabel)
		sc.OnLeave(stop)

		choose := gtk.NewButtonWithLabel(i18n.T("Choose audio file…"))
		choose.AddCSSClass("settings-sound-choose")
		chooseFile = func() {
			settingsSoundChooseFile(sc.Host, func(source string) {
				if source == "" {
					sc.Prefs.toast(i18n.T("Choose a local audio file."))
					return
				}
				go func() {
					path, err := storeCustomSound(source)
					hostPost(sc.Host)(func() {
						if err != nil {
							sc.Prefs.toast(i18n.T("Couldn’t add this sound. Choose WAV, OGG, MP3, FLAC, M4A or AAC up to 10 MB."))
							return
						}
						sc.Prefs.Update(func(s model.Settings) model.Settings {
							set(&s, model.SoundPresetCustom)
							setPath(&s, path)
							return s
						}, nil)
					})
				}()
			})
		}
		choose.ConnectClicked(chooseFile)

		body := gtk.NewBox(gtk.OrientationVertical, 8)
		body.Append(row)
		body.Append(customLabel)
		body.Append(choose)
		return body
	}}
}

func previewSelectedSound(h *Host, k soundKind) {
	sound, path := selectedSound(h, k)
	settingsSoundPreview(h, sound, path)
}

func chooseSoundFile(h *Host, done func(string)) {
	dialog := gtk.NewFileDialog()
	dialog.SetTitle(i18n.T("Choose audio file"))
	filter := gtk.NewFileFilter()
	filter.AddMIMEType("audio/*")
	filter.SetName(i18n.T("Audio files"))
	filters := gio.NewListStore(gtk.GTypeFileFilter)
	filters.Append(filter.Object)
	dialog.SetFilters(filters)
	dialog.SetDefaultFilter(filter)
	dialog.Open(context.Background(), h.Window(), func(res gio.AsyncResulter) {
		file, err := dialog.OpenFinish(res)
		if err != nil || file == nil {
			return
		}
		go func() {
			paths := gfilePaths([]*gio.File{file})
			hostPost(h)(func() { done(paths[0]) })
		}()
	})
}

func storeCustomSound(source string) (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("custom sound config dir: %w", err)
	}
	if err := os.MkdirAll(base, 0o700); err != nil {
		return "", fmt.Errorf("custom sound config dir: %w", err)
	}
	app := filepath.Join(base, "whats4linux")
	dir := filepath.Join(app, "sounds")
	for _, d := range []string{app, dir} {
		st, err := os.Lstat(d)
		switch {
		case errors.Is(err, os.ErrNotExist):
			if err := os.Mkdir(d, 0o700); err != nil {
				return "", fmt.Errorf("custom sound: %w", err)
			}
		case err != nil:
			return "", fmt.Errorf("custom sound: %w", err)
		case !st.IsDir():
			return "", fmt.Errorf("custom sound: %s is not a plain directory", d)
		}
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return "", fmt.Errorf("custom sound: %w", err)
	}
	return storeCustomSoundIn(source, dir)
}

func storeCustomSoundIn(source, dir string) (string, error) {
	ext := strings.ToLower(filepath.Ext(source))
	switch ext {
	case ".wav", ".ogg", ".mp3", ".flac", ".m4a", ".aac":
	default:
		return "", fmt.Errorf("custom sound: unsupported extension %q", ext)
	}
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
		if err != nil {
			return "", fmt.Errorf("custom sound directory: %w", err)
		}
		return "", fmt.Errorf("custom sound directory is not a plain directory")
	}
	in, err := os.Open(source)
	if err != nil {
		return "", fmt.Errorf("open custom sound: %w", err)
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return "", fmt.Errorf("stat custom sound: %w", err)
	}
	if !st.Mode().IsRegular() || st.Size() == 0 || st.Size() > maxCustomSoundBytes {
		return "", fmt.Errorf("custom sound must be a regular file no larger than %d bytes", maxCustomSoundBytes)
	}
	tmp, err := os.CreateTemp(dir, ".sound-*")
	if err != nil {
		return "", fmt.Errorf("create custom sound: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	hash := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(tmp, hash), io.LimitReader(in, maxCustomSoundBytes+1))
	if copyErr == nil && n > maxCustomSoundBytes {
		copyErr = fmt.Errorf("custom sound exceeds %d bytes", maxCustomSoundBytes)
	}
	if copyErr == nil {
		copyErr = tmp.Sync()
	}
	if closeErr := tmp.Close(); copyErr == nil {
		copyErr = closeErr
	}
	if copyErr != nil {
		return "", fmt.Errorf("copy custom sound: %w", copyErr)
	}
	customDir := filepath.Join(dir, "sound-"+hex.EncodeToString(hash.Sum(nil)))
	customSoundFileMu.Lock()
	defer customSoundFileMu.Unlock()
	if err := os.Mkdir(customDir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", fmt.Errorf("create custom sound directory: %w", err)
	}
	customDirInfo, err := os.Lstat(customDir)
	if err != nil || !customDirInfo.IsDir() {
		if err != nil {
			return "", fmt.Errorf("inspect custom sound directory: %w", err)
		}
		return "", fmt.Errorf("custom sound directory is not a plain directory")
	}
	if err := os.Chmod(customDir, 0o700); err != nil {
		return "", fmt.Errorf("protect custom sound directory: %w", err)
	}
	dst := filepath.Join(customDir, filepath.Base(source))
	if existing, err := os.Lstat(dst); err == nil {
		if !existing.Mode().IsRegular() || existing.Size() != n {
			return "", fmt.Errorf("custom sound destination is not a matching regular file")
		}
		if err := os.Chmod(dst, 0o600); err != nil {
			return "", fmt.Errorf("protect custom sound: %w", err)
		}
		return dst, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("inspect custom sound destination: %w", err)
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return "", fmt.Errorf("save custom sound: %w", err)
	}
	return dst, nil
}
