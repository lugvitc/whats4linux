package gtkui

// How many pictures of a group call the backend decodes: as many as the window
// has room for while it is open, else as many as the card shows. Each costs a
// decoder, and starting them is work, so it is asked off the main thread.

import (
	"log"

	"github.com/lugvitc/whats4linux/internal/model"
)

// callPictures is what the backend was last told. Main thread only.
type callPictures struct {
	id   string // the call it was told for: a new one starts with the card's
	n    int
	busy bool // it is being told: one at a time, or the last word is not ours
}

// syncPictures tells the backend how many pictures there is room for, if that
// is news.
func (ctl *callCtl) syncPictures() {
	c := ctl.call
	ps, ok := ctl.h.Backend().(model.CallPicturesService)
	if !ok || ctl.down || ctl.pics.busy || c.Group == nil || !callInProgress(c) {
		return
	}
	want, have := model.CallPicturesCard, model.CallPicturesCard
	if callInWindow(ctl.h, c) {
		want = model.MaxCallPictures
	}
	if ctl.pics.id == c.ID {
		have = ctl.pics.n
	}
	if want == have {
		return
	}
	ctl.pics = callPictures{id: c.ID, n: want, busy: true}
	go func() {
		err := ps.SetCallPictures(c.ID, want)
		hostPost(ctl.h)(func() {
			if err != nil {
				log.Printf("call: pictures: %v", err)
			}
			// Another call may have begun meanwhile and been told instead.
			ctl.pics.id, ctl.pics.busy = ctl.call.ID, false
			ctl.syncPictures()
		})
	}()
}
