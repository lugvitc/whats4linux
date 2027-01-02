package gtkui

import "github.com/lugvitc/whats4linux/internal/model"

// coalesceEvents appends every event already available on ch to batch
// without blocking, preserving channel order. The caller has already
// received the first event and passes it in batch[0]. It reports open=false
// if the channel was closed while draining (the events collected so far are
// still returned so the caller can handle them before stopping).
//
// Backend bursts (history sync, receipt batches) otherwise schedule one
// GLib idle per event; draining the ready events here lets startEvents
// handle the whole burst in a single idle (issue #167).
func coalesceEvents(ch <-chan model.Event, batch []model.Event) (out []model.Event, open bool) {
	out = batch
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				return out, false
			}
			out = append(out, ev)
		default:
			return out, true
		}
	}
}
