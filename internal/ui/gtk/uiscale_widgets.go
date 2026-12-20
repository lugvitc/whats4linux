package gtkui

import (
	"weak"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// uiScaler re-applies the UI scale to one Go-sized widget (drawn icons,
// avatars). Main thread only.
type uiScaler struct {
	apply func(percent int)
}

// uiScalers holds every live scaler weakly: the widget's destroy handler
// owns the node, so it lives exactly as long as the widget, and entries whose
// widget is gone are pruned on each pass. A strong reference here would keep
// the GTK widget alive forever (gotk4's toggle ref never fires).
var uiScalers []weak.Pointer[uiScaler]

// followUIScale runs apply now and on every UI scale change while anchor
// lives. apply must reference anchor (and its Go wrapper) only weakly, or it
// would keep the widget alive.
func followUIScale(anchor gtk.Widgetter, apply func(percent int)) {
	n := &uiScaler{apply: apply}
	gtk.BaseWidget(anchor).ConnectDestroy(func() { n.apply = nil })
	uiScalers = append(uiScalers, weak.Make(n))
	apply(uiScalePercent)
}

// rescaleWidgets re-runs every live scaler for percent.
func rescaleWidgets(percent int) {
	live := uiScalers[:0]
	for _, wp := range uiScalers {
		if n := wp.Value(); n != nil && n.apply != nil {
			n.apply(percent)
			live = append(live, wp)
		}
	}
	uiScalers = live
}
