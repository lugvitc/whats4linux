package gtkui

import (
	"context"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

func shareChannelLink(h *Host, m model.ChannelSummary) {
	if m.Link == "" {
		h.Toast(i18n.T("Channel link unavailable. Please try again."))
		return
	}
	showForwardPicker(h, channelChat(m), model.Message{}, nil, m.Link, nil)
}

// Both the share sheet and the update picker require the user to choose
// destinations and press Send. Never retry a partially sent batch automatically.
func (d *forwardDialog) sendChannelItems(ctx context.Context, f model.MessageForwarder, to []string) error {
	if d.link != "" {
		for _, id := range to {
			if _, err := d.h.Backend().SendText(ctx, id, d.link); err != nil {
				return err
			}
		}
		return nil
	}
	for _, msg := range d.batch {
		if _, err := f.ForwardMessage(ctx, d.chat.ID, msg.ID, to); err != nil {
			return err
		}
	}
	return nil
}

type channelSelection struct {
	bar                          *gtk.Box
	label                        *gtk.Label
	star, del, forward, download *gtk.Button
	selected                     map[string]bool
	unstar                       bool
	syncing                      bool
}

func (v *ChatView) selectUpdates(on bool) {
	p := &v.channel
	if on == (p.selection != nil) {
		return
	}
	h := v.c.host()
	c := v.ctl.chat
	if !on {
		bar := p.selection.bar
		p.selection = nil
		p.body.Remove(bar)
	} else {
		if !isChannelID(c.ID) {
			return
		}
		s := &channelSelection{selected: map[string]bool{}, bar: gtk.NewBox(gtk.OrientationHorizontal, 8)}
		p.selection = s
		s.bar.AddCSSClass("channel-selection")
		s.bar.Append(callsButton(iconSidePanelClose, i18n.T("Close"), "header-button", func() { v.selectUpdates(false) }))
		s.label = callsLabel("", "channel-count")
		s.label.SetHExpand(true)
		s.bar.Append(s.label)
		s.star = callsButton(iconMsgStar, i18n.T("Star"), "header-button", func() {
			for _, m := range v.selectedUpdates() {
				setStar(h, c.ID, m, !s.unstar)
			}
			v.selectUpdates(false)
		})
		s.del = callsButton(iconMsgDelete, i18n.T("Delete for me"), "header-button", func() {
			var ids []string
			for _, m := range v.selectedUpdates() {
				ids = append(ids, m.ID)
			}
			a := messageActionsOf(h)
			if len(ids) == 0 || a == nil {
				return
			}
			showConfirm(h, confirmSpec{Title: i18n.T("Delete selected updates?"), Confirm: i18n.T("Delete for me"), Danger: true, SafeDefault: true}, func(ok, _ bool) {
				if !ok || p.selection != s {
					return
				}
				runInfoCall(h, func(ctx context.Context) error { return a.DeleteForMe(ctx, c.ID, ids) }, func(err error) {
					if err != nil {
						h.Toast(i18n.T("Couldn’t delete updates."))
					} else if p.selection == s {
						v.selectUpdates(false)
					}
				})
			})
		})
		s.forward = callsButton(iconMsgForward, i18n.T("Forward"), "header-button", func() {
			items := v.selectedUpdates()
			if len(items) > 0 && showForwardPicker(h, c, items[0], nil, "", items) != nil {
				v.selectUpdates(false)
			}
		})
		s.download = callsButton(iconMediaDownload, i18n.T("Download"), "header-button", func() {
			for _, m := range v.selectedUpdates() {
				if m.Media != nil {
					saveMediaToDownloads(h, c, m)
				}
			}
			v.selectUpdates(false)
		})
		for _, b := range []*gtk.Button{s.star, s.del, s.forward, s.download} {
			s.bar.Append(b)
		}
		p.body.Append(s.bar)
		v.syncSelectedUpdates()
	}
	for _, w := range v.bound {
		v.bindChannelCheck(w, w.msg)
	}
	v.updateChannel(c)
}

func (v *ChatView) selectedUpdates() []model.Message {
	var out []model.Message
	if s := v.channel.selection; s != nil {
		for _, m := range v.ctl.msgs {
			if s.selected[m.ID] {
				out = append(out, m)
			}
		}
	}
	return out
}

func (v *ChatView) syncSelectedUpdates() {
	s := v.channel.selection
	if s == nil {
		return
	}
	h := v.c.host()
	items := v.selectedUpdates()
	s.label.SetText(i18n.Tf("%d selected", len(items)))
	star, forward, media := len(items) > 0, len(items) > 0, false
	s.unstar = true
	for _, m := range items {
		star = star && canStar(m)
		s.unstar = s.unstar && m.Starred
		forward = forward && view.CanForward(m)
		media = media || m.Media != nil
	}
	label := i18n.T("Star")
	if s.unstar && len(items) > 0 {
		label = i18n.T("Unstar")
	}
	s.star.SetTooltipText(label)
	setAccessibleLabel(s.star, label)
	s.star.SetSensitive(star && starrerOf(h) != nil)
	s.forward.SetSensitive(forward && forwarderOf(h) != nil)
	s.del.SetSensitive(len(items) > 0 && messageActionsOf(h) != nil)
	s.download.SetSensitive(media)
}

// Bind by message ID, not list position. A recycled row may now hold a
// date separator, or an entirely different channel's update.
func (v *ChatView) bindChannelCheck(w *timelineRow, m *model.Message) {
	s := v.channel.selection
	if s == nil || m == nil || m.Kind.IsNotice() || m.Deleted {
		if w.channelCheck != nil {
			w.channelCheck.SetVisible(false)
			w.root.SetOrientation(gtk.OrientationVertical)
			w.row.SetCanTarget(true)
			w.root.RemoveCSSClass("channel-checked")
		}
		return
	}
	if w.channelCheck == nil {
		check := gtk.NewCheckButton()
		check.SetVAlign(gtk.AlignCenter)
		check.SetMarginStart(12)
		setAccessibleLabel(check, i18n.T("Select update"))
		check.ConnectToggled(func() {
			s := v.channel.selection
			if s == nil || s.syncing || w.msg == nil {
				return
			}
			id := w.msg.ID
			if check.Active() {
				s.selected[id] = true
			} else {
				delete(s.selected, id)
			}
			setClass(&w.root.Widget, "channel-checked", check.Active())
			v.syncSelectedUpdates()
		})
		click := gtk.NewGestureClick()
		click.ConnectReleased(func(_ int, x, y float64) {
			if v.channel.selection != nil && check.Visible() && x > 48 {
				check.SetActive(!check.Active())
			}
		})
		w.root.AddController(click)
		w.channelCheck = check
		w.root.Prepend(check)
	}
	w.root.SetOrientation(gtk.OrientationHorizontal)
	w.row.SetCanTarget(false)
	w.channelCheck.SetVisible(true)
	s.syncing = true
	w.channelCheck.SetActive(s.selected[m.ID])
	s.syncing = false
	setClass(&w.root.Widget, "channel-checked", s.selected[m.ID])
}
