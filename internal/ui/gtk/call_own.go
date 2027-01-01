package gtkui

// call_own.go: what our own camera shows, for the user to see. In a call between
// two it lies in a corner of the other side's picture, in the card and in the
// call's window; in a group call it is a tile among the others'. It is mirrored,
// as everybody knows themselves. The backend has a picture only while the camera
// is on, so none is ever left standing.

import (
	"cmp"
	"slices"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// callSelfID stands for us among the people with a tile.
const callSelfID = "self"

// Sizes at 100 %.
const (
	callOwnHeight       = 72 // the tallest own picture in the card
	callWindowOwnHeight = 150
	callOwnInset        = 6
)

// callOwnService is the backend's optional picture of our own camera.
func callOwnService(h *Host) model.CallOwnVideoService {
	os, _ := h.Backend().(model.CallOwnVideoService)
	return os
}

// callShowsOwn reports whether there are pictures of our own camera in c.
func callShowsOwn(h *Host, c model.Call) bool {
	return c.CameraOn && callHasVideo(c) && callOwnService(h) != nil
}

// callSelf is us as one of the people with a tile, none while our camera is off.
func callSelf(h *Host, c model.Call) []model.CallPerson {
	if !callShowsOwn(h, c) {
		return nil
	}
	return []model.CallPerson{{ID: callSelfID, JID: h.SelfJID(), Name: i18n.T("You"), State: model.CallPersonJoined,
		Muted: c.Muted || c.MicError, HandRaised: c.HandRaised, Video: true}}
}

// callIDsWithSelf adds us to the people with a tile (ids, as callTileIDs has
// them): where we were before (prev), else at the end.
func callIDsWithSelf(prev, ids []string) []string {
	at := len(ids)
	if was := slices.Index(prev, callSelfID); was >= 0 {
		at = 0
		for _, id := range prev[:was] {
			if slices.Contains(ids, id) {
				at++
			}
		}
	}
	return slices.Insert(slices.Clone(ids), at, callSelfID)
}

// callPicture is the newest picture of somebody in a group call, or of us.
func callPicture(h *Host, id string) (model.VideoFrame, uint64) {
	if id == callSelfID {
		if os := callOwnService(h); os != nil {
			return os.CallOwnVideo()
		}
	} else if gs := callGroupService(h); gs != nil {
		return gs.CallPersonVideo(id)
	}
	return model.VideoFrame{}, 0
}

// callOwn is our picture over the bottom right corner of what root holds. Main
// thread only.
type callOwn struct {
	host *Host
	root *gtk.Overlay
	pic  *gtk.Picture
	seq  uint64 // of the picture shown
	w, h int    // its size
	pc   int    // the UI scale it was shown at
}

// newCallOwn puts our picture over main, at most height px high (at 100 %).
// theirs is the other side's picture in main, nil: there is none.
func newCallOwn(h *Host, main gtk.Widgetter, height int, theirs func() gtk.Widgetter) *callOwn {
	o := &callOwn{host: h, root: gtk.NewOverlay(), pic: gtk.NewPicture()}
	o.pic.AddCSSClass("call-own-picture")
	o.pic.SetContentFit(gtk.ContentFitCover)
	o.pic.SetOverflow(gtk.OverflowHidden) // round corners
	o.pic.SetCanTarget(false)
	o.pic.SetVisible(false)
	setAccessibleLabel(o.pic, i18n.T("Your video"))
	o.root.SetChild(main)
	o.root.AddOverlay(o.pic)
	o.root.ConnectGetChildPosition(func(gtk.Widgetter) (*gdk.Rectangle, bool) {
		right, bottom := 0, o.root.Height()
		if t := theirs(); t != nil { // it has its new place by now
			if r, ok := gtk.BaseWidget(t).ComputeBounds(o.root); ok {
				right, bottom = int(r.X()+r.Width()), int(r.Y()+r.Height())
			}
		}
		x, y, w, h := callOwnPlace(o.root.Width(), right, bottom, o.w, o.h, scaleSize(height, uiScalePercent), scaleSize(callOwnInset, uiScalePercent))
		if room := w > 0; o.pic.ChildVisible() != room {
			o.pic.SetChildVisible(room) // no shadow of nothing
		}
		r := gdk.NewRectangle(x, y, w, h)
		return &r, true
	})
	return o
}

// callOwnPlace is where our fw×fh picture lies in an area w wide, in which the
// other side's ends at right, h: in its corner, inset px from its edges, or beside
// it where there is room. Without theirs right is 0, and ours is in the area's
// corner. It is at most height high, a third as wide as the area and half as high
// as theirs.
func callOwnPlace(w, right, h, fw, fh, height, inset int) (x, y, pw, ph int) {
	if right <= 0 {
		right, inset = w, 0
	} else {
		height = min(height, h/2)
	}
	pw, ph = callVideoFit(fw, fh, w/3, min(h, height), 0)
	if ph < callVideoMinHeight {
		return 0, 0, 0, 0
	}
	if w-pw-inset >= right { // beside it
		right = w
	}
	return right - pw - inset, h - ph - inset, pw, ph
}

// poll shows the newest picture of our camera, or none, and reports whether it
// needs another room than before.
func (o *callOwn) poll(on bool) bool {
	was := o.pic.Visible()
	var f model.VideoFrame
	var seq uint64
	if on {
		f, seq = callPicture(o.host, callSelfID)
	}
	switch {
	case seq == 0:
		if was {
			o.pic.SetVisible(false)
			o.pic.SetPaintable(nil)
		}
		return was
	case was && seq == o.seq && o.pc == uiScalePercent || !callFrameValid(f):
		return false
	}
	news := !was || o.w != f.Width || o.h != f.Height || o.pc != uiScalePercent
	o.seq, o.w, o.h, o.pc = seq, f.Width, f.Height, uiScalePercent
	if news {
		o.root.QueueResize()
	}
	w, h := cmp.Or(o.pic.Width(), f.Width), cmp.Or(o.pic.Height(), f.Height)
	scale := o.root.ScaleFactor()
	setCallTexture(o.pic, f, callVideoReduce(f.Width, f.Height, w*scale, h*scale), true)
	o.pic.SetVisible(true)
	return news
}
