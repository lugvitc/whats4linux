package gtkui

// Settings → Keyboard shortcuts (React KeyBoardShortCuts.tsx listed
// WhatsApp Web's shortcuts, most of which never worked here): the
// shortcuts that exist — the registered ones and the built-in composer,
// Escape and theme keys — sorted by label.

import (
	"slices"
	"strings"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// settingsShortcut is one listed shortcut.
type settingsShortcut struct {
	label string
	keys  [][]string
}

// settingsShortcutName is the name of a registered shortcut as the list
// shows it: what the keys do, in words of the UI. ok is false for an ID
// without a name here; a test keeps every shortcut the app registers
// named (an ID read as words gave "Communities escape", "Edit cancel").
func settingsShortcutName(id string) (name string, ok bool) {
	switch id {
	case "open-settings":
		return i18n.T("Settings"), true
	case "zoom-in":
		return i18n.T("Zoom in"), true
	case "zoom-out":
		return i18n.T("Zoom out"), true
	case "zoom-reset":
		return i18n.T("Zoom reset"), true
	case "message-search":
		return i18n.T("Search messages"), true
	case "reply-cancel":
		return i18n.T("Cancel reply"), true
	case "edit-cancel":
		return i18n.T("Cancel editing"), true
	case "starred-escape":
		return i18n.T("Close starred messages"), true
	case "communities-escape":
		return i18n.T("Go back in communities"), true
	}
	return "", false
}

// settingsShortcutLabel names a registered shortcut (HumanizeID for an
// ID without a name).
func settingsShortcutLabel(id string) string {
	if name, ok := settingsShortcutName(id); ok {
		return name
	}
	return view.HumanizeID(id)
}

// settingsShortcutList is the list for the registered shortcuts and the
// built-ins under s (Enter-to-send decides the composer keys). Pure.
func settingsShortcutList(registered []Shortcut, s model.Settings) []settingsShortcut {
	send, newline := "<Control>Return", "Return"
	if s.EnterIsSend {
		send, newline = "Return", "<Shift>Return"
	}
	out := []settingsShortcut{
		{i18n.T("Send message"), view.ShortcutKeys(send)},
		{i18n.T("New line"), view.ShortcutKeys(newline)},
		{i18n.T("Close page or panel"), view.ShortcutKeys("Escape")},
		{i18n.T("Switch light and dark theme"), view.ShortcutKeys("<Control><Shift>d")},
	}
	for _, r := range registered {
		if keys := view.ShortcutKeys(r.Trigger); len(keys) > 0 {
			out = append(out, settingsShortcut{settingsShortcutLabel(r.ID), keys})
		}
	}
	slices.SortStableFunc(out, func(a, b settingsShortcut) int {
		return strings.Compare(strings.ToLower(a.label), strings.ToLower(b.label))
	})
	return out
}

func newSettingsShortcuts(sc *settingsCtx) gtk.Widgetter {
	col := newSettingsColumn("settings-shortcuts")
	fill := func(s model.Settings) {
		for c := col.FirstChild(); c != nil; c = col.FirstChild() {
			col.Remove(c)
		}
		for _, it := range settingsShortcutList(extensions.shortcuts, s) {
			row := gtk.NewBox(gtk.OrientationHorizontal, 8)
			row.AddCSSClass("settings-shortcut")
			l := gtk.NewLabel(it.label)
			l.AddCSSClass("settings-shortcut-label")
			l.SetXAlign(0)
			l.SetHExpand(true)
			l.SetWrap(true)
			row.Append(l)
			alts := gtk.NewBox(gtk.OrientationVertical, 4)
			alts.SetHAlign(gtk.AlignEnd)
			for _, k := range it.keys {
				alts.Append(newSettingsKeycaps(k))
			}
			row.Append(alts)
			col.Append(row)
		}
	}
	fill(sc.Prefs.Current())
	enter := sc.Prefs.Current().EnterIsSend
	sc.OnLeave(sc.Host.OnPrefsChanged(func(s model.Settings) {
		if s.EnterIsSend != enter {
			enter = s.EnterIsSend
			fill(s)
		}
	}))
	return col
}
