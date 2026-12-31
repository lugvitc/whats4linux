package gtkui

import (
	"time"

	"github.com/diamondburned/gotk4/pkg/glib/v2"
)

// searchDebounceDelay is how long search boxes wait after the last keystroke
// before snapshotting and filtering off the main thread.
const searchDebounceDelay = 150 * time.Millisecond

// searchDebouncer coalesces rapid search edits behind a debounce timer, runs
// the filter on a worker goroutine over an immutable snapshot, and delivers
// only the newest result back on the GLib main thread.
//
// All methods and callbacks except the compute function returned by prepare
// run on the main thread. Calling cancel (on widget destroy, dialog close,
// tab hide, or reset) stops pending timers and drops any in-flight result.
type searchDebouncer[T any] struct {
	delay time.Duration
	timer glib.SourceHandle
	gen   uint64
}

func (d *searchDebouncer[T]) delayMS() uint {
	delay := d.delay
	if delay <= 0 {
		delay = searchDebounceDelay
	}
	ms := (delay + time.Millisecond - 1) / time.Millisecond
	if ms < 1 {
		return 1
	}
	return uint(ms)
}

// cancel stops any pending debounce timer and invalidates in-flight worker
// results. It is safe to call multiple times or on a zero value.
func (d *searchDebouncer[T]) cancel() {
	d.gen++
	if d.timer != 0 {
		glib.SourceRemove(d.timer)
		d.timer = 0
	}
}

// schedule debounces a filter pass. When the timer fires on the main thread,
// prepare captures a snapshot and returns the pure off-thread compute
// function (or nil to skip). apply runs on the main thread with the result
// only if no newer schedule or cancel occurred since.
func (d *searchDebouncer[T]) schedule(prepare func() func() T, apply func(T)) {
	d.cancel()
	gen := d.gen
	d.timer = glib.TimeoutAdd(d.delayMS(), func() bool {
		d.timer = 0
		if gen != d.gen {
			return false
		}
		compute := prepare()
		if compute == nil {
			return false
		}
		go func() {
			res := compute()
			glib.IdleAdd(func() {
				if gen != d.gen {
					return
				}
				apply(res)
			})
		}()
		return false
	})
}
