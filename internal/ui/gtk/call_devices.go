package gtkui

// Audio device pickers of the call overlay (React CallOverlay.tsx
// DeviceList): "Output" then "Input", each entry a radio button with a
// check mark. Listing and switching run off the main thread; a failed
// switch reverts the selection with a toast; a failed listing (no sound
// server, permission denied) says so in place of the lists.

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// callDevicesTimeout bounds one ListAudioDevices.
const callDevicesTimeout = 5 * time.Second

// errCallsUnavailable: the backend has no CallService.
var errCallsUnavailable = errors.New("calls are not available")

// iconCallCheck is React's CheckIcon.
var iconCallCheck = iconDef{24, "M9.55 18.2 3.65 12.3l1.4-1.4 4.5 4.5 9.4-9.4 1.4 1.4z"}

// loadCallDevices lists the audio devices off the main thread (bounded by
// callDevicesTimeout) and calls done on the main thread.
func loadCallDevices(h *Host, done func(model.AudioDevices, error)) {
	cs := callService(h)
	if cs == nil {
		hostPost(h)(func() { done(model.AudioDevices{}, errCallsUnavailable) })
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(callCtx(h), callDevicesTimeout)
		d, err := cs.ListAudioDevices(ctx)
		cancel()
		hostPost(h)(func() { done(d, err) })
	}()
}

// callDeviceList is one titled list ("Output" or "Input").
type callDeviceList struct {
	root  *gtk.Box
	items *gtk.Box
	rows  []callDeviceRow
	btns  []*gtk.Button
	input bool
}

func newCallDeviceList(title string, input bool) *callDeviceList {
	l := &callDeviceList{input: input}
	l.root = gtk.NewBox(gtk.OrientationVertical, 0)
	l.root.AddCSSClass("call-device-list")
	head := gtk.NewLabel(title)
	head.AddCSSClass("call-device-title")
	head.SetXAlign(0)
	l.items = gtk.NewBox(gtk.OrientationVertical, 0)
	setAccessibleLabel(l.items, title)
	l.root.Append(head)
	l.root.Append(l.items)
	return l
}

// set shows rows; pick is called with a row's ID when it is clicked.
// Buttons are reused when the IDs are unchanged (focus stays put).
func (l *callDeviceList) set(rows []callDeviceRow, sensitive bool, pick func(input bool, id string)) {
	same := len(rows) == len(l.rows)
	for i := 0; same && i < len(rows); i++ {
		same = rows[i].ID == l.rows[i].ID && rows[i].Label == l.rows[i].Label
	}
	if !same {
		for _, b := range l.btns {
			l.items.Remove(b)
		}
		l.btns = nil
		for _, r := range rows {
			b := callNewRadioButton()
			b.AddCSSClass("call-device")
			box := gtk.NewBox(gtk.OrientationHorizontal, 8)
			box.Append(newIcon(iconCallCheck, 14, "call-device-check"))
			lbl := gtk.NewLabel(r.Label)
			lbl.SetXAlign(0)
			lbl.SetEllipsize(pango.EllipsizeEnd)
			lbl.SetHExpand(true)
			box.Append(lbl)
			b.SetChild(box)
			b.SetTooltipText(r.Label)
			setAccessibleLabel(b, r.Label)
			id := r.ID
			b.ConnectClicked(func() { pick(l.input, id) })
			l.items.Append(b)
			l.btns = append(l.btns, b)
		}
	}
	l.rows = rows
	for i, r := range rows {
		b := l.btns[i]
		setClass(&b.Widget, "active", r.Active)
		callA11yChecked(b, r.Active)
		b.SetSensitive(sensitive)
	}
}

// activeID is the ID of the active row ("" without rows).
func (l *callDeviceList) activeID() string {
	for _, r := range l.rows {
		if r.Active {
			return r.ID
		}
	}
	return ""
}

// callDevicePanel is the revealer content: both lists and a status line.
type callDevicePanel struct {
	o       *callOverlay
	root    *gtk.Box
	scroll  *gtk.ScrolledWindow
	outputs *callDeviceList
	inputs  *callDeviceList
	cameras *callCameraPicker
	status  *gtk.Label

	devs    model.AudioDevices
	loaded  bool   // devs came from the backend
	err     error  // the last listing failed
	listGen uint64 // drops stale listings
	selGen  uint64 // drops stale switches
	setting bool   // a switch is in flight
	sel     [2]string
}

func newCallDevicePanel(o *callOverlay) *callDevicePanel {
	p := &callDevicePanel{o: o}
	p.outputs = newCallDeviceList(i18n.T("Output"), false)
	p.inputs = newCallDeviceList(i18n.T("Input"), true)
	p.cameras = newCallCameraPicker(o.h)
	lists := gtk.NewBox(gtk.OrientationVertical, 0)
	lists.Append(p.outputs.root)
	lists.Append(p.inputs.root)
	lists.Append(p.cameras.list.root)
	p.scroll = gtk.NewScrolledWindow()
	p.scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	p.scroll.SetPropagateNaturalHeight(true)
	p.scroll.SetMaxContentHeight(224) // React max-h-56
	p.scroll.SetChild(lists)
	p.status = gtk.NewLabel("")
	p.status.AddCSSClass("call-device-status")
	p.status.SetXAlign(0)
	p.status.SetWrap(true)
	p.root = gtk.NewBox(gtk.OrientationVertical, 0)
	p.root.AddCSSClass("call-devices")
	p.root.Append(p.status)
	p.root.Append(p.scroll)
	p.render()
	return p
}

// load re-lists the devices (stale results are dropped).
func (p *callDevicePanel) load() {
	p.listGen++
	p.cameras.load(p.o.call)
	gen := p.listGen
	if !p.loaded && p.err == nil {
		p.render() // "Loading…"
	}
	loadCallDevices(p.o.h, func(d model.AudioDevices, err error) {
		if gen != p.listGen {
			return
		}
		if err != nil {
			log.Printf("call: audio devices: %v", err)
			p.err = err
		} else {
			p.err, p.devs, p.loaded = nil, d, true
		}
		p.render()
	})
}

// render shows the lists (or the loading/error line).
func (p *callDevicePanel) render() {
	switch {
	case p.err != nil && !p.loaded:
		p.status.SetText(i18n.T("Couldn't list audio devices"))
	case !p.loaded:
		p.status.SetText(i18n.T("Loading devices…"))
	default:
		p.status.SetText("")
	}
	p.status.SetVisible(p.status.Text() != "")
	p.scroll.SetVisible(p.loaded)
	if !p.loaded {
		return
	}
	pick := func(input bool, id string) { p.pick(input, id) }
	p.outputs.set(callDeviceRows(p.devs.Outputs, p.selected(false)), !p.setting, pick)
	p.inputs.set(callDeviceRows(p.devs.Inputs, p.selected(true)), !p.setting, pick)
}

// selected is the device shown as selected: a pick waiting for the
// ringing call to be answered, else the backend's selection.
func (p *callDevicePanel) selected(input bool) string {
	if id, ok := p.o.ctl.pending(input, p.o.call.ID); ok {
		return id
	}
	if input {
		return p.devs.InputID
	}
	return p.devs.OutputID
}

// pick switches to device id (optimistically; reverted on failure).
func (p *callDevicePanel) pick(input bool, id string) {
	cs := callService(p.o.h)
	cur := p.selected(input)
	again := input && p.o.call.MicError // it may be plugged in by now
	if cs == nil || p.setting || id == cur && !again {
		return
	}
	if callRinging(p.o.call) {
		// Not answered yet: only remember the choice. Switching now
		// would open the microphone or speaker before the user answers.
		p.o.ctl.pend(input, id, p.o.call.ID)
		p.render()
		return
	}
	cur = p.devs.OutputID
	if input {
		cur = p.devs.InputID
	}
	p.setting = true
	p.selGen++
	gen := p.selGen
	p.setSelected(input, id)
	p.render()
	set := cs.SetAudioOutput
	if input {
		set = cs.SetAudioInput
	}
	go func() {
		err := set(id)
		hostPost(p.o.h)(func() {
			if gen != p.selGen {
				return
			}
			p.setting = false
			if err != nil {
				log.Printf("call: audio device: %v", err)
				p.setSelected(input, cur)
				p.o.h.Toast(i18n.T("Couldn't switch the audio device"))
			}
			p.render()
		})
	}()
}

func (p *callDevicePanel) setSelected(input bool, id string) {
	if input {
		p.devs.InputID = id
	} else {
		p.devs.OutputID = id
	}
}

// reset forgets everything (logout).
func (p *callDevicePanel) reset() {
	p.listGen++
	p.selGen++
	p.cameras.reset()
	p.setting, p.loaded, p.err = false, false, nil
	p.devs = model.AudioDevices{}
	p.sel = [2]string{}
	p.render()
}
