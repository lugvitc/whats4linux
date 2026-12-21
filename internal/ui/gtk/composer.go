package gtkui

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/emoji"
	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Composer geometry (ChatInput.tsx): textarea "p-2", up to 6 lines.
const (
	composerPad      = 8
	composerMaxLines = 6
)

// Typing presence and group member loading.
const (
	// typingIdle: "paused" follows this long after the last keystroke.
	typingIdle = 3 * time.Second
	// typingRefresh re-sends "composing" during long typing so the other
	// side's indicator does not expire; keystrokes in between send nothing.
	typingRefresh = 10 * time.Second
	// presenceTimeout bounds one SetTyping call.
	presenceTimeout = 10 * time.Second
	// membersTimeout bounds one GroupMembers + Self lookup.
	membersTimeout = 20 * time.Second
	// membersRetry is the pause after a failed member lookup before the next
	// "@" tries again.
	membersRetry = 10 * time.Second
)

// composer is the message input row: a rounded pill (emoji icon, text,
// attach icon) and a round send button, plus @mention suggestions and typing
// presence for the open chat (optional model.GroupMembers and
// model.TypingSender capabilities). Main-thread only.
type composer struct {
	c           *Context
	root        *gtk.Box
	view        *gtk.TextView
	buf         *gtk.TextBuffer
	scroll      *gtk.ScrolledWindow
	placeholder *gtk.Label
	send        *gtk.Button
	batchSend   func() // attachment editor temporarily owns the send button
	popup       *mentionPopup
	emojiPop    *emojiPopup
	preedit     bool
	quiet       int // > 0 while the composer itself rewrites the buffer

	chat            model.Chat
	members         memberCache
	mentions        []draftMention
	mentionTag      *gtk.TextTag
	restoreMentions bool
	dismissed       int // "@" offset whose suggestions Escape closed; -1 = none
	emojiClosed     int // ":" offset whose suggestions Escape closed; -1 = none
	typing          *typingNotifier
	hasAt           bool // skip mention lookups on ordinary cursor movement
	hasColon        bool // skip emoji lookups on ordinary edits
	hasText         bool // non-whitespace text at the last control update

	// onSend receives the text: sendRejected keeps it, sendCleared clears
	// it now, sendHeld keeps it with the composer locked (see hold).
	onSend func(text string) sendOutcome

	held   bool     // a send of the open chat owns the composer (Send disabled, text read-only)
	locked bool     // the open chat cannot take messages (setLocked)
	row    *gtk.Box // the input row (accessories, text, Send)

	controls       *gtk.Box
	mic, clock     *gtk.Button
	micDevice      string
	micPicker      *gtk.MenuButton
	micPickerLabel *gtk.Label
	micReveal      *gtk.Revealer // the recording-source menu's slide
	recorder       *voiceRecording

	acc         composerAccessories // registered accessories (composerslots.go)
	attach      *gtk.MenuButton     // attach menu (registered attach items)
	attachItems []attachEntry
}

func newComposer(c *Context) *composer {
	k := &composer{c: c, dismissed: -1}

	k.view = gtk.NewTextView()
	k.view.AddCSSClass("composer-input")
	k.view.SetWrapMode(gtk.WrapWordChar)
	k.view.SetAcceptsTab(false)
	k.view.SetTopMargin(composerPad)
	k.view.SetBottomMargin(composerPad)
	k.view.SetLeftMargin(composerPad)
	k.view.SetRightMargin(composerPad)
	k.buf = k.view.Buffer()

	k.scroll = gtk.NewScrolledWindow()
	k.scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	k.scroll.SetPropagateNaturalHeight(true)
	k.scroll.SetChild(k.view)
	k.scroll.SetHExpand(true)
	k.scroll.SetVAlign(gtk.AlignCenter)
	// The scrolled window is never shorter than its vertical scrollbar's
	// minimum (46 px with the default theme), taller than one line of
	// text with its margins (33 px): a filling text view drew the line at
	// its top, 6.5 px above the pill's middle. Centred in the viewport it
	// is only as tall as its text until it needs to scroll (then it fills
	// the viewport and scrolls as before).
	k.view.SetVAlign(gtk.AlignCenter)
	// The strips around a short text view still focus it, with the text
	// cursor; the scroll bar (past composerMaxLines) keeps the arrow.
	k.scroll.SetCursorFromName("text")
	gtk.BaseWidget(k.scroll.VScrollbar()).SetCursorFromName("default")
	strip := gtk.NewGestureClick()
	strip.ConnectPressed(func(int, float64, float64) { k.view.GrabFocus() })
	k.scroll.AddController(strip)
	// Cap at 6 lines once the font is known.
	k.view.ConnectRealize(func() {
		layout := k.view.CreatePangoLayout("Xg")
		_, lh := layout.PixelSize()
		if lh <= 0 {
			lh = 20
		}
		k.scroll.SetMaxContentHeight(composerMaxLines*lh + 2*composerPad)
	})

	field := gtk.NewOverlay()
	field.SetChild(k.scroll)
	field.SetHExpand(true)
	field.SetVAlign(gtk.AlignCenter)
	// The placeholder sits exactly where typed text appears.
	k.addPlaceholder(field)

	pill := gtk.NewBox(gtk.OrientationHorizontal, 0)
	k.controls = pill
	pill.SetHExpand(true)
	pill.SetVAlign(gtk.AlignFill)
	// The emoji and attach icons are decorative until accessories with
	// their IDs replace them (attach items turn the attach icon into a
	// menu button).
	var attach gtk.Widgetter = k.newAttachButton(extensions.attachItems)
	if attach == nil {
		attach = newIcon(iconChatAttach, 24, "composer-icon")
	}
	k.buildSlot(pill, extensions, ComposerAttach, accessoryAttach, attach)
	k.buildSlot(pill, extensions, ComposerLeft, accessoryEmoji, newIcon(iconChatEmoji, 24, "composer-icon"))
	pill.Append(field)

	k.send = gtk.NewButton()
	k.send.AddCSSClass("send-button")
	k.send.SetChild(newIcon(iconChatSend, 24, ""))
	k.send.SetVAlign(gtk.AlignCenter)
	k.send.SetCursorFromName("pointer")
	k.send.SetTooltipText(i18n.T("Send"))
	k.send.ConnectClicked(func() {
		if k.batchSend != nil {
			k.batchSend()
			return
		}
		if k.recorder != nil {
			k.finishRecording()
			return
		}
		k.submit()
	})

	row := gtk.NewBox(gtk.OrientationHorizontal, 0)
	row.AddCSSClass("composer-pill")
	row.Append(pill)
	k.mic = composerAction(iconMic, i18n.T("Record voice message"), k.startRecording)
	k.clock = composerAction(iconComposerClock, i18n.T("Disappearing messages"), func() {
		if p := openChatInfo(k.c.host(), k.chat); p != nil {
			p.timerRequested = true
			if p.loaded {
				p.showRequestedTimer()
			}
		}
	})
	row.Append(k.mic)
	k.micPicker = k.newMicDeviceButton()
	k.clock.AddCSSClass("timer-action")
	row.Append(k.clock)
	row.ConnectUnmap(k.cancelRecording)
	row.AddController(newShortcuts("Escape", func() bool {
		if k.recorder == nil {
			return false
		}
		k.cancelRecording()
		k.focus()
		return true
	}))
	row.Append(k.send)
	k.row = row
	if above := extensions.composerFor(ComposerAbove); len(above) > 0 {
		// Reply bar / attachment preview above the input row.
		bar := gtk.NewBox(gtk.OrientationVertical, 0)
		bar.AddCSSClass("composer-above")
		k.buildSlot(bar, extensions, ComposerAbove, "", nil)
		row.AddCSSClass("composer-row")
		k.root = gtk.NewBox(gtk.OrientationVertical, 0)
		k.root.Append(bar)
		k.root.Append(row)
	} else {
		k.root = row
	}
	k.root.AddCSSClass("composer")

	k.popup = newMentionPopup(c, k.view)
	k.popup.onPick = k.insertMention
	k.emojiPop = newEmojiPopup(k.view)
	k.emojiPop.onPick = k.insertEmoji
	k.emojiClosed, k.dismissed = -1, -1
	k.typing = newTypingNotifier(k.presenceFunc(), afterMain)

	k.trackMentions()
	k.buf.ConnectChanged(k.edited)
	k.buf.NotifyProperty("cursor-position", k.updateMentions)
	k.buf.NotifyProperty("cursor-position", k.updateEmojiSuggest)
	k.view.ConnectPreeditChanged(func(s string) { k.preedit = s != "" })

	keys := gtk.NewEventControllerKey()
	keys.SetPropagationPhase(gtk.PhaseCapture)
	keys.ConnectKeyPressed(func(keyval, _ uint, state gdk.ModifierType) bool {
		return k.key(keyval, state)
	})
	k.view.AddController(keys)
	// Clicking elsewhere closes the suggestions (the popover does not
	// autohide so that typing continues in the text view).
	focus := gtk.NewEventControllerFocus()
	focus.ConnectLeave(k.popup.hide)
	k.view.AddController(focus)

	k.updateAttach()
	k.sync()
	return k
}

// key handles a key press in the text view; true consumes it.
func (k *composer) key(keyval uint, state gdk.ModifierType) bool {
	if k.emojiPop.visible() {
		switch mentionKeyAction(keyval, state) {
		case mentionUp:
			k.emojiPop.move(-1)
			return true
		case mentionDown:
			k.emojiPop.move(1)
			return true
		case mentionPick:
			return k.emojiPop.pickSelected()
		case mentionDismiss:
			k.dismissEmoji()
			return true
		}
	}
	if k.popup.visible() {
		switch mentionKeyAction(keyval, state) {
		case mentionUp:
			k.popup.move(-1)
			return true
		case mentionDown:
			k.popup.move(1)
			return true
		case mentionPick:
			return k.popup.pickSelected()
		case mentionDismiss:
			k.dismissMentions()
			return true
		}
	}
	if !isEnterKey(keyval) || !enterSends(state, k.preedit, k.enterIsSend()) {
		return false
	}
	k.submit()
	return true
}

type mentionKey int

const (
	mentionNone mentionKey = iota
	mentionUp
	mentionDown
	mentionPick
	mentionDismiss
)

// mentionKeyAction maps a key to what it does while suggestions are shown:
// Up/Down move, Enter/Tab pick, Escape closes; anything else (including
// Shift+Enter, which inserts a newline) goes to the text.
func mentionKeyAction(keyval uint, state gdk.ModifierType) mentionKey {
	mods := state & (gdk.ShiftMask | gdk.ControlMask | gdk.AltMask | gdk.SuperMask)
	switch keyval {
	case gdk.KEY_Up, gdk.KEY_KP_Up:
		return mentionUp
	case gdk.KEY_Down, gdk.KEY_KP_Down:
		return mentionDown
	case gdk.KEY_Escape:
		return mentionDismiss
	case gdk.KEY_Tab, gdk.KEY_KP_Tab:
		if mods == 0 {
			return mentionPick
		}
	}
	if isEnterKey(keyval) && mods == 0 {
		return mentionPick
	}
	return mentionNone
}

func isEnterKey(keyval uint) bool {
	return keyval == gdk.KEY_Return || keyval == gdk.KEY_KP_Enter || keyval == gdk.KEY_ISO_Enter
}

// sendsOnEnter: Enter sends, Shift+Enter inserts a newline, and Enter that
// commits an input-method composition is left to the input method (the
// default EnterIsSend preference; see enterSends).
func sendsOnEnter(state gdk.ModifierType, preedit bool) bool {
	return enterSends(state, preedit, true)
}

// enterIsSend is the EnterIsSend preference (default true).
func (k *composer) enterIsSend() bool {
	if k.c == nil {
		return true
	}
	return k.c.prefsState().get().EnterIsSend
}

// sendEnabled reports whether Send is enabled for text: non-blank text,
// or a registered send enabler (an attachment preview).
func (k *composer) sendEnabled(text string) bool {
	if strings.TrimSpace(text) != "" {
		return true
	}
	return extensions.sendEnabled(k.chat.ID)
}

// sendOutcome is what onSend did with the text.
type sendOutcome int

const (
	sendRejected sendOutcome = iota // nothing sent; the text stays
	sendCleared                     // sent (or queued): clear the text now
	sendHeld                        // a send owns the text until it ends (setHeld)
)

// setHeld locks (or unlocks) the composer while a send of the open chat
// is in flight: Send and the attach menu are disabled and the text is
// read-only, so the text and the options it was sent with stay as they
// were. The chat view owns the per-chat holds (sendflow.go).
func (k *composer) setHeld(on bool) {
	k.held = on
	k.view.SetEditable(!on)
	if k.attach != nil {
		k.attach.SetSensitive(!on)
	}
	k.sync()
}

func (k *composer) displayText() string {
	start, end := k.buf.Bounds()
	return k.buf.Text(start, end, false)
}

// cursor is the caret's character offset.
func (k *composer) cursor() int { return k.buf.IterAtMark(k.buf.GetInsert()).Offset() }

// setText replaces the buffer without counting as typing.
func (k *composer) setText(text string) {
	k.quiet++
	k.buf.SetText(text)
	k.restoreMentions = k.chat.Kind == model.ChatGroup && strings.Contains(text, "@")
	k.showDraftMentions()
	k.quiet--
	k.popup.hide()
}

// sync updates the placeholder and send button after an edit.
func (k *composer) sync() {
	k.syncControls(k.displayText())
}

func (k *composer) syncControls(t string) {
	k.hasText = strings.TrimSpace(t) != ""
	if k.placeholder.Visible() != (t == "") {
		k.placeholder.SetVisible(t == "")
		// Invalidate the whole field when swapping the overlay for text.
		// The placeholder extends above and beyond the first typed glyph.
		k.controls.QueueDraw()
	}
	if k.batchSend != nil {
		return
	}
	ready := k.sendEnabled(t)
	recording := k.recorder != nil
	k.send.SetVisible(ready || recording)
	k.send.SetSensitive(!k.held && (ready || recording) && (!recording || !k.recorder.finishing))
	k.mic.SetVisible(!ready && !recording)
	k.mic.SetSensitive(!k.held)
	_, timer := k.c.host().Backend().(model.DisappearingSetter)
	k.clock.SetVisible(timer && k.hasText && !recording && hasDisappearingTimer(k.chat))
}

// borrowSend moves the existing chat send control into the attachment
// editor, with its click routed to the batch until returnSend.
func (k *composer) borrowSend(send func()) *gtk.Button {
	k.cancelRecording()
	k.row.Remove(k.send)
	k.send.SetVisible(true)
	k.batchSend = send
	k.send.SetSensitive(true)
	return k.send
}

func (k *composer) returnSend() {
	k.batchSend = nil
	k.row.Append(k.send)
	k.sync()
}

// edited runs after every buffer change: user edits drive typing presence.
func (k *composer) edited() {
	if k.quiet == 0 {
		k.restoreMentions = false
	}
	// Only crossing empty/whitespace boundaries changes the controls.
	// Other state changes (recording, lock, attachments) call sync directly.
	t := k.displayText()
	k.hasAt = strings.Contains(t, "@")
	k.hasColon = strings.Contains(t, ":")
	if (t == "") != k.placeholder.Visible() || (strings.TrimSpace(t) != "") != k.hasText {
		k.syncControls(t)
	}
	if k.quiet > 0 {
		return
	}
	if !k.hasText {
		k.typing.stop()
	} else {
		k.typing.keystroke(k.presenceChat())
	}
	k.refreshMentions(t)
	k.refreshEmoji(k.text())
}

func (k *composer) submit() {
	t := k.text()
	if k.held || k.locked || !k.sendEnabled(t) || k.onSend == nil {
		return
	}
	if k.onSend(t) == sendCleared {
		k.typing.stop()
		k.setText("")
	}
}

// setLocked disables the input row while the open chat cannot take
// messages (a blocked contact, a group we left; the reason shows above it)
// and enables it again; the text is kept.
func (k *composer) setLocked(on bool) {
	if k.locked == on {
		return
	}
	k.locked = on
	if on {
		k.cancelRecording()
	}
	k.row.SetSensitive(!on)
	if on {
		k.popup.hide()
		k.typing.stop()
	}
}

// clear empties the input (on chat switch).
func (k *composer) clear() { k.setText("") }

// restore puts back an unsent draft unless the user already typed again.
func (k *composer) restore(text string) {
	if k.text() == "" {
		k.setText(text)
	}
}

func (k *composer) focus() { k.view.GrabFocus() }

// setChat switches the composer to chat: the previous chat gets "paused" if
// we were typing there, and its member list is dropped.
func (k *composer) setChat(chat model.Chat) {
	if chat.ID == k.chat.ID {
		k.chat = chat
		return
	}
	k.typing.stop()
	k.popup.hide()
	k.cancelRecording()
	k.chat = chat
	k.members.reset(chat.ID)
	if chat.Kind == model.ChatGroup && chat.ID != "" && !chat.IsParent {
		k.members.get(k)
	}
	k.dismissed = -1
	k.acc.setChat(chat)
	k.updateAttach()
	k.sync()
}

// presenceChat is the chat that gets typing presence ("" = none).
func (k *composer) presenceChat() string {
	switch k.chat.Kind {
	case model.ChatDirect, model.ChatGroup:
		if !k.chat.IsParent {
			return k.chat.ID
		}
	}
	return ""
}

// presenceFunc returns the typing notifier's sender: calls go off the main
// thread, in order, through one queue.
func (k *composer) presenceFunc() func(chatID string, composing bool) {
	var q serialQueue
	return func(chatID string, composing bool) {
		c := k.c
		if c == nil || c.Backend == nil {
			return
		}
		ts, ok := c.Backend.(model.TypingSender)
		if !ok {
			return
		}
		q.push(func() {
			ctx, cancel := context.WithTimeout(c.Ctx, presenceTimeout)
			defer cancel()
			if err := ts.SetTyping(ctx, chatID, composing); err != nil && c.Ctx.Err() == nil {
				log.Printf("chat %s: set typing %v: %v", chatID, composing, err)
			}
		})
	}
}

// --- @mentions ---

// updateMentions shows or hides the suggestions for the "@query" at the caret.
func (k *composer) updateMentions() {
	if k.quiet > 0 {
		return
	}
	if k.hasAt && k.chat.Kind == model.ChatGroup {
		k.refreshMentions(k.displayText())
	}
}

func (k *composer) refreshMentions(t string) {
	if !k.hasAt || k.chat.Kind != model.ChatGroup {
		k.dismissed = -1
		k.popup.hide()
		return
	}
	q, start, ok := view.MentionQuery(t, k.cursor())
	if !ok {
		k.dismissed = -1
		k.popup.hide()
		return
	}
	for _, m := range k.mentions {
		if start >= m.start && start < m.end {
			k.popup.hide()
			return
		}
	}
	if start == k.dismissed {
		k.popup.hide()
		return
	}
	members, ready := k.members.get(k)
	if !ready {
		k.popup.hide() // shown when the members arrive
		return
	}
	cands := view.MentionCandidates(members, q, view.MaxMentionCandidates)
	if len(cands) == 0 {
		k.popup.hide()
		return
	}
	k.popup.show(cands, k.caretRect(start))
}

// caretRect is the location of the character at offset in text-view widget
// coordinates (the popup points at the "@", so it stays put while typing).
func (k *composer) caretRect(offset int) gdk.Rectangle {
	loc := k.view.IterLocation(k.buf.IterAtOffset(offset))
	x, y := k.view.BufferToWindowCoords(gtk.TextWindowWidget, loc.X(), loc.Y())
	return gdk.NewRectangle(x, y, max(loc.Width(), 1), max(loc.Height(), 1))
}

func (k *composer) dismissMentions() {
	if _, start, ok := view.MentionQuery(k.displayText(), k.cursor()); ok {
		k.dismissed = start
	}
	k.popup.hide()
}

// --- ":" emoji suggestions ---

// updateEmojiSuggest follows cursor moves (the popup points at the token).
func (k *composer) updateEmojiSuggest() {
	if k.quiet > 0 || !k.hasColon {
		return
	}
	k.refreshEmoji(k.text())
}

// refreshEmoji shows or hides the ":query" suggestions at the caret.
func (k *composer) refreshEmoji(t string) {
	if !k.hasColon {
		k.emojiClosed = -1
		k.emojiPop.hide()
		return
	}
	q, start, ok := view.EmojiQuery(t, k.cursor())
	if !ok {
		k.emojiClosed = -1
		k.emojiPop.hide()
		return
	}
	if start == k.emojiClosed {
		k.emojiPop.hide()
		return
	}
	matches := emoji.Search(q, emojiSuggestMax)
	if len(matches) == 0 {
		k.emojiPop.hide()
		return
	}
	k.emojiPop.show(matches, k.caretRect(start))
}

// dismissEmoji hides the suggestions of the token at the caret until it is
// edited again.
func (k *composer) dismissEmoji() {
	if _, start, ok := view.EmojiQuery(k.text(), k.cursor()); ok {
		k.emojiClosed = start
	}
	k.emojiPop.hide()
}

// insertEmoji replaces the ":query" token at the caret with e, carrying the
// picker's skin tone.
func (k *composer) insertEmoji(e emoji.Emoji) {
	rs := []rune(k.text())
	cur := k.cursor()
	_, start, ok := view.EmojiQuery(string(rs), cur)
	if !ok {
		return
	}
	end := cur
	for end < len(rs) && view.IsEmojiQueryRune(rs[end]) {
		end++
	}
	seq := e.Char
	if h := k.c.host(); h != nil {
		if st := emojiState(h); st != nil {
			seq = e.WithTone(st.State().Tone)
		}
	}
	k.quiet++
	k.buf.Delete(k.buf.IterAtOffset(start), k.buf.IterAtOffset(end))
	k.buf.Insert(k.buf.IterAtMark(k.buf.GetInsert()), seq)
	k.quiet--
	k.hasColon = strings.Contains(k.text(), ":")
	k.emojiClosed = -1
	k.emojiPop.hide()
	k.sync()
	k.focus()
}

// memberCache loads local suggestions on group open and refreshes them off
// the main thread. The generation keeps late results out of other chats.
type memberCache struct {
	chatID   string
	gen      int
	members  []view.Member
	loaded   bool
	loading  bool
	failedAt time.Time
}

func (m *memberCache) reset(chatID string) {
	*m = memberCache{chatID: chatID, gen: m.gen + 1}
}

// get returns the best available suggestions while a refresh is pending.
// Back off after a failed refresh without losing local suggestions.
func (m *memberCache) get(k *composer) ([]view.Member, bool) {
	if m.loaded && m.failedAt.IsZero() {
		return m.members, true
	}
	c := k.c
	if c == nil || c.Post == nil || m.loading || m.chatID == "" {
		return m.members, m.loaded
	}
	gm, ok := c.Backend.(model.GroupMembers)
	if !ok {
		return m.members, m.loaded
	}
	now := time.Now()
	if c.Now != nil {
		now = c.Now()
	}
	if !m.failedAt.IsZero() && now.Sub(m.failedAt) < membersRetry {
		return m.members, m.loaded
	}
	m.loading = true
	gen, id := m.gen, m.chatID
	self := c.host().SelfJID()
	var lid string
	if s := c.host().sidebar; s != nil {
		lid = s.selfLID
	}
	go func() {
		ctx, cancel := context.WithTimeout(ctxOf(c), membersTimeout)
		defer cancel()
		if self == "" {
			p, _ := c.Backend.Self(ctx)
			self, lid = p.JID, p.LID
		}
		if cached, ok := c.Backend.(model.CachedGroupMembers); ok {
			if ms := cached.CachedGroupMembers(ctx, id); len(ms) > 0 {
				suggestions := groupSuggestions(ms, self, lid)
				c.Post(func() {
					if gen == m.gen && m.loading {
						m.show(k, suggestions)
					}
				})
			}
		}
		ms, err := gm.GroupMembers(ctx, id)
		suggestions := groupSuggestions(ms, self, lid)
		c.Post(func() { m.arrived(k, gen, suggestions, err, now) })
	}()
	return m.members, m.loaded
}

func (m *memberCache) arrived(k *composer, gen int, members []view.Member, err error, at time.Time) {
	if gen != m.gen {
		return // chat switched meanwhile
	}
	m.loading = false
	if err != nil {
		if ctxOf(k.c).Err() == nil {
			log.Printf("chat %s: group members: %v", m.chatID, err)
		}
		m.failedAt = at
		return
	}
	m.failedAt = time.Time{}
	m.show(k, members)
}

func (m *memberCache) show(k *composer, members []view.Member) {
	if m.loaded && sameMembers(m.members, members) {
		return
	}
	var selected string
	if i := k.popup.selected(); i >= 0 && i < len(k.popup.members) {
		selected = k.popup.members[i].User()
	}
	m.members, m.loaded = members, true
	if h := k.c.host(); h != nil && h.chat != nil && h.chat.input == k {
		h.chat.ctl.typingChanged()
		if h.sidebar != nil && h.sidebar.typing[m.chatID] != nil {
			h.sidebar.refreshTyping(m.chatID, h.sidebar.now())
		}
	}
	k.showDraftMentions()
	k.updateMentions()
	if selected != "" && k.popup.visible() {
		for i, candidate := range k.popup.members {
			if candidate.User() == selected {
				k.popup.list.SelectRow(k.popup.list.RowAtIndex(i))
				break
			}
		}
	}
}

// groupSuggestions derives picker choices only. The backend independently
// checks the current roster before setting the group notification flag.
func groupSuggestions(ms []model.Member, self, lid string) []view.Member {
	members := mentionMembers(ms, self)
	for i, m := range ms {
		if members[i].Self || (lid != "" && sameUser(m.JID, lid)) {
			members[i].Self = true
			if model.CanMentionAll(len(ms), m.IsAdmin || m.IsSuperAdmin) {
				return append([]view.Member{{All: true}}, members...)
			}
		}
	}
	return members
}

// mentionMembers converts group members into mention members; selfJID
// marks our own entry (compared by number, ignoring the device).
func mentionMembers(ms []model.Member, selfJID string) []view.Member {
	self := view.JIDUser(selfJID)
	out := make([]view.Member, 0, len(ms))
	for _, m := range ms {
		user := view.JIDUser(m.JID)
		out = append(out, view.Member{JID: m.JID, Name: m.Name, Phone: m.Phone, Self: (self != "" && user == self) || (selfJID != "" && selfJID == m.JID)})
	}
	return out
}

// --- typing presence ---

// typingNotifier turns keystrokes into throttled chat presence: "composing"
// on the first keystroke (and again every typingRefresh while typing),
// "paused" after typingIdle without keystrokes or on stop (send, emptied
// input, chat switch). Main-thread only.
type typingNotifier struct {
	send  func(chatID string, composing bool)
	after func(d time.Duration, f func()) (cancel func())
	now   func() time.Time

	chat      string
	composing bool
	sentAt    time.Time
	cancel    func()
}

func newTypingNotifier(send func(string, bool), after func(time.Duration, func()) func()) *typingNotifier {
	return &typingNotifier{send: send, after: after, now: time.Now}
}

// keystroke records typing in chatID ("" = a chat without presence).
func (t *typingNotifier) keystroke(chatID string) {
	if chatID != t.chat {
		t.stop()
		t.chat = chatID
	}
	if chatID == "" {
		return
	}
	now := t.now()
	if !t.composing || now.Sub(t.sentAt) >= typingRefresh {
		t.composing, t.sentAt = true, now
		t.send(chatID, true)
	}
	if t.cancel != nil {
		t.cancel()
	}
	t.cancel = t.after(typingIdle, t.stop)
}

// stop sends "paused" if we were composing.
func (t *typingNotifier) stop() {
	if t.cancel != nil {
		t.cancel()
		t.cancel = nil
	}
	if t.composing {
		t.composing = false
		t.send(t.chat, false)
	}
}

// afterMain runs f on the GTK main loop after d; cancel is safe to call
// after f ran.
func afterMain(d time.Duration, f func()) func() {
	var src coreglib.SourceHandle
	done := false
	src = coreglib.TimeoutAdd(uint(d.Milliseconds()), func() {
		done = true
		f()
	})
	return func() {
		if !done {
			done = true
			coreglib.SourceRemove(src)
		}
	}
}

// serialQueue runs functions one at a time, in order, on a goroutine that
// exists only while there is work. A long stall drops the oldest entries.
type serialQueue struct {
	mu      sync.Mutex
	q       []func()
	running bool
}

const maxQueued = 32

func (s *serialQueue) push(f func()) {
	s.mu.Lock()
	if len(s.q) == maxQueued {
		s.q = append(s.q[:0], s.q[1:]...)
	}
	s.q = append(s.q, f)
	if s.running {
		s.mu.Unlock()
		return
	}
	s.running = true
	s.mu.Unlock()
	go s.drain()
}

func (s *serialQueue) drain() {
	for {
		s.mu.Lock()
		if len(s.q) == 0 {
			s.running = false
			s.mu.Unlock()
			return
		}
		f := s.q[0]
		s.q = s.q[1:]
		s.mu.Unlock()
		f()
	}
}
