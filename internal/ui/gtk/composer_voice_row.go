package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/voip"
)

// listVoiceSources lists the machine's sound devices for the recording
// source menu. A variable: tests have a list of their own, the menu
// would be as long as the machine's otherwise.
var listVoiceSources = voip.ListAudioDevices

// The measures of a row of the recording source menu: those of a row of
// the app's other menus (composerslots.go, message-features-menu.css).
const (
	voiceSourceIcon = 20 // side of the microphone and of the check mark
	voiceSourceGap  = 12 // between the icon, the name and the check mark
)

// voiceSourceRow is a row of the recording source menu: the device's
// name and, on the source in use, a check mark. The caller connects the
// click.
func voiceSourceRow(name string, active bool) *gtk.Button {
	row := gtk.NewButton()
	row.AddCSSClass("voice-source-row")
	body := gtk.NewBox(gtk.OrientationHorizontal, voiceSourceGap)
	body.Append(newIcon(iconMic, voiceSourceIcon, "voice-source-icon"))
	label := gtk.NewLabel(name)
	label.SetXAlign(0)
	label.SetHExpand(true)
	label.SetEllipsize(pango.EllipsizeEnd)
	body.Append(label)
	if active {
		body.Append(newIcon(iconCallCheck, voiceSourceIcon, "voice-source-check"))
		row.AddCSSClass("active")
	}
	row.SetChild(body)
	setAccessibleLabel(row, name)
	return row
}
