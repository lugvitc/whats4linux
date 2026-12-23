package gtkui

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/diamondburned/gotk4/pkg/cairo"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"
	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

var (
	storyHeart = iconDef{24, "M12 22 3 13Q-3 6 4 2Q8 0 12 4Q16 0 20 2Q27 6 21 13ZM12 19 19.5 11.5Q24 6 19 4Q16 3 12 7Q8 3 5 4Q0 6 4.5 11.5Z"}
	storyLiked = iconDef{24, "M12 22 3 13Q-3 6 4 2Q8 0 12 4Q16 0 20 2Q27 6 21 13Z"}
	storyPlay  = iconDef{24, "M7 5v14l11-7Z"}
	storyPause = iconDef{24, "M6 5h4v14H6zM14 5h4v14h-4z"}
	storySound = iconDef{24, "M3 9h4l5-5v16l-5-5H3zM14 8q5 4 0 8v-2q2-2 0-4zM17 3q11 9 0 18l-1-2q9-7 0-14z"}
	storyQuiet = iconDef{24, "M3 9h4l5-5v16l-5-5H3zM15 8l3 3 3-3 1 1-3 3 3 3-1 1-3-3-3 3-1-1 3-3-3-3z"}
	storyLeft  = iconDef{24, "M15 5l-7 7 7 7 1.5-1.5L11 12l5.5-5.5z"}
	storyRight = iconDef{24, "M9 5l7 7-7 7-1.5-1.5L13 12 7.5 6.5z"}
)

type storyControls struct {
	storyOwner
	avatar                                                 *Avatar
	age                                                    *gtk.Label
	playBtn, volume, previous, forward, retry, heart, send *gtk.Button
	menu, emoji                                            *gtk.MenuButton
	actions, quick, field                                  *gtk.Box
	reply                                                  *gtk.Entry
	muted, playState, playingSet, liked                    bool
	queue                                                  []model.StatusGroup
	groupIndex                                             int
	drafts                                                 map[string]string
	likes                                                  map[string]bool
	itemID                                                 string
}

func statusButton(icon iconDef, label string, run func()) *gtk.Button {
	return callsButton(icon, label, "story-control", run)
}

func statusMenu(icon iconDef, label, class string) *gtk.MenuButton {
	b := gtk.NewMenuButton()
	b.SetChild(newIcon(icon, 22, ""))
	b.SetAlwaysShowArrow(false)
	b.AddCSSClass(class)
	b.SetVAlign(gtk.AlignCenter)
	b.SetTooltipText(label)
	setAccessibleLabel(b, label)
	guardMenuButton(b)
	return b
}

func statusPopup(b *gtk.MenuButton, options ...statusOption) {
	pop := gtk.NewPopover()
	pop.SetHasArrow(false)
	pop.AddCSSClass("chat-menu")
	col := gtk.NewBox(gtk.OrientationVertical, 2)
	for _, o := range options {
		item := gtk.NewButton()
		item.AddCSSClass("flat")
		row := gtk.NewBox(gtk.OrientationHorizontal, 12)
		row.Append(gtk.NewImageFromIconName(o.icon))
		row.Append(gtk.NewLabel(o.label))
		item.SetChild(row)
		item.ConnectClicked(func() { b.Popdown(); o.run() })
		col.Append(item)
	}
	pop.SetChild(col)
	b.SetPopover(pop)
}

type statusOption struct {
	icon, label string
	run         func()
}

func statusEmoji(h *Host, pick func(string)) *gtk.MenuButton {
	b := statusMenu(iconChatEmoji, i18n.T("Emoji"), "story-control")
	pop := gtk.NewPopover()
	pop.SetHasArrow(false)
	pop.SetPosition(gtk.PosTop)
	pop.AddCSSClass("emoji-popover")
	var tray *emojiTray
	pop.ConnectShow(func() {
		if tray == nil {
			tray = newEmojiTray(h, func(s string) { b.Popdown(); pick(s) })
			tray.onEscape = b.Popdown
			pop.SetChild(tray.Root())
		}
		tray.prepare(420)
	})
	pop.ConnectClosed(func() {
		if tray != nil {
			tray.Reset()
		}
	})
	b.SetPopover(pop)
	return b
}

func setStoryIcon(btn *gtk.Button, icon iconDef, label string) {
	btn.SetChild(newIcon(icon, 22, ""))
	btn.SetTooltipText(label)
	setAccessibleLabel(btn, label)
}

func (v *storyViewer) buildCard() {
	v.likes = statusViewedOf(v.h).likes
	v.drafts = map[string]string{}
	outer := gtk.NewOverlay()
	outer.SetVExpand(true)
	card := gtk.NewOverlay()
	card.SetOverflow(gtk.OverflowHidden)
	card.AddCSSClass("story-card")
	v.background = gtk.NewDrawingArea()
	v.background.SetDrawFunc(func(_ *gtk.DrawingArea, cr *cairo.Context, _, _ int) {
		if !v.closed && !v.p.Done() {
			paintStatusBackground(cr, v.current())
		}
	})
	card.SetChild(v.background)
	v.root.Append(outer)
	card.AddOverlay(v.stage)
	top := gtk.NewBox(gtk.OrientationVertical, 0)
	top.AddCSSClass("story-top")
	top.SetVAlign(gtk.AlignStart)
	top.Append(v.bars.area)
	header := gtk.NewBox(gtk.OrientationHorizontal, 4)
	header.AddCSSClass("story-header")
	v.avatar = NewAvatar(v.h.Context(), v.g.SenderID, v.g.Name, 40)
	header.Append(v.avatar.Root)
	labels := gtk.NewBox(gtk.OrientationVertical, 2)
	labels.SetVAlign(gtk.AlignCenter)
	labels.SetMarginStart(4)
	v.name.SetEllipsize(pango.EllipsizeEnd)
	labels.Append(v.name)
	v.age = gtk.NewLabel("")
	v.age.SetXAlign(0)
	v.age.AddCSSClass("story-age")
	labels.Append(v.age)
	header.Append(labels)
	v.playBtn = statusButton(storyPause, i18n.T("Pause"), func() { v.root.GrabFocus(); v.togglePause() })
	header.Append(v.playBtn)
	v.volume = statusButton(storySound, i18n.T("Mute"), func() {
		v.muted = !v.muted
		if v.video.live() {
			v.video.mf.SetMuted(v.muted)
		}
		if v.muted {
			setStoryIcon(v.volume, storyQuiet, i18n.T("Unmute"))
		} else {
			setStoryIcon(v.volume, storySound, i18n.T("Mute"))
		}
	})
	header.Append(v.volume)
	v.menu = statusMenu(iconMenu, i18n.T("Menu"), "story-control")
	statusPopup(v.menu, statusOption{"dialog-warning-symbolic", i18n.T("Report"), func() { v.h.Toast(i18n.T("To report this status, open it in WhatsApp on your phone.")) }}, statusOption{"view-conceal-symbolic", i18n.T("Hide"), func() {
		if t := statusTabOf(v.h); t != nil {
			t.setHidden(v.g.SenderID, true)
		}
		v.close()
	}})
	header.Append(v.menu)
	top.Append(header)
	card.AddOverlay(top)
	footer := gtk.NewBox(gtk.OrientationVertical, 0)
	footer.SetVAlign(gtk.AlignEnd)
	footer.AddCSSClass("story-footer")
	v.caption.SetLines(4)
	v.caption.SetEllipsize(pango.EllipsizeEnd)
	v.caption.SetWrapMode(pango.WrapWordChar)
	footer.Append(v.caption)
	v.buildResponses()
	footer.Append(v.actions)
	v.buildOwner(header, footer)
	card.AddOverlay(footer)
	// A portrait like a phone's screen, but never narrower than the rows
	// over it need: in a short window the reply row reached out of the
	// card, where it is cut off (status_card_layout.go).
	frame := newStoryCardBox(card, top, footer)
	frame.SetMarginTop(8)
	frame.SetMarginBottom(8)
	outer.SetChild(frame)
	v.retry = gtk.NewButtonWithLabel(i18n.T("Retry"))
	v.retry.SetHAlign(gtk.AlignCenter)
	v.retry.SetVAlign(gtk.AlignCenter)
	v.retry.SetMarginTop(86)
	v.retry.SetVisible(false)
	v.retry.ConnectClicked(v.showItem)
	card.AddOverlay(v.retry)
	closeBtn := statusButton(iconSidePanelClose, i18n.T(storyCloseTip), v.close)
	closeBtn.SetHAlign(gtk.AlignEnd)
	closeBtn.SetVAlign(gtk.AlignStart)
	closeBtn.AddCSSClass("story-close")
	outer.AddOverlay(closeBtn)
	v.previous = statusButton(storyLeft, i18n.T("Previous"), v.prev)
	v.forward = statusButton(storyRight, i18n.T("Next"), v.next)
	v.previous.SetHAlign(gtk.AlignStart)
	v.forward.SetHAlign(gtk.AlignEnd)
	for _, b := range []*gtk.Button{v.previous, v.forward} {
		b.AddCSSClass("story-nav")
		outer.AddOverlay(b)
	}
}

func (v *storyViewer) buildResponses() {
	v.actions = gtk.NewBox(gtk.OrientationHorizontal, 4)
	v.actions.AddCSSClass("story-actions")
	v.reply = gtk.NewEntry()
	v.reply.SetHExpand(true)
	hint := i18n.T("Type a reply…")
	v.reply.SetPlaceholderText(hint)
	v.reply.SetMaxLength(4096)
	v.reply.SetHasFrame(false)
	// Room for the whole hint: the card is as wide as this row needs.
	v.reply.SetWidthChars(utf8.RuneCountInString(hint))
	v.reply.ConnectActivate(func() { v.respond(v.reply.Text(), false) })
	v.emoji = statusEmoji(v.h, func(s string) { v.reply.SetText(v.reply.Text() + s); v.reply.GrabFocus(); v.reply.SetPosition(-1) })
	v.actions.Append(v.emoji)
	v.quick = gtk.NewBox(gtk.OrientationHorizontal, 0)
	for _, s := range []string{"😍", "😂", "😮"} {
		b := gtk.NewButtonWithLabel(s)
		b.AddCSSClass("story-quick")
		b.ConnectClicked(func() { v.respond(s, false) })
		v.quick.Append(b)
	}
	// The field keeps the reactions' room when typing hides them (the
	// entry takes it): the card is as wide as this row needs and must not
	// change width with the first character typed.
	v.field = newStoryReplyField(v.reply, v.quick)
	v.field.AddCSSClass("story-field")
	v.actions.Append(v.field)
	v.heart = statusButton(storyHeart, i18n.T("Like"), func() { v.respond("", true) })
	v.send = statusButton(iconChatSend, i18n.T("Send"), func() { v.respond(v.reply.Text(), false) })
	v.send.AddCSSClass("story-send")
	v.actions.Append(v.heart)
	v.actions.Append(v.send)
	v.reply.ConnectChanged(func() {
		typing := strings.TrimSpace(v.reply.Text()) != ""
		showStoryReplyTail(v.field, !typing)
		v.heart.SetVisible(!typing)
		v.send.SetVisible(typing)
	})
	focus := gtk.NewEventControllerFocus()
	focus.ConnectEnter(v.pause)
	v.reply.AddController(focus)
	for _, b := range []*gtk.MenuButton{v.menu, v.emoji} {
		b.Connect("notify::active", func() {
			if b.Active() {
				v.pause()
			}
		})
	}
}

func (v *storyViewer) editing() bool {
	if w := v.h.Window(); w != nil && w.Focus() != nil {
		f := gtk.BaseWidget(w.Focus())
		return f.IsAncestor(v.reply) || pollSameWidget(f, v.reply)
	}
	return false
}

func (v *storyViewer) pause() {
	if !v.closed && !v.p.Paused() {
		v.togglePause()
	}
}

func (v *storyViewer) updatePlayback() {
	paused := v.p.Paused()
	if v.playingSet && v.playState == paused {
		return
	}
	v.playState, v.playingSet = paused, true
	if paused {
		setStoryIcon(v.playBtn, storyPlay, i18n.T("Play"))
	} else {
		setStoryIcon(v.playBtn, storyPause, i18n.T("Pause"))
	}
}

func statusAge(d time.Duration) string {
	switch {
	case d < time.Minute:
		return i18n.T("Just now")
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	default:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
}

func (v *storyViewer) updateCard(m model.Message, kind view.StoryKind) {
	if v.itemID != "" {
		v.drafts[v.itemID] = v.reply.Text()
	}
	v.itemID = m.ID
	v.background.QueueDraw()
	font := int32(0)
	if m.StatusStyle != nil {
		font = m.StatusStyle.Font
	}
	for i, f := range statusFonts {
		setClass(&v.text.Widget, fmt.Sprint("font", i), f == font)
	}
	setClass(&v.text.Widget, "long-text", len([]rune(m.Text)) > 100)
	v.reply.SetText(v.drafts[m.ID])
	v.send.SetVisible(strings.TrimSpace(v.reply.Text()) != "")
	v.heart.SetVisible(!v.send.Visible())
	showStoryReplyTail(v.field, !v.send.Visible())
	v.actions.SetVisible(!m.FromMe)
	v.menu.SetVisible(!m.FromMe)
	_, canManage := v.h.Backend().(model.MessageActions)
	v.remove.SetVisible(m.FromMe && canManage)
	v.remove.SetSensitive(true)
	v.viewers.SetVisible(m.FromMe && canManage)
	if m.FromMe && canManage {
		v.viewers.SetLabel(i18n.T("Views"))
		v.loadViewers()
	}
	v.age.SetText(statusAge(v.now().Sub(m.At)))
	v.volume.SetVisible((kind == view.StoryVideo || kind == view.StoryAudio) && m.Media != nil && !m.Media.GIF)
	v.retry.SetVisible(false)
	v.reply.SetSensitive(true)
	v.heart.SetSensitive(true)
	v.send.SetSensitive(true)
	v.quick.SetSensitive(true)
	if _, ok := v.likes[m.ID]; !ok && m.Reactions != nil {
		for _, r := range m.Reactions.Items {
			if r.FromMe && r.Emoji == "❤️" {
				v.likes[m.ID] = true
			}
		}
	}
	v.updateHeart()
	v.navigation()
}

func (v *storyViewer) updateHeart() {
	v.liked = v.likes[v.itemID]
	setClass(&v.heart.Widget, "liked", v.liked)
	if v.liked {
		setStoryIcon(v.heart, storyLiked, i18n.T("Unlike"))
	} else {
		setStoryIcon(v.heart, storyHeart, i18n.T("Like"))
	}
}

func (v *storyViewer) navigation() {
	v.previous.SetVisible(v.p.Index() > 0 || v.groupIndex > 0)
	v.forward.SetVisible(v.p.Index()+1 < v.p.Len() || v.groupIndex+1 < len(v.queue))
}

func (v *storyViewer) moveGroup(step int) bool {
	i := v.groupIndex + step
	for i >= 0 && i < len(v.queue) && len(v.queue[i].Updates) == 0 {
		i += step
	}
	if i < 0 || i >= len(v.queue) {
		return false
	}
	v.groupIndex = i
	v.g = v.queue[i]
	paused := v.p.Paused()
	v.p = view.NewStoryPlayer(len(v.g.Updates))
	v.p.SetPaused(paused)
	index := firstUnseenStatus(v.g, statusViewedOf(v.h).ids)
	if step < 0 {
		index = len(v.g.Updates) - 1
	}
	for ; index > 0; index-- {
		v.p.Next()
	}
	v.avatar.Update(v.g.SenderID, v.g.Name)
	v.name.SetText(v.g.Name)
	v.showItem()
	return true
}

func statusContext(h *Host) context.Context {
	if c := h.Context(); c != nil && c.Ctx != nil {
		return c.Ctx
	}
	return context.Background()
}

func (v *storyViewer) respond(text string, heart bool) {
	text = strings.TrimSpace(text)
	if v.closed || (!heart && text == "") || !v.send.Sensitive() {
		return
	}
	svc, ok := v.h.Backend().(model.StatusResponses)
	if !ok {
		v.h.Toast(i18n.T("Not available"))
		return
	}
	v.pause()
	id, like := v.itemID, !v.liked
	v.reply.SetSensitive(false)
	v.heart.SetSensitive(false)
	v.send.SetSensitive(false)
	v.quick.SetSensitive(false)
	ctx, cancel := context.WithTimeout(statusContext(v.h), 45*time.Second)
	post := hostPost(v.h)
	go func() {
		defer cancel()
		var err error
		if heart {
			err = svc.LikeStatus(ctx, id, like)
		} else {
			err = svc.ReplyStatus(ctx, id, text)
		}
		post(func() {
			if err == nil && heart {
				v.likes[id] = like
			}
			if v.closed {
				return
			}
			if err != nil {
				v.h.Toast(i18n.T("Couldn't send. Try again."))
			} else if !heart {
				delete(v.drafts, id)
				v.h.Toast(i18n.T("Reply sent"))
			}
			if v.itemID != id {
				return
			}
			v.reply.SetSensitive(true)
			v.heart.SetSensitive(true)
			v.send.SetSensitive(true)
			v.quick.SetSensitive(true)
			if err == nil && !heart {
				v.reply.SetText("")
			}
			v.updateHeart()
		})
	}()
}
