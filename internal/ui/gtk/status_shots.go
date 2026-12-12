package gtkui

import (
	"errors"
	"fmt"
	"time"

	"github.com/diamondburned/gotk4/pkg/core/glib"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Screenshot actions of the Status tab (--show). They target the
// "--fake m5" status senders (fake.M5StatusIDs[0] has a text update,
// [1] an image update; a test keeps them in step).
const (
	shotStatusText  = "919800050301@s.whatsapp.net"
	shotStatusImage = "919800050302@s.whatsapp.net"

	// shotStoryAt is where the screenshots hold the progress (40 %).
	shotStoryAt = view.StoryDuration * 2 / 5
)

func registerStatusShots() {
	registerScreenshotAction("m5-status-list", func(h *Host, done func(error)) { shotStatus(h, "", done) })
	registerScreenshotAction("m5-status-text", func(h *Host, done func(error)) { shotStatus(h, shotStatusText, done) })
	registerScreenshotAction("m5-status-image", func(h *Host, done func(error)) { shotStatus(h, shotStatusImage, done) })
}

// shotStatus shows the Status tab, waits for its list and, for a sender,
// opens the viewer paused, waits for its media and holds the progress at
// 40 %.
func shotStatus(h *Host, sender string, done func(error)) {
	if h == nil || h.sidebar == nil {
		done(errors.New("no sidebar"))
		return
	}
	h.sidebar.ShowTab(statusTabID)
	t := statusTabOf(h)
	if t == nil {
		done(errors.New("no status tab"))
		return
	}
	deadline := time.Now().Add(shotWait)
	var v *storyViewer
	glib.TimeoutAdd(50, func() bool {
		if time.Now().After(deadline) {
			done(fmt.Errorf("status %q not ready", sender))
			return false
		}
		if !t.loaded || t.loading {
			return true
		}
		if sender == "" {
			done(nil)
			return false
		}
		if v == nil {
			g, ok := statusGroupOf(t.groups, sender)
			if !ok {
				done(fmt.Errorf("no status updates of %s", sender))
				return false
			}
			v = openStoryViewer(h, g)
			v.p.SetPaused(true) // hold the clock while the media loads
			v.sync()
		}
		if v.closed {
			done(errors.New("story viewer closed"))
			return false
		}
		if view.StoryKindOf(v.current()) == view.StoryImage {
			if v.failure.Visible() {
				done(fmt.Errorf("status image of %s failed to load", sender))
				return false
			}
			if !v.fullShown {
				return true
			}
		}
		v.p.SetPaused(false)
		v.p.Tick(shotStoryAt)
		v.p.SetPaused(true)
		v.sync()
		v.bars.redraw()
		done(nil)
		return false
	})
}

// statusGroupOf finds sender's group.
func statusGroupOf(gs []model.StatusGroup, sender string) (model.StatusGroup, bool) {
	for _, g := range gs {
		if g.SenderID == sender {
			return g, true
		}
	}
	return model.StatusGroup{}, false
}
