package gtkui

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// History paging, copied from ChatDetail.tsx (PAGE_SIZE).
const (
	chatPageSize = 50
	// olderRetryDelay throttles loadOlder after a failed fetch so a scroll
	// position near the top does not hammer a failing backend.
	olderRetryDelay = 2 * time.Second
	// maxEarlyStatus bounds status updates remembered for messages that are
	// not (yet) in the timeline, e.g. a receipt that beats SendText's reply.
	maxEarlyStatus = 256
	// readDelay batches read receipts: messages seen within this window go
	// out in one MarkRead call.
	readDelay = 500 * time.Millisecond
	// readRetry is when a failed read-receipt batch is sent once more.
	readRetry = 5 * time.Second
	// maxNames bounds the remembered display names (cleared when full).
	maxNames = 4096
	// nameRetryBase and nameRetryMax bound retries of display-name lookups
	// that failed transiently: failure delays double from base up to max.
	nameRetryBase = time.Second
	nameRetryMax  = 30 * time.Second
	// nameAutoRetries bounds automatic timer retries after a transient
	// lookup failure. After they are spent, a later render may try again
	// once the backoff has elapsed, without polling on every render.
	nameAutoRetries = 3
	// maxJumpPages bounds the older pages JumpToMessage loads.
	maxJumpPages = 20
	// jumpPagesBeforeWindow is how many older pages a jump loads before it
	// asks a model.MessageWindower for a window around the message.
	jumpPagesBeforeWindow = 2
)

// rowUpdate tells the surface why the rows changed, which decides scrolling.
type rowUpdate int

const (
	updReset   rowUpdate = iota // chat opened / first page: jump to bottom
	updOlder                    // older history prepended: keep position
	updNew                      // incoming message: follow only if at bottom
	updSent                     // own message appended: always go to bottom
	updInPlace                  // status change: no scrolling
	updWindow                   // timeline replaced by a window around a message: no following
	updNewer                    // newer history appended to a window: keep position
)

// chatSurface is what the controller needs from the widgets. ChatView
// implements it; tests use a recorder.
type chatSurface interface {
	setRows(rows []view.Row, upd rowUpdate)
	setLoading(loading bool)
	restoreDraft(text string)
	setTyping(text string)     // header subtitle; "" hides it
	namesChanged()             // a display name arrived: rebind visible rows
	rebind(key string)         // re-render one row although its value compares equal
	reveal(key string)         // scroll to a row and highlight it (JumpToMessage)
	revealAnimated(key string) // animate a quoted-message jump
	// setDetached tells whether the timeline is a window that does not
	// reach the newest message (live messages are not shown meanwhile).
	setDetached(detached bool)
}

// chatPatchSurface is an optional extension of chatSurface that applies a
// precomputed timelineDiff without re-diffing the full row list.
type chatPatchSurface interface {
	applyDiff(rows []view.Row, d timelineDiff, upd rowUpdate)
}

// afterFunc runs f on the main thread after d unless stop is called first.
type afterFunc func(d time.Duration, f func()) (stop func())

// chatController owns the open chat's messages and talks to the backend.
// It contains no widget code; all methods run on the GTK main thread and
// backend results come back through Context.Post.
type chatController struct {
	c *Context
	s chatSurface

	chat   model.Chat
	isOpen bool
	gen    int // bumps on open; async results from older generations are dropped

	uploads      []*uploadJob          // local, never used for paging, read receipts or storage
	sentUploads  map[string]sentUpload // files sent in this session, by message ID
	msgs         []model.Message
	rows         []view.Row     // last published rows (aligned with the surface)
	rowIdx       map[string]int // msgID -> index in rows (non-album message rows)
	msgIdx       map[string]int // msgID -> index in msgs
	hasAlbums    bool           // true when any published row groups multiple messages
	rowsValid    bool           // true when rows matches msgs and unread (see unreadChanged)
	rowsBuilt    time.Time      // when rows was last built in full: its day labels are of that day
	unreadKey    string         // key of inserted unread separator row, or ""
	unreadIdx    int            // index of inserted unread separator row in rows
	loaded       bool           // first page arrived (ok or error)
	loadingOlder bool
	hasMore      bool
	olderBlocked time.Time
	// A window around a message (showWindow) that does not reach the
	// newest message is detached: hasNewer, paged towards the newest with
	// loadNewer.
	hasNewer     bool
	loadingNewer bool
	newerBlocked time.Time
	// windowEnd is the newest message a detached window paged in (the
	// window's end, then each newer page's): loadNewer continues after it.
	// A row placed after it without paging (a window message retimed by
	// its send's server time) does not move it, so no history is skipped.
	windowEnd model.Cursor
	early     map[string]model.MessageStatus

	// after schedules main-thread timers (nil = time.AfterFunc + Post).
	after afterFunc

	typing     view.TypingState
	typingStop func()

	// Display names: contact lookups (address book/push name) win over
	// sender names seen in messages. Kept across chats.
	contactNames map[string]string
	senderNames  map[string]string
	looked       map[string]bool       // contact lookups started/settled
	nameRetries  map[string]*nameRetry // retry state for transient lookup failures
	namesGen     uint64                // bumped when looked-up names arrived (BubbleBinding.Names)
	namesPosted  bool                  // a coalesced names restyle is queued (gotName)

	// Read receipts: incoming messages not yet acknowledged, those seen and
	// waiting for the batch, those already sent, and the batch and retry
	// timers. seeded: the unread count of the opened chat was applied.
	unread      map[string]struct{}
	pendingRead map[string]struct{}
	acked       map[string]struct{}
	readStop    func()
	retryStop   func()
	seeded      bool

	// Our own JID (typing presence from our other devices is ignored),
	// fetched once off the main thread; atomics so no callback is posted.
	selfJID   atomic.Pointer[selfID]
	selfAsked atomic.Bool
	// session bumps on close (logout): name and self lookups started for
	// the previous account are dropped.
	session atomic.Int64

	refreshing   bool // a newest-page refetch is in flight
	refreshAgain bool // another refresh was asked for meanwhile
	window       int  // bumps when the timeline restarts (refresh gap, window, return to latest)

	jumping *jumpRequest // JumpToMessage in progress
}

// jumpRequest is a JumpToMessage waiting for its message to be loaded.
type jumpRequest struct {
	id      string
	gen     int
	pages   int // older pages requested so far
	done    func(found bool)
	animate bool
	// windowed: a window around the message was asked for (it is not asked
	// twice); windowing: that request is in flight.
	windowed, windowing bool
	// noPaging: only a window may bring the message (search results).
	noPaging bool
}

// selfID is our own JID as fetched during a session.
type selfID struct {
	session int64
	jid     string
}

// nameRetry is the backoff state of a JID whose name lookup failed
// transiently. Main thread only.
type nameRetry struct {
	failures int       // transient failures in this burst
	next     time.Time // earliest render-driven retry; zero when due
	autoLeft int       // automatic timer retries left in this burst
	stop     func()    // pending retry timer
}

func newChatController(c *Context, s chatSurface) *chatController {
	return &chatController{c: c, s: s}
}

// close forgets the open chat and everything learned about the account
// (logout): async results still in flight are dropped, timers stop, the
// timeline and typing line clear, and cached names and our own JID are
// forgotten. Read receipts not sent yet are dropped with the account.
func (k *chatController) close() {
	k.endJump(false)
	k.gen++
	k.restart()
	k.clearUploads()
	k.session.Add(1)
	k.chat, k.isOpen = model.Chat{}, false
	k.msgs, k.early = nil, nil
	k.invalidateRows()
	k.loaded, k.hasMore = false, false
	k.refreshing, k.refreshAgain = false, false
	k.resetRead()
	k.typing.Reset(false)
	k.typingChanged()
	k.contactNames, k.senderNames, k.looked = nil, nil, nil
	k.dropNameRetries()
	k.selfJID.Store(nil)
	k.selfAsked.Store(false)
	k.s.setRows(nil, updInPlace)
	k.s.setLoading(false)
	k.c.setActiveChat("")
}

// schedule runs f on the main thread after d; the returned stop cancels it.
func (k *chatController) schedule(d time.Duration, f func()) func() {
	if k.after != nil {
		return k.after(d, f)
	}
	var stopped atomic.Bool
	t := time.AfterFunc(d, func() {
		k.c.Post(func() {
			if !stopped.Load() {
				f()
			}
		})
	})
	return func() {
		stopped.Store(true)
		t.Stop()
	}
}

func (k *chatController) now() time.Time {
	if k.c != nil && k.c.Now != nil {
		return k.c.Now()
	}
	return time.Now()
}

func (k *chatController) chatID() string {
	if !k.isOpen {
		return ""
	}
	return k.chat.ID
}

// open resets the timeline for chat and fetches its latest page.
func (k *chatController) open(chat model.Chat) {
	k.flushRead() // receipts seen in the previous chat still go out
	k.endJump(false)
	k.gen++
	k.restart()
	k.chat, k.isOpen = chat, true
	k.msgs, k.early = nil, nil
	k.invalidateRows()
	k.loaded, k.hasMore = false, false
	k.refreshing, k.refreshAgain = false, false
	k.resetRead()
	k.typing.Reset(chat.Kind == model.ChatGroup)
	if h := k.c.host(); h != nil && h.sidebar != nil {
		if state := h.sidebar.typing[chat.ID]; state != nil {
			k.typing = state.Clone()
		}
	}
	k.typingChanged()
	k.loadSelf()
	k.s.setRows(nil, updReset)
	k.s.setLoading(true)
	k.c.setActiveChat(chat.ID)
	k.fetchFirstPage()
}

// restart starts a new timeline: pages in flight for the previous one are
// dropped when they land (k.window), paging state is reset and the
// timeline is attached to the newest message again.
func (k *chatController) restart() {
	k.window++
	k.loadingOlder, k.loadingNewer = false, false
	k.olderBlocked, k.newerBlocked = time.Time{}, time.Time{}
	k.setDetached(false)
}

// setDetached records whether the timeline is a detached window and tells
// the surface when that changes.
func (k *chatController) setDetached(d bool) {
	if k.hasNewer == d {
		return
	}
	k.hasNewer = d
	k.s.setDetached(d)
}

// fetchFirstPage fetches the newest page of the open chat (firstPage).
func (k *chatController) fetchFirstPage() {
	gen, win, c, id := k.gen, k.window, k.c, k.chat.ID
	go func() {
		msgs, err := c.Backend.FetchMessages(c.Ctx, id, chatPageSize, nil)
		c.Post(func() { k.firstPage(gen, win, msgs, err) })
	}()
}

func (k *chatController) firstPage(gen, win int, msgs []model.Message, err error) {
	if gen != k.gen || win != k.window {
		return // user switched chats (or restarted the timeline) meanwhile
	}
	k.loaded = true
	k.s.setLoading(false)
	if err != nil {
		if k.c.Ctx.Err() == nil {
			log.Printf("chat %s: fetch messages: %v", k.chat.ID, err)
		}
		k.publish(updReset)
		k.continueJump()
		return
	}
	// Like the React UI, keep paging while the last page was non-empty: a
	// short local history is where the backend asks the phone for more.
	k.hasMore = len(msgs) > 0
	// Live messages that arrived while the page was in flight are newer than
	// the page; AppendNew also replaces any the page already contains.
	k.msgs = k.withEarly(view.MergeMessages(msgs, k.msgs))
	if len(msgs) > 0 && !k.seeded {
		// Once per open: back from a window, acknowledged rows stay read.
		k.seedUnread(msgs, k.chat.Unread)
	}
	k.learnNames(k.msgs)
	k.publish(updReset)
	if k.refreshAgain {
		k.refreshAgain = false
		k.refresh()
	}
	k.continueJump()
}

// loadOlder fetches the page before the oldest loaded message. It reports
// whether a request was started.
func (k *chatController) loadOlder() bool {
	if !k.canLoadOlder() {
		return false
	}
	k.loadingOlder = true
	gen, win, c, id := k.gen, k.window, k.c, k.chat.ID
	cur := model.CursorOf(k.msgs[0])
	go func() {
		older, err := c.Backend.FetchMessages(c.Ctx, id, chatPageSize, &cur)
		c.Post(func() { k.olderPage(gen, win, older, err) })
	}()
	return true
}

func (k *chatController) olderPage(gen, win int, older []model.Message, err error) {
	if gen != k.gen {
		return
	}
	defer k.continueJump()
	if win != k.window {
		return // the timeline restarted meanwhile (its paging state was reset)
	}
	k.loadingOlder = false
	if err != nil {
		if k.c.Ctx.Err() == nil {
			log.Printf("chat %s: fetch older messages: %v", k.chat.ID, err)
		}
		k.olderBlocked = k.now().Add(olderRetryDelay)
		return
	}
	k.olderBlocked = time.Time{}
	k.hasMore = len(older) > 0 // only an empty page ends the history
	if len(older) == 0 {
		return
	}
	k.msgs = view.MergeOlder(k.msgs, k.withEarly(older))
	k.learnNames(older)
	k.publish(updOlder)
}

// apply handles the open chat's live events: new messages, status changes,
// edits, deletions and typing.
func (k *chatController) apply(ev model.Event) {
	if !k.isOpen {
		return
	}
	switch ev.Type {
	case model.EventNewMessage:
		if ev.Message == nil {
			return
		}
		k.uploadStored(ev.Message.ID)
		if ev.Message.ChatID != k.chat.ID {
			return
		}
		m := *ev.Message
		_, uploaded := k.sentUploads[m.ID]
		if k.loaded && k.hasMore && len(k.msgs) > 0 && model.CursorOf(m).Before(model.CursorOf(k.msgs[0])) {
			return // older than the loaded window: paging brings it in order
		}
		known := k.hasMsg(m.ID)
		if k.hasNewer && !known && k.afterWindow(m) {
			if m.FromMe && m.Status == model.StatusPending && !uploaded {
				// The echo of a send (any composer path): show it with
				// the newest messages. The end of an upload is no send.
				k.returnToLatest()
			} else {
				k.liveWhileDetached(m)
				return
			}
		}
		ownEcho := m.FromMe && m.Status == model.StatusPending // before an early receipt changes it
		m = k.withEarly([]model.Message{m})[0]
		appended := false
		if !known && k.canPatchIncremental() && len(k.msgs) > 0 &&
			!model.CursorOf(m).Before(model.CursorOf(k.msgs[len(k.msgs)-1])) {
			k.msgs = append(k.msgs, m)
			appended = true
		} else {
			k.msgs = view.AppendNew(k.msgs, m)
		}
		k.learnNames([]model.Message{m})
		if !m.FromMe && !m.Kind.IsNotice() {
			if !known {
				k.markUnread(m.ID) // a repeated event is not a new unread message
			}
			if k.typing.Stop(m.SenderID) {
				k.typingChanged()
			}
		}
		upd := updNew
		switch {
		case uploaded:
			upd = updInPlace // its row was there already
		case ownEcho:
			upd = updSent // the backend's echo of our own send
		}
		if appended {
			k.publishAppend(m, k.liveUpdate(upd))
		} else {
			k.publishIfLoaded(k.liveUpdate(upd))
		}
	case model.EventMessageStatus:
		if ev.ChatID != k.chat.ID || len(ev.MessageIDs) == 0 {
			return
		}
		if ev.Retry && ev.NewStatus == model.StatusPending {
			k.msgs = slices.Clone(k.msgs)
			for i, m := range k.msgs {
				if m.FromMe && (m.Status == model.StatusFailed || m.Status == model.StatusUnconfirmed) && slices.Contains(ev.MessageIDs, m.ID) {
					k.msgs[i].Status = model.StatusPending
				}
			}
			for _, id := range ev.MessageIDs {
				delete(k.early, id)
			}
			k.rememberEarly(ev.MessageIDs, ev.NewStatus)
			k.msgs = view.UpdateStatus(k.msgs, ev.MessageIDs, ev.NewStatus)
			k.publishIfLoaded(updInPlace)
			return
		}
		k.rememberEarly(ev.MessageIDs, ev.NewStatus)
		if k.tryPublishStatus(ev.MessageIDs, ev.NewStatus) {
			return
		}
		k.msgs = view.UpdateStatus(k.msgs, ev.MessageIDs, ev.NewStatus)
		k.publishIfLoaded(updInPlace)
	case model.EventMessageUpdate:
		// Edits and a send's server time carry the stored message; poll
		// tallies (no Message) are not shown before polls are.
		if ev.Message == nil || ev.Message.ChatID != k.chat.ID {
			return
		}
		old, found := k.messageFast(ev.Message.ID)
		if found && k.tryPublishMessageUpdate(old, *ev.Message) {
			return
		}
		if msgs, ok := view.ReplaceMessage(k.msgs, *ev.Message); ok {
			k.msgs = msgs
			upd := updInPlace
			if view.IsRetime(old.At, ev.Message.At) {
				upd = updNew // retimed (a send's server time) and re-placed: follow it at the bottom
			}
			k.publishIfLoaded(k.liveUpdate(upd))
		}
	case model.EventMessageDeleted:
		if ev.ChatID != k.chat.ID {
			return
		}
		if k.tryPublishDeleted(ev.MessageIDs) {
			return
		}
		if msgs, ok := view.MarkDeleted(k.msgs, ev.MessageIDs); ok {
			k.msgs = msgs
			k.publishIfLoaded(updInPlace)
		}
	case model.EventMessageRemoved:
		if ev.ChatID != k.chat.ID {
			return
		}
		if msgs, ok := removeMessages(k.msgs, ev.MessageIDs); ok {
			k.msgs = msgs
			k.publishIfLoaded(updInPlace)
		}
	case model.EventTyping:
		if ev.ChatID != k.chat.ID || k.isSelf(ev.SenderID) {
			return // our own other devices typing is not shown
		}
		k.typing.Apply(ev, k.now())
		k.typingChanged()
	}
}

// liveWhileDetached handles a new message that is not in a detached
// window: it is not shown (loadNewer or returnToLatest bring it in order)
// but an incoming one is unread, so its receipt goes out once it is seen.
// The page that reattaches the timeline may have been read before the
// message was stored, so attaching reconciles with the newest page
// (refreshAgain: every attach path runs the deferred refresh).
func (k *chatController) liveWhileDetached(m model.Message) {
	k.refreshAgain = true
	k.learnNames([]model.Message{m})
	if m.FromMe || m.Kind.IsNotice() {
		return
	}
	k.markUnread(m.ID)
	k.unreadChanged()
	if k.typing.Stop(m.SenderID) {
		k.typingChanged()
	}
}

// afterWindow reports whether m is not before the end of the detached
// window (windowEnd): newer paging brings it in order. A message inside
// the window's range is inserted in place.
func (k *chatController) afterWindow(m model.Message) bool {
	return !model.CursorOf(m).Before(k.windowEnd)
}

// liveUpdate is upd for a live change: a detached window never follows the
// bottom (the newest messages are not there).
func (k *chatController) liveUpdate(upd rowUpdate) rowUpdate {
	if k.hasNewer && (upd == updNew || upd == updSent) {
		return updInPlace
	}
	return upd
}

// --- windows (detached timelines) ---

// windower is the backend's model.MessageWindower, or nil.
func (k *chatController) windower() model.MessageWindower {
	mw, _ := k.c.Backend.(model.MessageWindower)
	return mw
}

// showWindow reveals message id: at once when it is loaded, else in a
// window of stored history around it that replaces the timeline (search
// results). done reports whether it was revealed; a newer jump, a chat
// switch or logout ends it with false.
func (k *chatController) showWindow(id string, done func(found bool)) {
	if !k.isOpen || (k.windower() == nil && !k.has(id)) {
		done(false)
		return
	}
	k.endJump(false)
	k.jumping = &jumpRequest{id: id, gen: k.gen, done: done, noPaging: true}
	k.continueJump()
}

// loadWindow asks for the window around j's message (windowLoaded).
func (k *chatController) loadWindow(j *jumpRequest, mw model.MessageWindower) {
	j.windowed, j.windowing = true, true
	c, chatID := k.c, k.chat.ID
	go func() {
		msgs, hasOlder, hasNewer, err := mw.MessagesAround(c.Ctx, chatID, j.id, model.DefaultWindowRadius)
		c.Post(func() { k.windowLoaded(j, msgs, hasOlder, hasNewer, err) })
	}()
}

// windowLoaded replaces the timeline with a window around j's message and
// continues j (which reveals it). A message that is not stored lets j go
// on paging older history (the phone may still have it).
func (k *chatController) windowLoaded(j *jumpRequest, msgs []model.Message, hasOlder, hasNewer bool, err error) {
	if k.jumping != j || j.gen != k.gen {
		return // superseded, chat switched or logged out meanwhile
	}
	j.windowing = false
	if err == nil && len(msgs) == 0 {
		err = model.ErrNotFound
	}
	if err != nil {
		if !errors.Is(err, model.ErrNotFound) {
			if k.c.Ctx.Err() == nil {
				log.Printf("chat %s: message window: %v", k.chat.ID, err)
			}
			k.endJump(false)
			return
		}
		k.continueJump()
		return
	}
	if !hasNewer {
		// The window reaches the newest stored message: keep live messages
		// that arrived after it was read.
		last := model.CursorOf(msgs[len(msgs)-1])
		var tail []model.Message
		for _, m := range k.msgs {
			if last.Before(model.CursorOf(m)) {
				tail = append(tail, m)
			}
		}
		msgs = view.MergeMessages(msgs, tail)
	}
	k.flushRead() // receipts of rows seen in the replaced timeline go out now
	k.restart()
	k.msgs = k.withEarly(msgs)
	k.hasMore = hasOlder
	k.windowEnd = model.CursorOf(msgs[len(msgs)-1])
	k.setDetached(hasNewer)
	k.learnNames(msgs)
	k.publish(updWindow)
	if !hasNewer && k.refreshAgain {
		// Attached: what was deferred while detached runs now (live
		// messages stored after the window was read are merged).
		k.refreshAgain = false
		k.refresh()
	}
	k.continueJump()
}

// loadNewer fetches the page after the newest loaded message of a detached
// window. It reports whether a request was started.
func (k *chatController) loadNewer() bool {
	mw := k.windower()
	if !k.isOpen || !k.loaded || !k.hasNewer || k.loadingNewer || len(k.msgs) == 0 || mw == nil {
		return false
	}
	if !k.newerBlocked.IsZero() && k.now().Before(k.newerBlocked) {
		return false
	}
	k.loadingNewer = true
	gen, win, c, id := k.gen, k.window, k.c, k.chat.ID
	cur := k.windowEnd
	go func() {
		newer, more, err := mw.MessagesAfter(c.Ctx, id, chatPageSize, cur)
		c.Post(func() { k.newerPage(gen, win, newer, more, err) })
	}()
	return true
}

func (k *chatController) newerPage(gen, win int, newer []model.Message, more bool, err error) {
	if gen != k.gen || win != k.window {
		return // another chat or timeline meanwhile
	}
	k.loadingNewer = false
	if err != nil {
		if k.c.Ctx.Err() == nil {
			log.Printf("chat %s: fetch newer messages: %v", k.chat.ID, err)
		}
		k.newerBlocked = k.now().Add(olderRetryDelay)
		return
	}
	k.newerBlocked = time.Time{}
	if len(newer) > 0 {
		k.windowEnd = model.CursorOf(newer[len(newer)-1])
		k.msgs = view.MergeMessages(k.msgs, k.withEarly(newer))
		k.learnNames(newer)
	}
	if !more {
		k.setDetached(false) // the newest message is loaded: live messages show again
	}
	if len(newer) > 0 || !more { // files on their way show with the newest message
		k.publish(updNewer)
	}
	if !more {
		if k.refreshAgain {
			k.refreshAgain = false
			k.refresh()
		}
	}
}

// returnToLatest leaves a detached window for the newest page (the "Return
// to latest messages" button, a send). Unread messages stay unread and
// acknowledged ones read: the chat's unread count is not seeded again.
func (k *chatController) returnToLatest() {
	if !k.isOpen || !k.loaded || !k.hasNewer {
		return
	}
	k.cancelJump() // the user left the window: a search result loading is moot
	k.flushRead()
	k.restart()
	k.msgs, k.loaded, k.hasMore = nil, false, false
	k.invalidateRows()
	// The newest page fetched now is what a deferred refresh would fetch.
	k.refreshAgain = false
	k.s.setLoading(true)
	k.fetchFirstPage()
}

// --- typing ---

// typingChanged shows the current typing line and re-arms the single expiry
// timer for the earliest entry.
func (k *chatController) typingChanged() {
	if k.typingStop != nil {
		k.typingStop()
		k.typingStop = nil
	}
	now := k.now()
	k.s.setTyping(k.typing.Text(k.typerName, now))
	at, ok := k.typing.NextExpiry(now)
	if !ok {
		return
	}
	gen := k.gen
	k.typingStop = k.schedule(at.Sub(now), func() {
		if gen != k.gen {
			return
		}
		k.typingStop = nil
		k.typingChanged()
	})
}

// --- names ---

// learnNames remembers the sender names of msgs (other people only; a
// number-only fallback name is not a name).
func (k *chatController) learnNames(msgs []model.Message) {
	for _, m := range msgs {
		if m.FromMe || m.SenderID == "" || !isRealName(m.SenderName) {
			continue
		}
		if k.senderNames == nil || len(k.senderNames) >= maxNames {
			k.senderNames = make(map[string]string)
		}
		k.senderNames[m.SenderID] = m.SenderName
	}
}

// blankDisplayName reports whether s renders empty: only whitespace,
// control/format characters, variation selectors or invisible filler
// letters (matching the backend/fake blank-name rules).
func blankDisplayName(s string) bool {
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) ||
			unicode.Is(unicode.Variation_Selector, r) {
			continue
		}
		switch r {
		case '\u115F', '\u1160', '\u3164', '\uFFA0', '\u2800':
			continue
		}
		return false
	}
	return true
}

// isRealName reports whether name is more than a formatted phone number
// (the backend's fallback for unknown senders) or an invisible placeholder.
func isRealName(name string) bool {
	if !utf8.ValidString(name) {
		return false
	}
	name = strings.TrimSpace(name)
	if name == "" || blankDisplayName(name) {
		return false
	}
	return strings.Trim(name, "+0123456789 -()") != ""
}

// isGroupJID reports whether jid is a well-formed group chat JID: valid
// UTF-8, exactly one '@', an ASCII case-insensitive "g.us" server, and a
// clean non-blank user part with an optional numeric :device suffix.
func isGroupJID(jid string) bool {
	if !utf8.ValidString(jid) || strings.Count(jid, "@") != 1 {
		return false
	}
	user, server, _ := strings.Cut(jid, "@")
	if !asciiEqualFold(server, "g.us") || user == "" {
		return false
	}
	if i := strings.IndexByte(user, ':'); i >= 0 {
		dev := user[i+1:]
		if dev == "" {
			return false
		}
		devNum := 0
		for k := 0; k < len(dev); k++ {
			c := dev[k]
			if c < '0' || c > '9' {
				return false
			}
			devNum = devNum*10 + int(c-'0')
			if devNum > 65535 {
				return false
			}
		}
		user = user[:i]
	}
	if user == "" {
		return false
	}
	for _, r := range user {
		if unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '.' || r == ':' {
			return false
		}
	}
	return !blankDisplayName(user)
}

// asciiEqualFold reports whether a and b match ignoring ASCII letter case.
func asciiEqualFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if 'A' <= ca && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if 'A' <= cb && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}

// validMentionName reports whether name is a clean display name for jid:
// more than a phone number and never a raw JID, server suffix, or a group
// JID's numeric user part.
func validMentionName(jid, name string) bool {
	if !utf8.ValidString(name) {
		return false
	}
	name = strings.TrimSpace(name)
	if !isRealName(name) || strings.EqualFold(name, strings.TrimSpace(jid)) {
		return false
	}
	lower := strings.ToLower(name)
	for _, suffix := range []string{"@g.us", "@s.whatsapp.net", "@lid", "@newsletter", "@broadcast"} {
		if strings.HasSuffix(lower, suffix) {
			return false
		}
	}
	if isGroupJID(jid) {
		if user, _, ok := strings.Cut(strings.TrimSpace(jid), "@"); ok && user != "" {
			if strings.EqualFold(name, user) {
				return false
			}
			if base, _, ok := strings.Cut(user, ":"); ok && base != "" && strings.EqualFold(name, base) {
				return false
			}
		}
	}
	return true
}

// nameOf resolves jid for mentions and the typing line: our profile, a contact name, a
// group chat already known to the sidebar, a sender name seen in messages,
// or the open chat's name. Unknown JIDs are looked up in the background;
// definitive results are remembered, transient failures retry with bounded
// backoff, and namesChanged follows a hit.
func (k *chatController) nameOf(jid string) (string, bool) {
	if jid == "" {
		return "", false
	}
	if h := k.c.host(); h != nil {
		if name := h.sidebar.ownMentionName(jid); name != "" {
			return name, true
		}
	}
	if n := k.contactNames[jid]; n != "" {
		return n, true
	}
	if isGroupJID(jid) {
		if h := k.c.host(); h != nil && h.sidebar != nil {
			if chat, ok := h.sidebar.list.chat(jid); ok && validMentionName(jid, chat.Name) {
				return strings.TrimSpace(chat.Name), true
			}
		}
	}
	k.lookup(jid)
	if n := k.senderNames[jid]; n != "" {
		return n, true
	}
	if k.isOpen && jid == k.chat.ID && validMentionName(jid, k.chat.Name) {
		return strings.TrimSpace(k.chat.Name), true
	}
	return "", false
}

func (k *chatController) typerName(jid string) string {
	return k.typingName(k.chat.ID, jid)
}

func (k *chatController) typingName(chatID, jid string) string {
	h := k.c.host()
	if h != nil && h.sidebar != nil {
		if chat, ok := h.sidebar.list.chat(jid); ok && isRealName(chat.Name) {
			return chat.Name
		}
	}
	if n, ok := k.nameOf(jid); ok {
		return n
	}
	// A group participant need not have a saved contact or a recent message.
	if h != nil && h.chat != nil && h.chat.input != nil {
		cache := &h.chat.input.members
		if cache.chatID == chatID {
			for _, m := range cache.members {
				if m.JID == jid && isRealName(m.Name) {
					return m.Name
				}
			}
		}
	}
	return ""
}

// lookup starts one background name lookup per JID. Group JIDs try the
// group namer, then group details, then the contact namer. Definitive
// outcomes are remembered; transient failures are retried with bounded
// backoff instead of leaving the fallback name for the whole session.
func (k *chatController) lookup(jid string) {
	group := isGroupJID(jid)
	var gn model.GroupNamer
	var gs model.GroupService
	var cn model.ContactNamer
	if group {
		gn, _ = k.c.Backend.(model.GroupNamer)
		gs, _ = k.c.Backend.(model.GroupService)
		cn, _ = k.c.Backend.(model.ContactNamer)
		if gn == nil && gs == nil && cn == nil {
			return
		}
	} else {
		cn, _ = k.c.Backend.(model.ContactNamer)
		if cn == nil {
			return
		}
	}
	c := k.c
	ctx := c.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil || k.looked[jid] {
		return
	}
	if r := k.nameRetries[jid]; r != nil {
		if !r.next.IsZero() && k.now().Before(r.next) {
			return // backoff: a render alone does not retry yet
		}
		if r.stop != nil {
			r.stop()
			r.stop = nil
		}
		r.next = time.Time{}
	}
	if k.looked == nil || len(k.looked) >= maxNames {
		k.looked = make(map[string]bool)
	}
	k.looked[jid] = true
	sess := k.session.Load()
	go func() {
		name, outcome := resolveMentionName(ctx, jid, group, gn, gs, cn)
		c.Post(func() {
			if sess == k.session.Load() { // else the account changed
				k.lookupDone(jid, name, outcome)
			}
		})
	}()
}

// lookupDone applies one completed name lookup on the main thread.
func (k *chatController) lookupDone(jid, name string, outcome mentionNameOutcome) {
	switch outcome {
	case mentionNameFound:
		k.dropNameRetry(jid)
		k.gotName(jid, name)
	case mentionNameMissing:
		k.dropNameRetry(jid)
		// looked stays set: the backends definitively know no display name.
	case mentionNameTransient:
		delete(k.looked, jid)
		k.retryNameLookup(jid)
	case mentionNameCanceled:
		// The caller's context ended (logout/shutdown) or the session
		// closed/ended: no retry.
	}
}

// dropNameRetry forgets a JID's retry state and cancels its timer.
func (k *chatController) dropNameRetry(jid string) {
	r := k.nameRetries[jid]
	if r == nil {
		return
	}
	if r.stop != nil {
		r.stop()
	}
	delete(k.nameRetries, jid)
}

// dropNameRetries cancels every pending retry timer and forgets retry state.
func (k *chatController) dropNameRetries() {
	for _, r := range k.nameRetries {
		if r.stop != nil {
			r.stop()
		}
	}
	k.nameRetries = nil
}

// retryNameLookup schedules a transiently failed lookup after a doubling
// backoff. Automatic timer retries are bounded; after that a later render
// may trigger the next attempt once the capped backoff has elapsed.
func (k *chatController) retryNameLookup(jid string) {
	if k.nameRetries == nil || len(k.nameRetries) >= maxNames {
		k.dropNameRetries()
		k.nameRetries = make(map[string]*nameRetry)
	}
	r := k.nameRetries[jid]
	if r == nil {
		r = &nameRetry{autoLeft: nameAutoRetries}
		k.nameRetries[jid] = r
	}
	if r.stop != nil {
		r.stop()
		r.stop = nil
	}
	r.failures++
	delay := nameRetryDelay(r.failures)
	r.next = k.now().Add(delay)
	if r.autoLeft > 0 {
		r.autoLeft--
		r.stop = k.schedule(delay, func() {
			if k.nameRetries[jid] != r {
				return
			}
			r.stop = nil
			r.next = time.Time{} // timer fired: due regardless of test clock
			k.lookup(jid)
		})
	}
}

// nameRetryDelay returns the backoff after failures transient failures.
func nameRetryDelay(failures int) time.Duration {
	d := nameRetryBase
	for i := 1; i < failures && d < nameRetryMax; i++ {
		d *= 2
	}
	if d > nameRetryMax {
		d = nameRetryMax
	}
	return d
}

// mentionNameOutcome classifies one completed lookup so the controller can
// remember definitive outcomes and retry transient failures only.
type mentionNameOutcome uint8

const (
	// mentionNameMissing is a definitive answer: every provider returned a
	// definitive result without a usable display name, or failed permanently.
	mentionNameMissing mentionNameOutcome = iota
	// mentionNameFound is a usable display name.
	mentionNameFound
	// mentionNameTransient is a temporary failure (offline, network, rate
	// limit, or a provider timeout while our context is live) that may
	// succeed later.
	mentionNameTransient
	// mentionNameCanceled means the caller's context ended or the session
	// closed/ended; retrying will not help.
	mentionNameCanceled
)

// resolveMentionName resolves one mentioned JID off the main thread.
// Caller-context cancellation and closed/ended sessions stop the chain as
// canceled (no retry). A provider-side timeout or cancellation while our
// context is live stops the chain as transient (retry later). Permanent
// errors (model.ErrNotFound, ErrInvalid, ErrUnsupported, ErrNotAllowed,
// ErrExpired) are definitive for that provider: the chain continues and,
// if nothing is found, the outcome is a definitive miss. Offline and
// generic network/rate-limit failures are transient and let later
// providers try.
func resolveMentionName(ctx context.Context, jid string, group bool, gn model.GroupNamer, gs model.GroupService, cn model.ContactNamer) (string, mentionNameOutcome) {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return "", mentionNameCanceled
	}
	valid := func(raw string) (string, bool) {
		name := strings.TrimSpace(raw)
		return name, validMentionName(jid, name)
	}
	transient := false
	classify := func(err error) (outcome mentionNameOutcome, stop bool) {
		if ctx.Err() != nil {
			return mentionNameCanceled, true
		}
		switch {
		case errors.Is(err, model.ErrClosed), errors.Is(err, model.ErrSessionEnded), errors.Is(err, model.ErrRestartNeeded):
			return mentionNameCanceled, true
		case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
			return mentionNameTransient, true
		case errors.Is(err, model.ErrNotFound), errors.Is(err, model.ErrInvalid),
			errors.Is(err, model.ErrUnsupported), errors.Is(err, model.ErrNotAllowed), errors.Is(err, model.ErrExpired):
			return mentionNameMissing, false
		default:
			return mentionNameTransient, false
		}
	}
	handleErr := func(err error) (mentionNameOutcome, bool) {
		outcome, stop := classify(err)
		if stop {
			return outcome, true
		}
		if outcome == mentionNameTransient {
			transient = true
		}
		return mentionNameMissing, false
	}
	if group {
		if gn != nil {
			raw, err := gn.GroupName(ctx, jid)
			if err == nil {
				if name, ok := valid(raw); ok {
					return name, mentionNameFound
				}
			} else if outcome, stop := handleErr(err); stop {
				return "", outcome
			}
			if ctx.Err() != nil {
				return "", mentionNameCanceled
			}
		}
		if gs != nil {
			info, err := gs.GroupDetails(ctx, jid)
			if err == nil {
				if name, ok := valid(info.Name); ok {
					return name, mentionNameFound
				}
			} else if outcome, stop := handleErr(err); stop {
				return "", outcome
			}
			if ctx.Err() != nil {
				return "", mentionNameCanceled
			}
		}
		if cn != nil {
			raw, err := cn.ContactName(ctx, jid)
			if err == nil {
				if name, ok := valid(raw); ok {
					return name, mentionNameFound
				}
			} else if outcome, stop := handleErr(err); stop {
				return "", outcome
			}
		}
	} else if cn != nil {
		raw, err := cn.ContactName(ctx, jid)
		if err == nil {
			if name, ok := valid(raw); ok {
				return name, mentionNameFound
			}
		} else if outcome, stop := handleErr(err); stop {
			return "", outcome
		}
	}
	if ctx.Err() != nil {
		return "", mentionNameCanceled
	}
	if transient {
		return "", mentionNameTransient
	}
	return "", mentionNameMissing
}

func (k *chatController) gotName(jid, name string) {
	if k.contactNames[jid] == name {
		return
	}
	if k.contactNames == nil || len(k.contactNames) >= maxNames {
		k.contactNames = make(map[string]string)
	}
	k.contactNames[jid] = name
	k.typingChanged()
	k.queueNamesRestyle()
}

// queueNamesRestyle redraws what shows names once for a burst of looked-up
// names (a group with many unknown senders answers one by one): one idle
// callback bumps the names generation — only parts that show names
// (BubblePartSpec.UsesNames) and system pills rebind — then restyles the
// timeline and the chat-list previews. Lookups start only for JIDs that
// are shown, so the generation changes only for names on screen.
func (k *chatController) queueNamesRestyle() {
	if k.namesPosted {
		return
	}
	k.namesPosted = true
	run := func() {
		k.namesPosted = false
		k.namesGen++
		k.s.namesChanged()
		if h := k.c.host(); h != nil && h.sidebar != nil {
			h.sidebar.namesChanged() // chat-list previews show mentions by name
		}
	}
	if k.c == nil || k.c.Post == nil {
		run()
		return
	}
	k.c.Post(run)
}

// --- read receipts ---

func (k *chatController) resetRead() {
	for _, stop := range []*func(){&k.readStop, &k.retryStop} {
		if *stop != nil {
			(*stop)()
			*stop = nil
		}
	}
	k.unread, k.pendingRead, k.acked = nil, nil, nil
	k.seeded = false
}

// has reports whether the timeline holds message id.
func (k *chatController) has(id string) bool {
	for i := len(k.msgs) - 1; i >= 0; i-- {
		if k.msgs[i].ID == id {
			return true
		}
	}
	return false
}

// seedUnread marks the newest n incoming messages of page as unread (the
// chat's unread count when it was opened).
func (k *chatController) seedUnread(page []model.Message, n int) {
	k.seeded = true
	for i := len(page) - 1; i >= 0 && n > 0; i-- {
		if !page[i].FromMe && !page[i].Kind.IsNotice() {
			k.markUnread(page[i].ID)
			n--
		}
	}
}

// markUnread records an incoming message that still needs a receipt;
// messages already acknowledged are not queued again.
func (k *chatController) markUnread(id string) {
	if _, done := k.acked[id]; done {
		return
	}
	if k.unread == nil {
		k.unread = make(map[string]struct{})
	}
	k.unread[id] = struct{}{}
}

// unreadChanged makes the next publish a full one: unread changed other than
// by the message being appended, so the unread separator may have to move,
// go or count anew. Nothing is redrawn until then.
func (k *chatController) unreadChanged() { k.rowsValid = false }

// markVisible acknowledges the unread incoming messages among ids (those on
// screen) while the window is focused: they go out in one MarkRead call
// readDelay after the first of them was seen.
func (k *chatController) markVisible(ids []string, focused bool) {
	if !k.isOpen || !focused || len(k.unread) == 0 {
		return
	}
	for _, id := range ids {
		if _, ok := k.unread[id]; !ok {
			continue
		}
		delete(k.unread, id)
		k.unreadChanged()
		if k.pendingRead == nil {
			k.pendingRead = make(map[string]struct{})
		}
		k.pendingRead[id] = struct{}{}
	}
	if len(k.pendingRead) == 0 || k.readStop != nil {
		return
	}
	gen := k.gen
	k.readStop = k.schedule(readDelay, func() {
		if gen == k.gen {
			k.readStop = nil
			k.flushRead()
		}
	})
}

// flushRead sends the pending read receipts now (timeline order).
func (k *chatController) flushRead() {
	if k.readStop != nil {
		k.readStop()
		k.readStop = nil
	}
	if len(k.pendingRead) == 0 || !k.isOpen {
		k.pendingRead = nil
		return
	}
	var ids []string
	for _, m := range k.msgs {
		if _, ok := k.pendingRead[m.ID]; ok {
			ids = append(ids, m.ID)
		}
	}
	k.pendingRead = nil
	k.sendRead(ids, true)
}

// sendRead acknowledges ids off the main thread. A failed batch is sent
// once more after readRetry (retry); if that fails too the IDs are unread
// again and go out when next seen.
func (k *chatController) sendRead(ids []string, retry bool) {
	if len(ids) == 0 {
		return
	}
	if k.acked == nil || len(k.acked) >= maxNames {
		k.acked = make(map[string]struct{})
	}
	for _, id := range ids {
		k.acked[id] = struct{}{}
	}
	gen, c, chatID := k.gen, k.c, k.chat.ID
	go func() {
		err := c.Backend.MarkRead(c.Ctx, chatID, ids)
		if err == nil || c.Ctx.Err() != nil {
			return
		}
		log.Printf("chat %s: mark read: %v", chatID, err)
		c.Post(func() {
			if gen == k.gen {
				k.readFailed(ids, retry)
			}
		})
	}()
}

func (k *chatController) readFailed(ids []string, retry bool) {
	if !retry {
		for _, id := range ids {
			delete(k.acked, id)
			k.markUnread(id)
		}
		k.unreadChanged()
		return
	}
	// Still acked meanwhile, so scrolling does not queue them twice.
	gen := k.gen
	k.retryStop = k.schedule(readRetry, func() {
		if gen != k.gen {
			return
		}
		k.retryStop = nil
		for _, id := range ids {
			delete(k.acked, id)
		}
		k.sendRead(ids, false)
	})
}

// loadSelf fetches our own JID once, off the main thread (retried on the
// next open after an error, e.g. while logged out).
func (k *chatController) loadSelf() {
	if !k.selfAsked.CompareAndSwap(false, true) {
		return
	}
	c, sess := k.c, k.session.Load()
	go func() {
		p, err := c.Backend.Self(c.Ctx)
		if err != nil || p.JID == "" {
			if sess == k.session.Load() {
				k.selfAsked.Store(false)
			}
			return
		}
		k.storeSelf(&selfID{session: sess, jid: p.JID})
	}()
}

// storeSelf records our JID unless one from the same or a newer session
// is already stored (a slow lookup of a previous account loses).
func (k *chatController) storeSelf(id *selfID) {
	for {
		cur := k.selfJID.Load()
		if cur != nil && cur.session >= id.session {
			return
		}
		if k.selfJID.CompareAndSwap(cur, id) {
			return
		}
	}
}

// isSelf reports whether jid is our own account (in the current session).
func (k *chatController) isSelf(jid string) bool {
	self := k.selfJID.Load()
	return self != nil && self.session == k.session.Load() && sameUser(jid, self.jid)
}

// sameUser compares two JIDs ignoring device suffixes ("123:4@server").
func sameUser(a, b string) bool {
	strip := func(j string) string {
		user, server, _ := strings.Cut(j, "@")
		user, _, _ = strings.Cut(user, ":")
		return user + "@" + server
	}
	return a != "" && strip(a) == strip(b)
}

// --- refresh ---

// refresh refetches the newest page of the open chat and merges it (events
// dropped under load, or a history batch, are picked up). Concurrent asks
// coalesce into one follow-up fetch.
func (k *chatController) refresh() {
	if !k.isOpen {
		return
	}
	if !k.loaded || k.refreshing || k.hasNewer {
		// After the first page / the running refresh / the detached
		// window reaching the newest message.
		k.refreshAgain = true
		return
	}
	k.refreshing = true
	gen, win, c, id := k.gen, k.window, k.c, k.chat.ID
	go func() {
		msgs, err := c.Backend.FetchMessages(c.Ctx, id, chatPageSize, nil)
		c.Post(func() { k.refreshed(gen, win, msgs, err) })
	}()
}

func (k *chatController) refreshed(gen, win int, page []model.Message, err error) {
	if gen != k.gen {
		return
	}
	k.refreshing = false
	switch {
	case win != k.window:
		k.refreshAgain = true // for the new timeline (deferred while detached)
	case err != nil:
		if k.c.Ctx.Err() == nil {
			log.Printf("chat %s: refresh messages: %v", k.chat.ID, err)
		}
	case len(page) > 0:
		k.mergeNewest(page)
	}
	if k.refreshAgain {
		k.refreshAgain = false
		k.refresh()
	}
}

// mergeNewest merges a refetched newest page into the timeline. Messages
// the timeline lacks become unread (incoming) and stored versions replace
// loaded ones (statuses only advance). A full page that starts after the
// newest loaded message leaves a gap: the timeline restarts from the page.
func (k *chatController) mergeNewest(page []model.Message) {
	k.learnNames(page)
	page = k.withEarly(page)
	n := len(k.msgs)
	if n == 0 {
		// The first page failed or was empty: the opened chat's unread
		// count says which of these are unread.
		k.msgs = page
		k.hasMore = true
		if !k.seeded {
			k.seedUnread(page, k.chat.Unread)
		}
		k.publish(updReset)
		return
	}
	// Incoming messages newer than what was loaded are unread; older ones
	// that were missing (a history batch) are not.
	readPoint := model.CursorOf(k.msgs[n-1])
	for _, m := range page {
		if !m.FromMe && !m.Kind.IsNotice() && readPoint.Before(model.CursorOf(m)) {
			k.markUnread(m.ID) // newer than the newest loaded: not in the timeline
		}
	}
	if len(page) >= chatPageSize && readPoint.Before(model.CursorOf(page[0])) {
		k.restart() // an older page in flight belongs to the old timeline
		k.msgs = page
		k.hasMore = true
		k.publish(updReset)
		return
	}
	k.msgs = view.MergeMessages(k.msgs, page)
	k.publish(updNew)
}

// send starts sending text as typed (surrounding whitespace only decides
// emptiness) with no options; it reports whether the text was accepted.
func (k *chatController) send(text string) bool {
	return k.sendWith(text, model.SendOptions{}, nil)
}

// sendWith sends text with opts: SendTextWith when opts are not empty and
// the backend has model.MessageActions, else SendText. finished (may be
// nil) runs on the main thread with the outcome once the backend answered
// (sent = no error, or stored and marked failed). A send the backend rejected restores the draft (when
// the composer is empty); one it stored and failed to deliver stays in
// the timeline marked failed.
func (k *chatController) sendWith(text string, opts model.SendOptions, finished func(sent bool)) bool {
	if !k.isOpen || strings.TrimSpace(text) == "" {
		return false
	}
	// A jump still loading (a search result's window, a quote paging older
	// history toward a window) would land over the sent message, attached
	// or not: the send supersedes it.
	k.cancelJump()
	k.returnToLatest() // a detached window shows the sent message with the newest ones
	gen, c, id := k.gen, k.c, k.chat.ID
	ma, withOpts := c.Backend.(model.MessageActions)
	withOpts = withOpts && !opts.IsZero()
	go func() {
		var m model.Message
		var err error
		if withOpts {
			m, err = ma.SendTextWith(c.Ctx, id, text, opts)
		} else {
			m, err = c.Backend.SendText(c.Ctx, id, text)
		}
		c.Post(func() {
			if finished != nil {
				// Stored but not delivered (m.ID set) counts as sent: the
				// failed message is in the timeline, like the plain path.
				finished(err == nil || m.ID != "")
			}
			k.sent(gen, id, text, m, err)
		})
	}()
	return true
}

func (k *chatController) sent(gen int, chatID, text string, m model.Message, err error) {
	if err != nil {
		if k.c.Ctx.Err() != nil {
			return
		}
		log.Printf("chat %s: send: %v", chatID, err)
		k.c.toast(i18n.T("Message not sent"))
		if m.ID == "" {
			if gen == k.gen {
				k.s.restoreDraft(text)
			}
			return
		}
		// Stored as failed: shown with the failure mark below.
	}
	if gen != k.gen || m.ChatID != k.chat.ID {
		return // the message is in its chat's history; not shown here
	}
	if k.hasNewer && !k.has(m.ID) && k.afterWindow(m) {
		// A window opened while the send was in flight: the message is
		// stored, newer paging (or returnToLatest) brings it in order.
		k.liveWhileDetached(m)
		return
	}
	m = k.withEarly([]model.Message{m})[0]
	if k.canPatchIncremental() && len(k.msgs) > 0 && !k.hasMsg(m.ID) &&
		!model.CursorOf(m).Before(model.CursorOf(k.msgs[len(k.msgs)-1])) {
		k.msgs = append(k.msgs, m)
		k.publishAppend(m, k.liveUpdate(updSent))
		return
	}
	k.msgs = view.AppendNew(k.msgs, m)
	k.publishIfLoaded(k.liveUpdate(updSent))
}

// --- extension access (Host) ---

// message returns loaded message id of chatID.
func (k *chatController) message(chatID, id string) (model.Message, bool) {
	if !k.isOpen || chatID != k.chat.ID {
		return model.Message{}, false
	}
	for i := len(k.msgs) - 1; i >= 0; i-- {
		if k.msgs[i].ID == id {
			return k.msgs[i], true
		}
	}
	return model.Message{}, false
}

// updateMessage replaces loaded message id with f(copy) (the slice is
// copied, not mutated) and re-renders its row. It reports false when the
// message is not loaded. f must keep the ID and chat.
func (k *chatController) updateMessage(chatID, id string, f func(model.Message) model.Message) bool {
	if !k.isOpen || chatID != k.chat.ID {
		return false
	}
	i := slices.IndexFunc(k.msgs, func(m model.Message) bool { return m.ID == id })
	if i < 0 {
		return false
	}
	m := f(k.msgs[i])
	m.ID, m.ChatID = id, chatID
	msgs := slices.Clone(k.msgs)
	msgs[i] = m
	k.msgs = msgs
	k.publishIfLoaded(updInPlace)
	k.s.rebind(k.rowKey(id))
	return true
}

// removeMessages drops the messages with ids (deleted for me); it reports
// whether any was loaded. msgs is not mutated.
func removeMessages(msgs []model.Message, ids []string) ([]model.Message, bool) {
	if len(ids) == 0 || len(msgs) == 0 {
		return msgs, false
	}
	drop := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		drop[id] = struct{}{}
	}
	out := make([]model.Message, 0, len(msgs))
	for _, m := range msgs {
		if _, ok := drop[m.ID]; !ok {
			out = append(out, m)
		}
	}
	if len(out) == len(msgs) {
		return msgs, false
	}
	return out, true
}

// jump looks for message id in the open chat, paging in older history
// (at most maxJumpPages pages); done reports whether it was found and
// revealed. A newer jump, a chat switch or logout ends the previous one
// with false.
func (k *chatController) jump(id string, done func(found bool), animate ...bool) {
	if !k.isOpen {
		done(false)
		return
	}
	k.endJump(false)
	k.jumping = &jumpRequest{id: id, gen: k.gen, done: done, animate: len(animate) > 0 && animate[0]}
	k.continueJump()
}

// continueJump advances the pending jump after the timeline changed.
func (k *chatController) continueJump() {
	j := k.jumping
	if j == nil || !k.loaded {
		return // the first page brings us back
	}
	if j.gen != k.gen {
		k.endJump(false)
		return
	}
	if k.has(j.id) {
		k.jumping = nil
		if j.animate {
			k.s.revealAnimated(k.rowKey(j.id))
		} else {
			k.s.reveal(k.rowKey(j.id))
		}
		j.done(true)
		return
	}
	if j.windowing || (k.loadingOlder && !j.noPaging) {
		return // windowLoaded / olderPage brings us back
	}
	if mw := k.windower(); mw != nil && !j.windowed &&
		(j.noPaging || j.pages >= jumpPagesBeforeWindow || !k.canLoadOlder()) {
		k.loadWindow(j, mw) // not in the first pages: a window around it
		return
	}
	if j.noPaging || j.pages >= maxJumpPages || !k.loadOlder() {
		k.endJump(false)
		return
	}
	j.pages++
}

// canLoadOlder reports whether loadOlder would start a request now.
func (k *chatController) canLoadOlder() bool {
	return k.isOpen && k.loaded && !k.loadingOlder && k.hasMore && len(k.msgs) > 0 &&
		(k.olderBlocked.IsZero() || !k.now().Before(k.olderBlocked))
}

// cancelJump ends a pending jump the user superseded (a send, Return to
// latest) with false, counted as a newer jump (Host.jumps) so its caller
// reports no failure (showWindowOrToast, jumpOrToast).
func (k *chatController) cancelJump() {
	if k.jumping == nil {
		return
	}
	if h := k.c.host(); h != nil {
		h.jumps++
	}
	k.endJump(false)
}

// endJump ends a pending jump with found.
func (k *chatController) endJump(found bool) {
	if j := k.jumping; j != nil {
		k.jumping = nil
		j.done(found)
	}
}

// rememberEarly records statuses for IDs not in the timeline yet; a later
// status replaces a remembered one only if it advances it (view.StatusAdvances:
// Failed only replaces Pending).
func (k *chatController) rememberEarly(ids []string, st model.MessageStatus) {
	var have map[string]struct{}
	useMsgIdx := k.rowsValid && len(k.msgIdx) == len(k.msgs)
	if !useMsgIdx {
		have = make(map[string]struct{}, len(k.msgs))
		for _, m := range k.msgs {
			have[m.ID] = struct{}{}
		}
	}
	for _, mid := range ids {
		if useMsgIdx {
			if _, ok := k.msgIdx[mid]; ok {
				continue
			}
		} else if _, ok := have[mid]; ok {
			continue
		}
		if prev, ok := k.early[mid]; ok {
			if view.StatusAdvances(prev, st) {
				k.early[mid] = st
			}
			continue
		}
		if len(k.early) >= maxEarlyStatus {
			continue
		}
		if k.early == nil {
			k.early = make(map[string]model.MessageStatus)
		}
		k.early[mid] = st
	}
}

// withEarly returns msgs with remembered statuses applied where they advance
// the message's status (view.StatusAdvances) and forgets them.
func (k *chatController) withEarly(msgs []model.Message) []model.Message {
	if len(k.early) == 0 {
		return msgs
	}
	out := append([]model.Message(nil), msgs...)
	for i := range out {
		if st, ok := k.early[out[i].ID]; ok {
			if view.StatusAdvances(out[i].Status, st) {
				out[i].Status = st
			}
			delete(k.early, out[i].ID)
		}
	}
	return out
}

func (k *chatController) invalidateRows() {
	k.rows = nil
	k.rowIdx = nil
	k.msgIdx = nil
	k.hasAlbums = false
	k.rowsValid = false
	k.unreadKey = ""
	k.unreadIdx = -1
}

// canPatchIncremental reports whether the published rows can be changed in
// place. On a new day they cannot: every day separator needs its new label.
func (k *chatController) canPatchIncremental() bool {
	return k.loaded && k.rowsValid && len(k.rows) > 0 && !(len(k.uploads) > 0 && !k.hasNewer) &&
		view.SameDay(k.rowsBuilt, k.now())
}

func (k *chatController) hasMsg(id string) bool {
	if k.rowsValid && len(k.msgIdx) == len(k.msgs) {
		_, ok := k.msgIdx[id]
		return ok
	}
	return k.has(id)
}

func (k *chatController) messageFast(id string) (model.Message, bool) {
	if k.rowsValid && len(k.msgIdx) == len(k.msgs) {
		if i, ok := k.msgIdx[id]; ok {
			return k.msgs[i], true
		}
		return model.Message{}, false
	}
	return k.message(k.chat.ID, id)
}

func (k *chatController) setCachedRows(rows []view.Row, unreadKey string, unreadIdx int) {
	k.rows = rows
	k.rowsValid = true
	k.rowsBuilt = k.now()
	k.unreadKey = unreadKey
	k.unreadIdx = unreadIdx
	k.hasAlbums = false
	k.rowIdx = make(map[string]int, len(rows))
	k.msgIdx = make(map[string]int, len(k.msgs))
	for i := range rows {
		r := &rows[i]
		if len(r.Album) > 0 {
			k.hasAlbums = true
			continue
		}
		if r.Kind == view.RowMessage && r.Msg != nil {
			k.rowIdx[r.Msg.ID] = i
		}
	}
	for i := range k.msgs {
		k.msgIdx[k.msgs[i].ID] = i
	}
}

func (k *chatController) commitDiff(d timelineDiff, upd rowUpdate) {
	if ps, ok := k.s.(chatPatchSurface); ok {
		ps.applyDiff(k.rows, d, upd)
		return
	}
	k.s.setRows(k.rows, upd)
}

func unreadSeparatorLabel(n int) string {
	return fmt.Sprintf(i18n.N("%d unread message", "%d unread messages", n), n)
}

// publishAppend appends m (already appended to k.msgs) in O(1) when possible,
// falling back to a full publish for albums, uploads, or inconsistent state.
func (k *chatController) publishAppend(m model.Message, upd rowUpdate) {
	if !k.tryPublishAppend(m, upd) {
		k.publish(upd)
	}
}

func (k *chatController) tryPublishAppend(m model.Message, upd rowUpdate) bool {
	if !k.canPatchIncremental() || len(k.msgs) < 2 {
		return false
	}
	if _, isSentUpload := k.sentUploads[m.ID]; isSentUpload {
		return false
	}
	lastIdx := len(k.rows) - 1
	lastRow := k.rows[lastIdx]
	prev := k.msgs[len(k.msgs)-2]
	if lastRow.Kind != view.RowMessage || lastRow.Msg == nil || lastRow.Msg.ID != prev.ID {
		return false
	}
	if len(lastRow.Album) > 0 || view.IsAlbumItem(lastRow) {
		return false
	}
	albumID := ""
	if m.Media != nil {
		albumID = m.Media.AlbumID
	}
	msgCopy := m
	newRow := view.Row{
		Kind:        view.RowMessage,
		Key:         "m_" + m.ID,
		Msg:         &msgCopy,
		AlbumID:     albumID,
		LastInGroup: true,
	}
	if view.IsAlbumItem(newRow) {
		return false
	}

	d := timelineDiff{pos: len(k.rows)}
	sameDay := view.SameDay(prev.At, m.At)
	if !sameDay {
		sep := view.DaySeparator(m.At, k.now())
		k.rows = append(k.rows, sep)
		d.added = append(d.added, sep.Key)
	}

	insertedUnreadSep := false
	if len(k.unread) > 0 {
		label := unreadSeparatorLabel(len(k.unread))
		if k.unreadKey != "" && k.unreadIdx >= 0 && k.unreadIdx < len(k.rows) && k.rows[k.unreadIdx].Key == k.unreadKey {
			if k.rows[k.unreadIdx].Label != label {
				k.rows[k.unreadIdx].Label = label
				d.changed = append(d.changed, k.unreadKey)
				d.changedIdx = append(d.changedIdx, k.unreadIdx)
			}
		} else if _, isUnread := k.unread[m.ID]; isUnread {
			uKey := "u_" + m.ID
			k.unreadKey = uKey
			k.unreadIdx = len(k.rows)
			k.rows = append(k.rows, view.Row{Kind: view.RowSeparator, Key: uKey, Label: label})
			d.added = append(d.added, uKey)
			insertedUnreadSep = true
		}
	}

	_, isPrevSys := extensions.systemRowFor(lastRow.Msg)
	_, isNewSys := extensions.systemRowFor(newRow.Msg)
	if sameDay && !insertedUnreadSep && view.SameGroup(*lastRow.Msg, m) && !isPrevSys && !isNewSys {
		newRow.FirstInGroup = false
		if lastRow.LastInGroup {
			k.rows[lastIdx].LastInGroup = false
			d.changed = append(d.changed, lastRow.Key)
			d.changedIdx = append(d.changedIdx, lastIdx)
		}
	} else {
		newRow.FirstInGroup = true
	}

	newRowIdx := len(k.rows)
	k.rows = append(k.rows, newRow)
	d.added = append(d.added, newRow.Key)
	if k.rowIdx == nil {
		k.rowIdx = make(map[string]int)
	}
	if k.msgIdx == nil {
		k.msgIdx = make(map[string]int)
	}
	k.rowIdx[m.ID] = newRowIdx
	k.msgIdx[m.ID] = len(k.msgs) - 1
	k.commitDiff(d, upd)
	return true
}

func (k *chatController) tryPublishStatus(ids []string, st model.MessageStatus) bool {
	if !k.canPatchIncremental() || len(ids) > 8 {
		return false
	}
	for _, id := range ids {
		if _, isSentUpload := k.sentUploads[id]; isSentUpload {
			return false
		}
		if _, ok := k.rowIdx[id]; !ok {
			if k.hasAlbums {
				return false
			}
			continue
		}
		mi, ok := k.msgIdx[id]
		if !ok {
			return false
		}
		m := k.msgs[mi]
		if m.Media != nil && (m.Kind == model.KindImage || m.Kind == model.KindVideo) &&
			(st == model.StatusFailed || m.Status == model.StatusFailed ||
				st == model.StatusPending || m.Status == model.StatusPending ||
				st == model.StatusUnconfirmed || m.Status == model.StatusUnconfirmed) {
			return false
		}
	}

	var d timelineDiff
	for _, id := range ids {
		ri, ok := k.rowIdx[id]
		if !ok {
			continue
		}
		mi := k.msgIdx[id]
		if !view.StatusAdvances(k.msgs[mi].Status, st) {
			continue
		}
		k.msgs[mi].Status = st
		msgCopy := k.msgs[mi]
		k.rows[ri].Msg = &msgCopy
		d.changed = append(d.changed, k.rows[ri].Key)
		d.changedIdx = append(d.changedIdx, ri)
	}
	if len(d.changed) > 0 {
		k.commitDiff(d, updInPlace)
	}
	return true
}

func (k *chatController) tryPublishMessageUpdate(old, m model.Message) bool {
	if !k.canPatchIncremental() || view.IsRetime(old.At, m.At) {
		return false
	}
	if _, isSentUpload := k.sentUploads[m.ID]; isSentUpload {
		return false
	}
	ri, ok := k.rowIdx[m.ID]
	if !ok {
		return false
	}
	mi, ok := k.msgIdx[m.ID]
	if !ok {
		return false
	}
	if old.SenderID != m.SenderID && m.SenderID != "" || old.FromMe != m.FromMe {
		return false
	}
	if old.Kind != m.Kind || old.Deleted != m.Deleted {
		return false
	}
	oldAlbum := ""
	if old.Media != nil {
		oldAlbum = old.Media.AlbumID
	}
	newAlbum := ""
	if m.Media != nil {
		newAlbum = m.Media.AlbumID
	}
	if oldAlbum != newAlbum && (old.Media != nil || m.Media != nil) {
		return false
	}
	// Apply view.ReplaceMessage via a 1-element slice to reuse mergeUpdate semantics.
	merged, ok := view.ReplaceMessage([]model.Message{old}, m)
	if !ok {
		return false
	}
	updated := merged[0]
	oldRow := k.rows[ri]
	msgCopy := updated
	newRow := oldRow
	newRow.Msg = &msgCopy
	if view.IsAlbumItem(oldRow) != view.IsAlbumItem(newRow) || ownGroup(old) != ownGroup(updated) {
		return false
	}
	k.msgs[mi] = updated
	k.rows[ri] = newRow
	d := timelineDiff{changedIdx: []int{ri}}
	if !timelineRowEqual(oldRow, newRow) {
		// A rebind closes the row's menu and drops its text selection.
		d.changed = []string{newRow.Key}
	}
	k.commitDiff(d, updInPlace)
	return true
}

// ownGroup reports whether m never joins a sender group (view.SameGroup).
func ownGroup(m model.Message) bool { return m.Event != nil && m.Event.PrimaryOnly() }

func (k *chatController) tryPublishDeleted(ids []string) bool {
	if !k.canPatchIncremental() || len(ids) > 8 {
		return false
	}
	for _, id := range ids {
		if _, isSentUpload := k.sentUploads[id]; isSentUpload {
			return false
		}
		if _, ok := k.rowIdx[id]; !ok {
			if k.hasAlbums {
				return false
			}
			continue
		}
		if _, ok := k.msgIdx[id]; !ok {
			return false
		}
		if _, isSys := extensions.systemRowFor(k.rows[k.rowIdx[id]].Msg); isSys {
			return false // revoked, it joins the sender groups next to it
		}
	}
	var d timelineDiff
	for _, id := range ids {
		ri, ok := k.rowIdx[id]
		if !ok {
			continue
		}
		mi := k.msgIdx[id]
		if k.msgs[mi].Deleted {
			continue
		}
		k.msgs[mi].Deleted = true
		msgCopy := k.msgs[mi]
		k.rows[ri].Msg = &msgCopy
		d.changed = append(d.changed, k.rows[ri].Key)
		d.changedIdx = append(d.changedIdx, ri)
	}
	if len(d.changed) > 0 {
		k.commitDiff(d, updInPlace)
	}
	return true
}

func (k *chatController) publishIfLoaded(upd rowUpdate) {
	if k.loaded {
		k.publish(upd)
	}
}

func (k *chatController) publish(upd rowUpdate) {
	rows := k.timelineRows()
	rows, uKey, uIdx := insertUnreadSeparatorPos(rows, k.unread)
	rows = breakSystemGroups(rows, extensions)
	k.setCachedRows(rows, uKey, uIdx)
	k.s.setRows(rows, upd)
}

// The separator belongs above the entire album even if only a later child
// is unread. Close the sender run on both sides of the inserted row.
func insertUnreadSeparator(rows []view.Row, unread map[string]struct{}) []view.Row {
	rows, _, _ = insertUnreadSeparatorPos(rows, unread)
	return rows
}

func insertUnreadSeparatorPos(rows []view.Row, unread map[string]struct{}) ([]view.Row, string, int) {
	if len(unread) == 0 {
		return rows, "", -1
	}
	for i, row := range rows {
		if row.Msg == nil {
			continue
		}
		_, found := unread[row.Msg.ID]
		if !found && !slices.ContainsFunc(row.Album, func(m model.Message) bool {
			_, ok := unread[m.ID]
			return ok
		}) {
			continue
		}
		if i > 0 && rows[i-1].Kind == view.RowMessage {
			rows[i-1].LastInGroup = true
		}
		rows[i].FirstInGroup = true
		key := "u_" + row.Msg.ID
		label := unreadSeparatorLabel(len(unread))
		return slices.Insert(rows, i, view.Row{Kind: view.RowSeparator, Key: key, Label: label}), key, i
	}
	return rows, "", -1
}

// breakSystemGroups ends sender runs at system rows (registerSystemRow):
// a notice pill is its own group, the message before it ends a run and
// the one after it starts one. rows is not mutated.
func breakSystemGroups(rows []view.Row, reg *extensionRegistry) []view.Row {
	if len(reg.systemRows) == 0 {
		return rows
	}
	var out []view.Row
	set := func(i int, first, last bool) {
		if out == nil {
			out = slices.Clone(rows)
		}
		if first {
			out[i].FirstInGroup = true
		}
		if last {
			out[i].LastInGroup = true
		}
	}
	for i, r := range rows {
		if r.Kind != view.RowMessage {
			continue
		}
		if _, ok := reg.systemRowFor(r.Msg); !ok {
			continue
		}
		set(i, true, true)
		if i > 0 && rows[i-1].Kind == view.RowMessage {
			set(i-1, false, true)
		}
		if i+1 < len(rows) && rows[i+1].Kind == view.RowMessage {
			set(i+1, true, false)
		}
	}
	if out == nil {
		return rows
	}
	return out
}

// timelineDiff is the minimal splice turning one key list into another, plus
// the keys outside the splice whose content changed (to rebind in place).
type timelineDiff struct {
	pos, removed int
	added        []string
	changed      []string
	changedIdx   []int // where the changed rows are now, and rows changed in ways that are not drawn
	rebuilt      bool  // every row is new: rows outside the splice may have changed in ways that are not drawn
}

// diffTimeline compares two timelines by key: common prefix and suffix stay,
// the middle is replaced.
func diffTimeline(old, cur []view.Row) timelineDiff {
	pre := 0
	for pre < len(old) && pre < len(cur) && old[pre].Key == cur[pre].Key {
		pre++
	}
	suf := 0
	for suf < len(old)-pre && suf < len(cur)-pre && old[len(old)-1-suf].Key == cur[len(cur)-1-suf].Key {
		suf++
	}
	d := timelineDiff{pos: pre, removed: len(old) - pre - suf}
	for _, r := range cur[pre : len(cur)-suf] {
		d.added = append(d.added, r.Key)
	}
	for i := 0; i < pre; i++ {
		if !timelineRowEqual(old[i], cur[i]) {
			d.changed = append(d.changed, cur[i].Key)
			d.changedIdx = append(d.changedIdx, i)
		}
	}
	for j := 0; j < suf; j++ {
		ci := len(cur) - 1 - j
		o, n := old[len(old)-1-j], cur[ci]
		if !timelineRowEqual(o, n) {
			d.changed = append(d.changed, n.Key)
			d.changedIdx = append(d.changedIdx, ci)
		}
	}
	return d
}

// timelineRowEqual reports whether two rows render identically.
func timelineRowEqual(a, b view.Row) bool {
	if a.Kind != b.Kind || a.Key != b.Key || a.Label != b.Label ||
		a.FirstInGroup != b.FirstInGroup || a.LastInGroup != b.LastInGroup {
		return false
	}
	if a.Msg == nil || b.Msg == nil {
		return a.Msg == b.Msg
	}
	return timelineMsgEqual(*a.Msg, *b.Msg) && slices.EqualFunc(a.Album, b.Album, timelineMsgEqual)
}

// timelineMsgEqual reports whether two messages render identically.
func timelineMsgEqual(x, y model.Message) bool {
	return x.ID == y.ID && x.ChatID == y.ChatID && x.SenderID == y.SenderID &&
		x.SenderName == y.SenderName && x.FromMe == y.FromMe && x.At.Equal(y.At) &&
		x.Kind == y.Kind && x.Text == y.Text && x.FileName == y.FileName &&
		x.Status == y.Status && x.Edited == y.Edited && x.Forwarded == y.Forwarded &&
		x.ForwardingScore == y.ForwardingScore && x.Starred == y.Starred && x.ViewOnce == y.ViewOnce &&
		x.Deleted == y.Deleted && x.ReplyToID == y.ReplyToID && x.ReplyToSender == y.ReplyToSender &&
		slices.Equal(x.Entities, y.Entities) && x.AuxSame(y)
}
