package gtkui

import (
	"weak"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// uiScaler re-applies the UI scale to one Go-sized widget (an avatar, a
// drawn icon). Main thread only.
type uiScaler struct {
	apply func(percent int)
}

// uiScalers holds every scaler weakly. A scaler is kept alive by its
// widget's Go state (keepWithWidget), which gotk4 keeps for as long as C
// holds the widget (it is in a window) or Go holds its wrapper: a scaler
// lives exactly as long as its widget can still be shown, whether or not Go
// code still refers to the widget, and the entry of a widget that is gone
// reads nil.
//
// A strong reference here, to the scaler or the widget, would keep the
// widget alive for good instead: the last reference C holds to a dropped
// widget is gotk4's toggle reference, which goes only once Go no longer
// reaches the wrapper, and "destroy" is not emitted before that, so no
// handler could take the entry out. Rows are made and dropped by the
// thousand in a session.
var uiScalers []weak.Pointer[uiScaler]

// uiScalersMinSweep is the smallest registry length that triggers a sweep.
const uiScalersMinSweep = 256

// uiScalersSweepAt is the registry length at which followUIScale next
// drops the dead entries: twice what the last sweep or pass left. A session
// may never change the scale, so dead entries must go as new ones come; the
// doubling keeps registering amortised O(1) and the registry within twice
// the live scalers.
var uiScalersSweepAt = uiScalersMinSweep

// followUIScale runs apply now and on every UI scale change for as long as
// anchor lives. apply may use anchor itself, but must not capture anything
// that owns anchor in C, such as an ancestor: that would keep both alive
// for good (gobject_release.go).
func followUIScale(anchor gtk.Widgetter, apply func(percent int)) {
	n := &uiScaler{apply: apply}
	if keepWithWidget(anchor, n) {
		if len(uiScalers) >= uiScalersSweepAt {
			sweepUIScalers()
		}
		uiScalers = append(uiScalers, weak.Make(n))
	}
	apply(uiScalePercent)
}

// sweepUIScalers drops the entries of collected scalers.
func sweepUIScalers() {
	live := uiScalers[:0]
	for _, wp := range uiScalers {
		if wp.Value() != nil {
			live = append(live, wp)
		}
	}
	setUIScalers(live, len(uiScalers))
}

// setUIScalers installs live as the registry, whose backing array held used
// entries before, and schedules the next sweep.
func setUIScalers(live []weak.Pointer[uiScaler], used int) {
	if used > len(live) && used <= cap(live) {
		clear(live[len(live):used]) // let the dead weak handles go
	}
	if cap(live) > 4*max(len(live), uiScalersMinSweep) {
		live = append([]weak.Pointer[uiScaler](nil), live...) // a burst is over: give its array back
	}
	uiScalers = live
	uiScalersSweepAt = max(uiScalersMinSweep, 2*len(live))
}

// rescaleWidgets re-runs every live scaler for percent, which is already
// the current uiScalePercent. A scaler may make widgets that follow the
// scale while it runs: they start at percent and are kept for the next pass.
func rescaleWidgets(percent int) {
	scalers := uiScalers
	uiScalers = nil // registrations during the pass collect here
	live := scalers[:0]
	for _, wp := range scalers {
		if n := wp.Value(); n != nil {
			n.apply(percent)
			live = append(live, wp)
		}
	}
	used := len(scalers)
	if added := uiScalers; len(added) > 0 {
		live = append(live, added...)
		used = max(used, len(live))
	}
	setUIScalers(live, used)
}
