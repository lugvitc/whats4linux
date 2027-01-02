package gtkui

import (
	"context"
	"errors"
	"strings"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/emoji"
	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

var iconReactFace = iconDef{24, "M12 2a10 10 0 1 1 0 20 10 10 0 1 1 0-20ZM12 4a8 8 0 1 0 0 16 8 8 0 1 0 0-16ZM10 10a1.25 1.25 0 1 1-2.5 0 1.25 1.25 0 1 1 2.5 0ZM16.5 10a1.25 1.25 0 1 1-2.5 0 1.25 1.25 0 1 1 2.5 0ZM7 14h10a5.5 5.5 0 0 1-10 0Z"}

// Reactions (React MessageItem.tsx + EmojiPickerLazy reactions mode): the
// message-menu "React" entry and the hover button beside the bubble
// open a quick bar of WhatsApp's six reactions (our current one
// highlighted) with a "+" that expands the full emoji tray. A pick toggles
// (picking our current reaction removes it), shows optimistically and is
// sent off the main thread; a failure rolls our entry back and toasts.
//
// Entry point for other tasks (T7 menu, T9 pill): openReactionPicker(h,
// anchor, chat, m) opens the picker for m anchored to any widget;
// closeReactionPicker(h) closes it. Both are main-thread only and no-ops
// without model.MessageActions.

const (
	reactPickerKey   = "m3.reactpicker"
	reactGenKey      = "m3.reactgen"
	reactTrayWidth   = 420 // .wa-reaction-picker width
	reactTimeout     = 20 * time.Second
	reactFailedToast = "Couldn't send reaction"

	reactActionOrder = 30
	quickReactPartID = "quickreact"
	reactActionID    = "react"
	shotReactQuick   = "m3-react"
	shotReactFull    = "m3-react-full"
)

func init() { registerReactions() }

// registerReactions registers the "React" message action, the hover
// quick-react part and their screenshot actions (init; tests call it
// after isolateExtensions).
func registerReactions() {
	registerMessageAction(MessageAction{
		ID: reactActionID, Label: "React", Icon: &iconReactFace, Order: reactActionOrder,
		Visible: func(a MessageActionCtx) bool { return canReactIn(a.Host, a.Chat, a.Msg) },
		Activate: func(a MessageActionCtx) {
			openReactionPicker(a.Host, a.Anchor, a.Chat, a.Msg)
		},
	})
	registerBubblePart(BubblePartSpec{ID: quickReactPartID, Slot: SlotSide, New: newQuickReactPart})
	// A logout drops the picker with the other extension state: take its
	// popover off the old bubble first.
	registerEventHandler(model.EventLoggedOut, reactPickerKey, func(h *Host, _ model.Event) {
		if p, ok := h.Ext(reactPickerKey, nil).(*reactionPicker); ok {
			p.detach()
			p.focus.drop() // drops the widgets it holds
		}
	})
	registerScreenshotAction(shotReactQuick, func(h *Host, done func(error)) { shotReact(h, false, done) })
	registerScreenshotAction(shotReactFull, func(h *Host, done func(error)) { shotReact(h, true, done) })
}

// messageActions is h's backend as model.MessageActions (ok false
// without one).
func messageActions(h *Host) (model.MessageActions, bool) {
	ma, ok := h.Backend().(model.MessageActions)
	return ma, ok
}

// canReactIn reports whether m can get a reaction from us here (not in a
// group we left or with a contact we blocked: view.CanReact).
func canReactIn(h *Host, chat model.Chat, m model.Message) bool {
	return uploadOf(h, m.ID) == nil && reactable(h, chat, m)
}

func reactable(h *Host, chat model.Chat, m model.Message) bool {
	if _, ok := messageActions(h); !ok {
		return false
	}
	return view.CanReact(m, chat, sendLockFor(h, chat.ID))
}

// sameReaction reports whether a and b are the same reaction, ignoring
// emoji variation selectors (a stored "❤" equals a picked "❤️").
func sameReaction(a, b string) bool {
	strip := func(s string) string { return strings.ReplaceAll(s, "️", "") }
	return a != "" && strip(a) == strip(b)
}

// reactionPickerChoice is what to send when picked is chosen while our
// current reaction is mine: the same emoji in any tone removes it (""),
// as the quick bar highlights it (sameBase).
func reactionPickerChoice(mine, picked string) string {
	if sameBase(mine, picked) {
		return ""
	}
	return view.ToggleReaction(mine, picked)
}

// reactionSetsEqual compares reaction sets by value (nil equals empty).
func reactionSetsEqual(a, b *model.ReactionSet) bool {
	var ai, bi []model.Reaction
	if a != nil {
		ai = a.Items
	}
	if b != nil {
		bi = b.Items
	}
	if len(ai) != len(bi) {
		return false
	}
	for i := range ai {
		if ai[i] != bi[i] {
			return false
		}
	}
	return true
}

// rollbackReactions undoes a failed optimistic reaction on cur. When prev
// is the set this very call replaced (ownPrev) and cur still equals (by
// value) what we set, prev comes back whole. Otherwise, while our own
// entry is still what we sent, only our entry returns to prevMine, so
// other senders' reactions stay (prev may predate them: it can be an
// earlier call's confirmed set). Otherwise (our reaction changed since,
// e.g. from the phone) cur is kept.
func rollbackReactions(cur, optimistic, prev *model.ReactionSet, self, sent, prevMine string, ownPrev bool) *model.ReactionSet {
	if ownPrev && reactionSetsEqual(cur, optimistic) {
		return prev
	}
	if view.MyReaction(cur) != sent {
		return cur
	}
	return view.ApplyReaction(cur, self, prevMine, true)
}

// reactKey identifies a message across chats.
func reactKey(chatID, msgID string) string { return chatID + "\x00" + msgID }

// reactBase is what a failure rolls back to while reactions to one message
// are in flight: the set before the first of them, advanced by each one
// that succeeds (calls complete in order).
type reactBase struct {
	prev     *model.ReactionSet
	prevMine string
	owner    uint64 // gen of the call that replaced prev (0: prev is a confirmed set)
	n        int    // calls in flight
}

// reactState is the per-Host sender state. One queue keeps React calls
// in order; gens counts local reactions per message while any is in
// flight, so only the newest failing one rolls back (both entries go when
// the last call finishes). Main thread only (the queue runs the calls).
type reactState struct {
	gens     map[string]uint64
	inflight map[string]*reactBase
	echo     map[string]model.Event // newest timed own echo seen while calls were in flight
	queue    serialQueue
}

func reactStateOf(h *Host) *reactState {
	return hostExt(h, reactGenKey, func() *reactState {
		return &reactState{gens: map[string]uint64{}, inflight: map[string]*reactBase{}, echo: map[string]model.Event{}}
	})
}

// stashOwnEcho keeps the newest (by At) echo of our own reaction that
// arrived while React calls for its message were in flight; reactDone
// replays it once the last call finished, so a change made on our phone
// meanwhile is not lost. Echoes without a time cannot be ordered and are
// dropped (the optimistic state wins).
func stashOwnEcho(h *Host, ev model.Event) {
	if ev.At.IsZero() || len(ev.MessageIDs) == 0 {
		return
	}
	rs := reactStateOf(h)
	key := reactKey(ev.ChatID, ev.MessageIDs[0])
	if rs.inflight[key] == nil {
		return
	}
	if prev, ok := rs.echo[key]; ok && prev.At.After(ev.At) {
		return
	}
	rs.echo[key] = ev
}

// sendReaction toggles picked on message msgID of chat: optimistic update
// through Host.UpdateMessage, then MessageActions.React off the main
// thread, in order. A failure of the newest local reaction to the message
// rolls our entry back to the last confirmed state (rollbackReactions)
// and toasts; EventReaction (T9) brings the backend's echo.
func sendReaction(h *Host, chatID, msgID, picked string) {
	ma, ok := messageActions(h)
	if !ok || chatID == "" || msgID == "" || picked == "" {
		return
	}
	self := h.SelfJID()
	var prev, optimistic *model.ReactionSet
	prevMine := ""
	if cur, ok := h.Message(chatID, msgID); ok {
		prev, prevMine = cur.Reactions, view.MyReaction(cur.Reactions)
	}
	sent := reactionPickerChoice(prevMine, picked)
	if sent == "" && prevMine == "" {
		return // removing a reaction we do not have
	}
	h.UpdateMessage(chatID, msgID, func(m model.Message) model.Message {
		optimistic = view.ApplyReaction(m.Reactions, self, sent, true)
		m.Reactions = optimistic
		return m
	})
	rs := reactStateOf(h)
	key := reactKey(chatID, msgID)
	rs.gens[key]++
	gen := rs.gens[key]
	base := rs.inflight[key]
	if base == nil {
		base = &reactBase{prev: prev, prevMine: prevMine, owner: gen}
		rs.inflight[key] = base
	}
	base.n++
	ctx := context.Background()
	post := func(f func()) { f() }
	if c := h.Context(); c != nil {
		if c.Ctx != nil {
			ctx = c.Ctx
		}
		if c.Post != nil {
			post = c.Post
		}
	}
	rs.queue.push(func() {
		cctx, cancel := context.WithTimeout(ctx, reactTimeout)
		err := ma.React(cctx, chatID, msgID, sent)
		cancel()
		if err != nil && ctx.Err() != nil {
			return // shutting down
		}
		post(func() { reactDone(h, chatID, msgID, gen, optimistic, self, sent, err) })
	})
}

// reactDone finishes one React call on the main thread (see sendReaction).
func reactDone(h *Host, chatID, msgID string, gen uint64, optimistic *model.ReactionSet, self, sent string, err error) {
	rs := reactStateOf(h)
	key := reactKey(chatID, msgID)
	base := rs.inflight[key]
	if base == nil {
		return // logged out meanwhile
	}
	newest := rs.gens[key] == gen
	if base.n--; base.n <= 0 {
		delete(rs.inflight, key)
		delete(rs.gens, key)
		if echo, ok := rs.echo[key]; ok {
			delete(rs.echo, key)
			defer onReactionEvent(h, echo) // after our own outcome: newest by At wins
		}
	}
	if err == nil {
		base.prev, base.prevMine, base.owner = optimistic, sent, 0
		return
	}
	if newest {
		h.UpdateMessage(chatID, msgID, func(m model.Message) model.Message {
			m.Reactions = rollbackReactions(m.Reactions, optimistic, base.prev, self, sent, base.prevMine, base.owner == gen)
			return m
		})
	}
	if errors.Is(err, model.ErrOffline) { // a timeout keeps the generic toast
		h.Toast(i18n.T(settingsErrOffline))
		return
	}
	h.Toast(i18n.T(reactFailedToast))
}

// --- picker ---

// reactionPicker is the Host's reaction popover: the quick bar and the
// lazily built tray. A new popover is parented to each anchor; the
// content moves between them. Main thread only.
type reactionPicker struct {
	h       *Host
	content *gtk.Box
	bar     *gtk.Box
	quick   []*gtk.Button
	quickEm []string
	more    *gtk.Button
	tray    *emojiTray
	pop     *gtk.Popover

	chatID, msgID string
	pick          func(seq string) // gets the emoji instead of a message (call_gestures.go)
	anchor        gtk.Widgetter
	noAutohide    bool        // screenshots: popovers without an input grab
	focus         focusReturn // the focus before the picker opened
}

func reactionPickerOf(h *Host) *reactionPicker {
	return hostExt(h, reactPickerKey, func() *reactionPicker { return newReactionPicker(h) })
}

func newReactionPicker(h *Host) *reactionPicker {
	p := &reactionPicker{h: h}
	p.content = gtk.NewBox(gtk.OrientationVertical, 8)
	p.content.AddCSSClass("reaction-picker")
	p.bar = gtk.NewBox(gtk.OrientationHorizontal, 2)
	p.bar.AddCSSClass("reaction-bar")
	p.bar.SetHAlign(gtk.AlignStart)
	for i := range emoji.QuickReactions {
		b := gtk.NewButton()
		b.AddCSSClass("flat")
		b.AddCSSClass("reaction-quick")
		l := gtk.NewLabel("")
		l.AddCSSClass("emoji-glyph")
		b.SetChild(l)
		i := i
		b.ConnectClicked(func() {
			if i < len(p.quickEm) {
				p.picked(p.quickEm[i])
			}
		})
		p.quick = append(p.quick, b)
		p.bar.Append(b)
	}
	p.more = gtk.NewButton()
	p.more.AddCSSClass("flat")
	p.more.AddCSSClass("reaction-more")
	p.more.SetTooltipText(i18n.T("More reactions"))
	p.more.SetChild(newIcon(iconEmojiMore, 20, "reaction-more-icon"))
	p.more.ConnectClicked(p.expand)
	p.bar.Append(p.more)
	p.content.Append(p.bar)
	return p
}

// openReactionPicker opens the reaction picker for m of chat, anchored to
// anchor (the bubble, the hover button or the reactions pill). It does
// nothing without model.MessageActions, without an anchor, or when m
// cannot get reactions (view.CanReact). Main thread only.
func openReactionPicker(h *Host, anchor gtk.Widgetter, chat model.Chat, m model.Message) {
	if anchor == nil || !canReactIn(h, chat, m) {
		return
	}
	closeReactionDetails(h)
	reactionPickerOf(h).open(anchor, chat.ID, m)
}

// closeReactionPicker closes h's reaction picker if it is open.
func closeReactionPicker(h *Host) {
	if v, ok := h.Ext(reactPickerKey, nil).(*reactionPicker); ok {
		v.close()
	}
}

// isOpen reports whether the picker is shown.
func (p *reactionPicker) isOpen() bool { return p.pop != nil && p.pop.IsVisible() }

func (p *reactionPicker) open(anchor gtk.Widgetter, chatID string, m model.Message) {
	if p.isOpen() { // moving to another message keeps the first focus
		p.focus.retarget(anchor)
	} else {
		p.focus.capture(anchor)
	}
	p.detach()
	p.chatID, p.msgID, p.anchor = chatID, m.ID, anchor
	p.refreshQuick(view.MyReaction(m.Reactions))
	if p.tray != nil {
		gtk.BaseWidget(p.tray.Root()).SetVisible(false)
		p.more.SetVisible(true)
	}
	pop := guardPopover(gtk.NewPopover())
	pop.AddCSSClass("reaction-popover")
	repeatEntrance(pop)
	pop.SetHasArrow(false)
	pop.SetPosition(gtk.PosTop)
	pop.SetAutohide(!p.noAutohide)
	pop.SetChild(p.content)
	pop.SetParent(anchor)
	pop.ConnectClosed(func() {
		if p.pop == pop { // not replaced by an open on another message
			p.focus.restoreSoon()
		}
		coreglib.IdleAdd(func() {
			if p.pop == pop && !pop.IsVisible() {
				p.detach()
			}
		})
	})
	p.pop = pop
	showPopover(pop)
}

// detach takes the content out of the current popover and unparents it.
func (p *reactionPicker) detach() {
	if p.pop == nil {
		return
	}
	pop := p.pop
	p.pop, p.anchor = nil, nil
	if pop.IsVisible() {
		pop.Popdown()
	}
	pop.SetChild(nil)
	pop.Unparent()
	if p.tray != nil {
		p.tray.Reset()
	}
}

// close hides the picker and gives the focus back.
func (p *reactionPicker) close() {
	if p.isOpen() {
		p.pop.Popdown()
		p.focus.restore()
	}
}

// refreshQuick shows the quick reactions (skin tone applied to toneable
// ones), highlighting ours.
func (p *reactionPicker) refreshQuick(mine string) {
	tone := emojiState(p.h).State().Tone
	p.quickEm = p.quickEm[:0]
	for i, q := range emoji.QuickReactions {
		seq := q
		if e, ok := emoji.Lookup(q); ok {
			seq = e.WithTone(tone)
		}
		p.quickEm = append(p.quickEm, seq)
		if l, ok := p.quick[i].Child().(*gtk.Label); ok {
			l.SetText(seq)
		}
		setClass(&p.quick[i].Widget, "selected", sameBase(mine, seq))
	}
}

// sameBase reports whether a and b are variants (tone, FE0F) of one emoji.
func sameBase(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	ea, oka := emoji.Lookup(a)
	eb, okb := emoji.Lookup(b)
	if oka && okb {
		return ea.Char == eb.Char
	}
	return sameReaction(a, b)
}

// expand shows the full tray under the quick bar.
func (p *reactionPicker) expand() {
	if p.tray == nil {
		p.tray = newEmojiTray(p.h, p.picked)
		p.tray.onEscape = p.close
		p.content.Append(p.tray.Root())
	}
	p.tray.prepare(reactTrayWidth)
	gtk.BaseWidget(p.tray.Root()).SetVisible(true)
	p.more.SetVisible(false)
	p.tray.entry.GrabFocus()
}

// picked sends seq for the message the picker was opened on and closes it.
func (p *reactionPicker) picked(seq string) {
	chatID, msgID := p.chatID, p.msgID
	p.close()
	if p.pick != nil {
		p.pick(seq)
		return
	}
	sendReaction(p.h, chatID, msgID, seq)
}

// --- hover quick-react button (SlotSide) ---

// quickReactPart is the reaction button beside the bubble (visible on row
// hover through the side slot's CSS).
type quickReactPart struct {
	h   *Host
	btn *gtk.Button
	b   BubbleBinding
	ok  bool
}

func newQuickReactPart(h *Host) BubblePart {
	q := &quickReactPart{h: h}
	q.btn = gtk.NewButton()
	q.btn.AddCSSClass("quick-react")
	q.btn.SetVAlign(gtk.AlignEnd)
	q.btn.SetTooltipText(i18n.T("React"))
	// A click leaves the focus where it was (the composer): a focused
	// button would keep its row's :focus-within and stay shown after the
	// pointer left. Tab still reaches it (keyboard users).
	q.btn.SetFocusOnClick(false)
	q.btn.SetChild(newIcon(iconReactFace, 20, "quick-react-glyph"))
	q.btn.ConnectClicked(q.activate)
	return q
}

func (q *quickReactPart) Root() gtk.Widgetter { return q.btn }

func (q *quickReactPart) sameBinding(prev, next BubbleBinding) bool {
	return prev.Host == next.Host &&
		prev.Chat.ID == next.Chat.ID &&
		prev.Chat.Kind == next.Chat.Kind &&
		prev.Msg.ID == next.Msg.ID &&
		prev.Msg.ChatID == next.Msg.ChatID &&
		prev.Msg.FromMe == next.Msg.FromMe &&
		prev.Msg.Status == next.Msg.Status &&
		prev.Msg.Deleted == next.Msg.Deleted &&
		prev.Msg.Kind == next.Msg.Kind
}

// Bind keeps the button's room beside a message of ours that is not sent
// yet: the bubble must not get narrower the moment it is.
func (q *quickReactPart) Bind(b BubbleBinding) bool {
	q.b, q.ok = b, canReactIn(b.Host, b.Chat, b.Msg)
	q.btn.SetSensitive(q.ok)
	q.btn.SetOpacity(map[bool]float64{true: 1}[q.ok])
	if q.ok || !b.Msg.FromMe {
		return q.ok
	}
	sent := b.Msg
	sent.Status = model.StatusSent
	return reactable(b.Host, b.Chat, sent)
}

func (q *quickReactPart) Unbind() {
	if p, ok := q.h.Ext(reactPickerKey, nil).(*reactionPicker); ok {
		// The button shows another message next: the focus does not go
		// back to it.
		p.focus.forget(q.btn)
		if p.anchor != nil && coreglib.InternObject(p.anchor).Native() == coreglib.InternObject(q.btn).Native() {
			p.close()
		}
	}
	q.b, q.ok = BubbleBinding{}, false
}

func (q *quickReactPart) activate() {
	if !q.ok {
		return
	}
	if p, ok := q.h.Ext(reactPickerKey, nil).(*reactionPicker); ok && p.isOpen() && p.msgID == q.b.Msg.ID {
		p.close() // React: the button toggles the picker
		return
	}
	m := q.b.Msg
	if cur, ok := q.h.Message(q.b.Chat.ID, m.ID); ok {
		m = cur
	}
	openReactionPicker(q.h, q.btn, q.b.Chat, m)
}

// --- screenshots ---

var errNoReactTarget = errors.New("no message to react to in the open chat (use --select)")

// shotReact opens the reaction picker on the newest message with
// reactions on screen (else the newest reactable one), expanded when
// full.
func shotReact(h *Host, full bool, done func(error)) {
	if h == nil || h.chat == nil {
		done(errNoReactTarget)
		return
	}
	chat, ok := h.OpenChat()
	if !ok {
		done(errNoReactTarget)
		return
	}
	var target *timelineRow
	for _, w := range h.chat.bound {
		if w.msg == nil || !canReactIn(h, chat, *w.msg) || !rowOnScreen(h.chat, w) {
			continue
		}
		if target == nil || betterReactTarget(*w.msg, *target.msg) {
			target = w
		}
	}
	if target == nil {
		done(errNoReactTarget)
		return
	}
	p := reactionPickerOf(h)
	p.noAutohide = true // no input event to grab with
	openReactionPicker(h, target.bubble, chat, *target.msg)
	if p.pop == nil {
		done(errNoReactTarget)
		return
	}
	if full {
		p.expand()
		// Re-show at the final size (a popover grown while shown is not
		// always redrawn before a capture).
		p.pop.Popdown()
		showPopover(p.pop)
	}
	done(nil)
}

// rowOnScreen reports whether w's bubble lies inside the timeline viewport
// (the list keeps rows bound off screen too).
func rowOnScreen(v *ChatView, w *timelineRow) bool {
	b, ok := gtk.BaseWidget(w.bubble).ComputeBounds(v.list)
	if !ok {
		return false
	}
	return b.Y() >= 0 && b.Y()+b.Height() <= float32(v.list.Height())
}

// betterReactTarget prefers messages with reactions, then newer ones.
func betterReactTarget(a, b model.Message) bool {
	ra, rb := a.Reactions != nil && len(a.Reactions.Items) > 0, b.Reactions != nil && len(b.Reactions.Items) > 0
	if ra != rb {
		return ra
	}
	return model.CursorOf(b).Before(model.CursorOf(a))
}
