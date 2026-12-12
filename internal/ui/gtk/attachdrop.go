package gtkui

import (
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// Drag-and-drop onto the timeline or the composer (React had none; built
// the WhatsApp Web way): a dropped file is staged like a picked one (the
// first one that can be sent; several toast that only one is taken, a
// folder toasts that folders can't be sent), a dropped picture like a
// pasted one. The chat area shows a dashed green outline while a drag is
// over it. Nothing is accepted without an open chat or a media service.

// dropActiveClass highlights the chat area during a drag.
const dropActiveClass = "drop-active"

// attachDropStartup adds the drop targets.
func attachDropStartup(h *Host) {
	if a := h.ChatArea(); a != nil {
		addAttachDropTarget(h, a)
	}
	if v := h.ComposerView(); v != nil {
		addAttachDropTarget(h, gtk.BaseWidget(v))
	}
}

// addAttachDropTarget accepts files and pictures on w.
func addAttachDropTarget(h *Host, w *gtk.Widget) {
	dt := gtk.NewDropTarget(coreglib.TypeInvalid, gdk.ActionCopy)
	dt.SetGTypes([]coreglib.Type{gdk.GTypeFileList, gdk.GTypeTexture})
	dt.SetPropagationPhase(gtk.PhaseCapture)
	dt.ConnectEnter(func(_, _ float64) gdk.DragAction {
		if !attachDropAllowed(h) {
			return 0
		}
		setDropActive(h, true)
		return gdk.ActionCopy
	})
	dt.ConnectMotion(func(_, _ float64) gdk.DragAction {
		if !attachDropAllowed(h) {
			return 0
		}
		return gdk.ActionCopy
	})
	dt.ConnectLeave(func() { setDropActive(h, false) })
	dt.ConnectDrop(func(val *coreglib.Value, _, _ float64) bool {
		setDropActive(h, false)
		return attachDropValue(h, val)
	})
	w.AddController(dt)
}

// attachDropAllowed: a chat is open that accepts an attachment now.
func attachDropAllowed(h *Host) bool {
	c := attachCtlOf(h)
	return c != nil && c.CanStage(c.Open())
}

// setDropActive toggles the chat area's drop highlight.
func setDropActive(h *Host, on bool) {
	a := h.ChatArea()
	if a == nil {
		return
	}
	if on {
		a.AddCSSClass(dropActiveClass)
	} else {
		a.RemoveCSSClass(dropActiveClass)
	}
}

// attachDropValue handles a dropped GValue (a GdkFileList or a texture).
func attachDropValue(h *Host, val *coreglib.Value) bool {
	if val == nil {
		return false
	}
	gv := val.GoValue()
	if o, ok := gv.(*coreglib.Object); ok && o != nil {
		gv = o.Cast() // a value typed as a plain GObject
	}
	switch v := gv.(type) {
	case *gdk.FileList:
		return attachDropFiles(h, fileListFiles(v))
	case gdk.Texturer:
		return attachDropTexture(h, v)
	}
	return false
}

// attachDropFiles stages the first sendable file of files in the open
// chat (their paths are resolved off the main thread; non-local files
// have none).
func attachDropFiles(h *Host, files []*gio.File) bool {
	c := attachCtlOf(h)
	if c == nil || len(files) == 0 || !c.CanStage(c.Open()) {
		return false
	}
	c.StageResolved(c.Open(), func() []string { return gfilePaths(files) }, false)
	return true
}

// attachDropTexture stages a dropped picture in the open chat.
func attachDropTexture(h *Host, tex gdk.Texturer) bool {
	c := attachCtlOf(h)
	if c == nil || tex == nil || !c.CanStage(c.Open()) {
		return false
	}
	attachStageTexture(h, c.Open(), tex)
	return true
}
