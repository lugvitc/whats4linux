package gtkui

import (
	"context"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"
	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Only explicit read/play receipts count as viewers. Delivery alone
// doesn't say whether someone opened a status.
func statusViewers(info model.MessageInfo) []model.RecipientStatus {
	var out []model.RecipientStatus
	for _, r := range info.Recipients {
		if !r.ReadAt.IsZero() || !r.PlayedAt.IsZero() {
			out = append(out, r)
		}
	}
	return out
}

type storyOwner struct {
	viewers    *gtk.MenuButton
	remove     *gtk.MenuButton
	people     *gtk.Box
	confirming bool
}

func (v *storyViewer) buildOwner(header, footer *gtk.Box) {
	v.viewers = gtk.NewMenuButton()
	v.viewers.SetHAlign(gtk.AlignCenter)
	v.viewers.AddCSSClass("story-viewers")
	v.viewers.SetAlwaysShowArrow(false)
	pop := gtk.NewPopover()
	pop.AddCSSClass("chat-menu")
	pop.SetPosition(gtk.PosTop)
	pop.SetHasArrow(false)
	scroll := gtk.NewScrolledWindow()
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetPropagateNaturalHeight(true)
	scroll.SetMaxContentHeight(320)
	scroll.SetMinContentWidth(236)
	v.people = gtk.NewBox(gtk.OrientationVertical, 8)
	scroll.SetChild(v.people)
	pop.SetChild(scroll)
	v.viewers.SetPopover(pop)
	guardMenuButton(v.viewers)
	v.viewers.Connect("notify::active", func() {
		if v.viewers.Active() {
			v.pause()
			v.loadViewers()
		}
	})
	footer.Append(v.viewers)
	v.remove = statusMenu(iconMenu, i18n.T("Status options"), "story-control")
	statusPopup(v.remove, statusOption{"user-trash-symbolic", i18n.T("Delete status"), v.deleteStatus})
	v.remove.Connect("notify::active", func() {
		if v.remove.Active() {
			v.pause()
		}
	})
	header.Append(v.remove)
}

func (v *storyViewer) loadViewers() {
	if v.closed || v.p.Done() || !v.current().FromMe {
		return
	}
	svc, ok := v.h.Backend().(model.MessageActions)
	if !ok {
		return
	}
	id, gen, post := v.itemID, v.gen, hostPost(v.h)
	ctx, cancel := context.WithTimeout(statusContext(v.h), 10*time.Second)
	go func() {
		defer cancel()
		info, err := svc.MessageInfoOf(ctx, model.StatusBroadcastJID, id)
		post(func() {
			if v.gen != gen || v.closed {
				return
			}
			for v.people.FirstChild() != nil {
				v.people.Remove(v.people.FirstChild())
			}
			if err != nil {
				v.viewers.SetLabel(i18n.T("Views unavailable"))
				return
			}
			viewers := statusViewers(info)
			v.viewers.SetLabel(i18n.Tf("Viewed by %d", len(viewers)))
			if len(viewers) == 0 {
				v.people.Append(gtk.NewLabel(i18n.T("No views yet")))
			}
			for _, r := range viewers {
				name := r.Name
				if name == "" {
					name = r.JID
				}
				label := gtk.NewLabel(name)
				label.SetEllipsize(pango.EllipsizeEnd)
				label.SetXAlign(0)
				label.SetHExpand(true)
				row := gtk.NewBox(gtk.OrientationHorizontal, 12)
				row.Append(label)
				at := r.ReadAt
				if at.IsZero() {
					at = r.PlayedAt
				}
				row.Append(gtk.NewLabel(view.Clock(at.Local())))
				v.people.Append(row)
			}
		})
	}()
}

func (v *storyViewer) deleteStatus() {
	if v.closed || v.p.Done() || !v.current().FromMe || v.confirming {
		return
	}
	svc, ok := v.h.Backend().(model.MessageActions)
	if !ok {
		return
	}
	v.pause()
	id := v.itemID
	v.confirming = true
	showConfirm(v.h, confirmSpec{Title: i18n.T("Delete status update?"), Confirm: i18n.T("Delete"), Danger: true, SafeDefault: true}, func(ok, _ bool) {
		v.confirming = false
		if !ok || v.closed || id != v.itemID {
			return
		}
		v.remove.SetSensitive(false)
		ctx, cancel := context.WithTimeout(statusContext(v.h), 30*time.Second)
		post := hostPost(v.h)
		go func() {
			defer cancel()
			err := svc.Revoke(ctx, model.StatusBroadcastJID, id)
			post(func() {
				if err != nil {
					v.h.Toast(i18n.T("Couldn't delete this status."))
				}
				if v.closed || id != v.itemID {
					return
				}
				v.remove.SetSensitive(true)
				if err == nil {
					v.removeUpdates([]string{id})
				}
			})
		}()
	})
}
