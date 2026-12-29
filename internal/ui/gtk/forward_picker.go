package gtkui

import (
	"math"
	"slices"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// Keep the backend's recency order. Contacts without a chat follow the
// recent rows and are available to search without creating empty chats.
func withForwardContacts(chats []model.Chat, contacts []model.Contact) ([]model.Chat, map[string]string) {
	all := slices.Clone(chats)
	seen := make(map[string]bool, len(chats))
	for _, c := range chats {
		seen[c.ID] = true
	}
	phones := make(map[string]string)
	for _, c := range contacts {
		if c.JID == "" || seen[c.JID] {
			continue
		}
		seen[c.JID] = true
		all = append(all, model.Chat{ID: c.JID, Name: c.DisplayName(), Kind: model.ChatDirect})
		phones[c.JID] = contactShareQueryDigits(c.Phone)
	}
	return all, phones
}

func (d *forwardDialog) createGroup() {
	s := d.h.sidebar
	if s == nil || s.compose != nil || d.closed || d.sending {
		return
	}
	d.close()
	s.ShowTab(tabChats)
	s.openCompose()
	if drawer := s.compose; drawer != nil {
		drawer.groupCreated = func(group model.Chat) {
			// Return to the picker for explicit confirmation. Creating a
			// group never also sends a message.
			if d.source != nil && (d.h.chat == nil || d.h.chat.selection != d.source) {
				return
			}
			next := showForwardPicker(d.h, d.chat, d.msg, func(p *forwardDialog) {
				p.all = slices.DeleteFunc(p.all, func(c model.Chat) bool { return c.ID == group.ID })
				p.all = slices.Insert(p.all, 0, group)
				p.names[group.ID] = forwardChatName(group)
				p.selected = slices.Clone(d.selected)
				for _, id := range p.selected {
					if p.names[id] == "" {
						p.names[id] = d.names[id]
					}
				}
				if len(p.selected) < p.limit && !slices.Contains(p.selected, group.ID) {
					p.selected = append(p.selected, group.ID)
				}
				p.filter()
			}, d.link, d.batch)
			if next != nil {
				next.source = d.source
			}
		}
		drawer.newGroup()
	}
}

func (d *forwardDialog) buildStatusShortcut() {
	t := statusTabOf(d.h)
	if t == nil || t.publisher == nil || d.link != "" || len(d.batch) != 0 || d.msg.Kind != model.KindText || !d.msgCanBeStatus() {
		return
	}
	row := gtk.NewButton()
	row.AddCSSClass("forward-status")
	line := gtk.NewBox(gtk.OrientationHorizontal, 14)
	icon := newIcon(channelAddStatus, 25, "forward-status-icon")
	line.Append(icon)
	labels := gtk.NewBox(gtk.OrientationVertical, 3)
	labels.Append(callsLabel(i18n.T("My status"), "contact-share-name"))
	labels.Append(callsLabel(i18n.T("Review before sharing"), "contact-share-phone"))
	labels.SetVAlign(gtk.AlignCenter)
	line.Append(labels)
	row.SetChild(line)
	row.ConnectClicked(func() {
		if d.sending || d.closed || t.editor != nil {
			return
		}
		d.close()
		t.compose(nil)
		if t.editor != nil {
			t.editor.input.Buffer().SetText(copyText(d.h, d.msg))
		}
	})
	d.extras.Append(row)
}

func (d *forwardDialog) msgCanBeStatus() bool {
	return !d.msg.ViewOnce && d.msg.Text != "" && d.msg.ForwardingScore < model.ForwardedManyScore
}

// Drag over recipients to check (or uncheck) a range. The order of first
// selection is also the order of names in the confirmation footer.
func recipientRange(rows []model.Chat, base []string, from, to, limit int) []string {
	if from < 0 || to < 0 || from >= len(rows) || to >= len(rows) {
		return base
	}
	remove := slices.Contains(base, rows[from].ID)
	out := slices.Clone(base)
	step := 1
	if to < from {
		step = -1
	}
	for i := from; ; i += step {
		id := rows[i].ID
		pos := slices.Index(out, id)
		if remove && pos >= 0 {
			out = slices.Delete(out, pos, pos+1)
		} else if !remove && pos < 0 && len(out) < limit {
			out = append(out, id)
		}
		if i == to {
			return out
		}
	}
}

func (d *forwardDialog) recipientAt(x, y float64) int {
	for _, r := range d.rows {
		if !r.box.Mapped() || r.pos < 0 || r.pos >= len(d.shown) || r.id != d.shown[r.pos].ID {
			continue
		}
		bx, by, ok := pointIn(d.list, r.line, x, y)
		if ok && r.line.Contains(bx, by) {
			return r.pos
		}
	}
	return -1
}

func (d *forwardDialog) installRecipientDrag() {
	g := gtk.NewGestureDrag()
	g.SetPropagationPhase(gtk.PhaseCapture)
	var x, y float64
	var base []string
	start, last := -1, -1
	g.ConnectDragBegin(func(px, py float64) {
		start, last = -1, -1
		if device := g.CurrentEventDevice(); device != nil && gdk.BaseDevice(device).Source() == gdk.SourceTouchscreen {
			return
		}
		x, y = px, py
		start = d.recipientAt(x, y)
		if start < 0 {
			// The section heading belongs to the first list item for
			// layout purposes. It must not select that recipient.
			g.SetState(gtk.EventSequenceClaimed)
			return
		}
		base = slices.Clone(d.selected)
	})
	g.ConnectDragUpdate(func(dx, dy float64) {
		if start < 0 || d.sending || d.closed || last < 0 && math.Abs(dy) < 7 {
			return
		}
		pos := d.recipientAt(x+dx, y+dy)
		if pos < 0 || pos == last {
			return
		}
		if last < 0 && !g.SetState(gtk.EventSequenceClaimed) {
			return
		}
		last = pos
		d.selected = recipientRange(d.shown, base, start, pos, d.limit)
		d.render()
	})
	d.list.AddController(g)
}
