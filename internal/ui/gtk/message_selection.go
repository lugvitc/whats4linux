package gtkui

import (
	"context"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

type messageSelection struct {
	bar                          *gtk.Box
	label                        *gtk.Label
	star, del, forward, download *gtk.Button
	selected                     map[string]bool
	anchor                       string
	unstar                       bool
	syncing                      bool
}

func (v *ChatView) selectMessages(on bool) {
	if on == (v.selection != nil) {
		return
	}
	h := v.c.host()
	c := v.ctl.chat
	if !on {
		v.endSelectionDrag()
		bar := v.selection.bar
		v.selection = nil
		v.body.Remove(bar)
	} else {
		if !selectableChat(c) {
			return
		}
		s := &messageSelection{selected: map[string]bool{}, bar: gtk.NewBox(gtk.OrientationHorizontal, 8)}
		v.selection = s
		s.bar.AddCSSClass("message-selection")
		close := callsButton(iconSidePanelClose, i18n.T("Cancel selection"), "header-button", func() { v.selectMessages(false) })
		s.bar.Append(close)
		s.label = callsLabel("", "message-count")
		s.label.SetHExpand(true)
		s.label.SetTooltipText(i18n.T("Drag across messages or Shift-click to select a range"))
		s.bar.Append(s.label)
		s.star = callsButton(iconMsgStar, i18n.T("Star"), "header-button", func() {
			for _, m := range v.selectedMessages() {
				setStar(h, c.ID, m, !s.unstar)
			}
			v.selectMessages(false)
		})
		s.del = callsButton(iconMsgDelete, i18n.T("Delete for me"), "header-button", func() {
			var ids []string
			for _, m := range v.selectedMessages() {
				ids = append(ids, m.ID)
			}
			a := messageActionsOf(h)
			if len(ids) == 0 || a == nil {
				return
			}
			title := i18n.T("Delete selected messages?")
			if isChannelID(c.ID) {
				title = i18n.T("Delete selected updates?")
			}
			showConfirm(h, confirmSpec{Title: title, Confirm: i18n.T("Delete for me"), Danger: true, SafeDefault: true}, func(ok, _ bool) {
				if !ok || v.selection != s {
					return
				}
				runInfoCall(h, func(ctx context.Context) error { return a.DeleteForMe(ctx, c.ID, ids) }, func(err error) {
					if err != nil {
						h.Toast(deleteForMeErrorText(err))
					} else if v.selection == s {
						v.selectMessages(false)
					}
				})
			})
		})
		s.forward = callsButton(iconMsgForward, i18n.T("Forward"), "header-button", func() {
			items := v.selectedMessages()
			if len(items) == 0 || !s.forward.Sensitive() {
				return
			}
			var batch []model.Message
			if len(items) > 1 {
				batch = items
			}
			if d := showForwardPicker(h, c, items[0], nil, "", batch); d != nil {
				d.source = s
			}
		})
		s.download = callsButton(iconMediaDownload, i18n.T("Download"), "header-button", func() {
			items := v.selectedMessages()
			for _, m := range items {
				if m.Media != nil && !m.ViewOnce {
					// A batch must not open a stack of modal file choosers.
					if len(items) > 1 {
						runMediaHook(saveDirectly, "media saver", h, c, m)
					} else {
						saveMediaToDownloads(h, c, m)
					}
				}
			}
			v.selectMessages(false)
		})
		for _, b := range []*gtk.Button{s.star, s.del, s.forward, s.download} {
			s.bar.Append(b)
		}
		v.body.Append(s.bar)
		close.GrabFocus()
		v.syncSelectedMessages()
	}
	setClass(&v.list.Widget, "selecting", on)
	v.paintSelection()
	v.updateChannel(c)
}

func (v *ChatView) selectedMessages() []model.Message {
	var out []model.Message
	if s := v.selection; s != nil {
		for _, m := range v.ctl.msgs {
			if s.selected[m.ID] && selectableMessage(m) && v.ctl.upload(m.ID) == nil {
				out = append(out, m)
			}
		}
	}
	return out
}

func (v *ChatView) syncSelectedMessages() {
	s := v.selection
	if s == nil {
		return
	}
	h := v.c.host()
	items := v.selectedMessages()
	s.label.SetText(i18n.Tf("%d selected", len(items)))
	star, forward, media := len(items) > 0, len(items) > 0, false
	s.unstar = true
	for _, m := range items {
		star = star && canStar(m)
		s.unstar = s.unstar && m.Starred
		forward = forward && view.CanForward(m)
		media = media || (m.Media != nil && !m.ViewOnce)
	}
	label := i18n.T("Star")
	if s.unstar && len(items) > 0 {
		label = i18n.T("Unstar")
	}
	s.star.SetTooltipText(label)
	setAccessibleLabel(s.star, label)
	s.star.SetSensitive(star && starrerOf(h) != nil)
	s.forward.SetSensitive(forward && forwarderOf(h) != nil)
	if !forward && len(items) > 0 {
		s.forward.SetTooltipText(i18n.T("Some selected messages can’t be forwarded"))
	} else {
		s.forward.SetTooltipText(i18n.T("Forward"))
	}
	s.del.SetSensitive(len(items) > 0 && messageActionsOf(h) != nil)
	s.download.SetSensitive(media)
}

func selectableChat(c model.Chat) bool {
	return c.ID != "" && (isChannelID(c.ID) || view.InteractiveChat(c))
}

func selectableMessage(m model.Message) bool {
	return m.ID != "" && !m.Kind.IsNotice() && !m.Deleted && m.Kind != model.KindDeleted
}

// Forward from a bubble preselects that message. Detached surfaces, such as
// starred messages, can still forward without changing the open chat.
func startForward(a MessageActionCtx) {
	v := a.Host.chat
	if v != nil && v.ChatID() == a.Chat.ID && selectableChat(a.Chat) {
		for _, m := range v.ctl.msgs {
			if m.ID == a.Msg.ID && view.CanForward(m) {
				v.selectMessages(true)
				v.selection.selected[m.ID] = true
				v.selection.anchor = m.ID
				v.selectionChanged()
				return
			}
		}
	}
	openForwardDialog(a.Host, a.Chat, a.Msg)
}

func (v *ChatView) selectionChanged() {
	v.paintSelection()
	v.syncSelectedMessages()
}

func (v *ChatView) paintSelection() {
	for _, w := range v.bound {
		v.bindMessageCheck(w)
	}
}

// A single displayed row may represent multiple media messages. Store real
// message IDs so a rebind, album regroup or history prepend keeps the choice.
func selectionIDs(row view.Row, visit func(string)) {
	if len(row.Album) > 0 {
		for _, m := range row.Album {
			if selectableMessage(m) {
				visit(m.ID)
			}
		}
	} else if row.Msg != nil && selectableMessage(*row.Msg) {
		visit(row.Msg.ID)
	}
}

func rowSelection(row view.Row, selected map[string]bool) (any, all bool) {
	all = true
	selectionIDs(row, func(id string) { any = any || selected[id]; all = all && selected[id] })
	return any, any && all
}

func (v *ChatView) bindMessageCheck(w *timelineRow) {
	s := v.selection
	row := v.byKey[w.key]
	if s == nil || row.Msg == nil || !selectableMessage(*row.Msg) || uploadOf(v.c.host(), row.Msg.ID) != nil {
		if w.messageCheck != nil && w.messageCheck.Visible() {
			w.messageCheck.SetVisible(false)
			w.root.SetOrientation(gtk.OrientationVertical)
			w.row.SetCanTarget(true)
			w.root.RemoveCSSClass("message-checked")
			w.root.RemoveCSSClass("message-selectable")
		}
		return
	}
	if w.messageCheck == nil {
		check := gtk.NewCheckButton()
		check.SetVAlign(gtk.AlignCenter)
		check.AddCSSClass("message-check")
		setAccessibleLabel(check, i18n.T("Select message"))
		check.ConnectToggled(func() {
			s := v.selection
			if s == nil || s.syncing || w.msg == nil {
				return
			}
			r := v.byKey[w.key]
			on := check.Active()
			selectionIDs(r, func(id string) { setSelected(s.selected, id, on) })
			s.anchor = w.msg.ID
			v.selectionChanged()
		})
		w.messageCheck = check
		w.root.Prepend(check)
	}
	if !w.root.HasCSSClass("message-selectable") {
		w.root.SetOrientation(gtk.OrientationHorizontal)
		w.root.AddCSSClass("message-selectable")
		w.row.SetCanTarget(false)
		w.messageCheck.SetVisible(true)
	}
	any, all := rowSelection(row, s.selected)
	s.syncing = true
	w.messageCheck.SetInconsistent(any && !all)
	w.messageCheck.SetActive(all)
	s.syncing = false
	setClass(&w.root.Widget, "message-checked", any)
}
