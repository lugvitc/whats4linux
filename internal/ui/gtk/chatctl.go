package gtkui

import (
	"log"
	"slices"
	"strings"
	"time"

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
)

// rowUpdate tells the surface why the rows changed, which decides scrolling.
type rowUpdate int

const (
	updReset   rowUpdate = iota // chat opened / first page: jump to bottom
	updOlder                    // older history prepended: keep position
	updNew                      // incoming message: follow only if at bottom
	updSent                     // own message appended: always go to bottom
	updInPlace                  // status change: no scrolling
)

// chatSurface is what the controller needs from the widgets. ChatView
// implements it; tests use a recorder.
type chatSurface interface {
	setRows(rows []view.Row, upd rowUpdate)
	setLoading(loading bool)
	restoreDraft(text string)
}

// chatController owns the open chat's messages and talks to the backend.
// It contains no widget code; all methods run on the GTK main thread and
// backend results come back through Context.Post.
type chatController struct {
	c *Context
	s chatSurface

	chat   model.Chat
	isOpen bool
	gen    int // bumps on open; async results from older generations are dropped

	msgs         []model.Message
	loaded       bool // first page arrived (ok or error)
	loadingOlder bool
	hasMore      bool
	olderBlocked time.Time
	early        map[string]model.MessageStatus
}

func newChatController(c *Context, s chatSurface) *chatController {
	return &chatController{c: c, s: s}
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
	k.gen++
	k.chat, k.isOpen = chat, true
	k.msgs, k.early = nil, nil
	k.loaded, k.loadingOlder, k.hasMore = false, false, false
	k.olderBlocked = time.Time{}
	k.s.setRows(nil, updReset)
	k.s.setLoading(true)

	gen, c, id := k.gen, k.c, chat.ID
	c.setActiveChat(id)
	go func() {
		msgs, err := c.Backend.FetchMessages(c.Ctx, id, chatPageSize, nil)
		c.Post(func() { k.firstPage(gen, msgs, err) })
	}()
}

func (k *chatController) firstPage(gen int, msgs []model.Message, err error) {
	if gen != k.gen {
		return // user switched chats meanwhile
	}
	k.loaded = true
	k.s.setLoading(false)
	if err != nil {
		if k.c.Ctx.Err() == nil {
			log.Printf("chat %s: fetch messages: %v", k.chat.ID, err)
		}
		k.publish(updReset)
		return
	}
	// Like the React UI, keep paging while the last page was non-empty: a
	// short local history is where the backend asks the phone for more.
	k.hasMore = len(msgs) > 0
	// Live messages that arrived while the page was in flight are newer than
	// the page; AppendNew also replaces any the page already contains.
	merged := append([]model.Message(nil), msgs...)
	for _, m := range k.msgs {
		merged = view.AppendNew(merged, m)
	}
	k.msgs = k.withEarly(merged)
	k.publish(updReset)
}

// loadOlder fetches the page before the oldest loaded message. It reports
// whether a request was started.
func (k *chatController) loadOlder() bool {
	if !k.isOpen || !k.loaded || k.loadingOlder || !k.hasMore || len(k.msgs) == 0 {
		return false
	}
	if !k.olderBlocked.IsZero() && k.now().Before(k.olderBlocked) {
		return false
	}
	k.loadingOlder = true
	gen, c, id := k.gen, k.c, k.chat.ID
	cur := model.CursorOf(k.msgs[0])
	go func() {
		older, err := c.Backend.FetchMessages(c.Ctx, id, chatPageSize, &cur)
		c.Post(func() { k.olderPage(gen, older, err) })
	}()
	return true
}

func (k *chatController) olderPage(gen int, older []model.Message, err error) {
	if gen != k.gen {
		return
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
	k.publish(updOlder)
}

// apply handles NewMessage and MessageStatus events for the open chat.
func (k *chatController) apply(ev model.Event) {
	if !k.isOpen {
		return
	}
	switch ev.Type {
	case model.EventNewMessage:
		if ev.Message == nil || ev.Message.ChatID != k.chat.ID {
			return
		}
		m := *ev.Message
		k.msgs = view.AppendNew(k.msgs, k.withEarly([]model.Message{m})[0])
		upd := updNew
		if m.FromMe && m.Status == model.StatusPending {
			upd = updSent // the backend's echo of our own send
		}
		k.publishIfLoaded(upd)
	case model.EventMessageStatus:
		if ev.ChatID != k.chat.ID || len(ev.MessageIDs) == 0 {
			return
		}
		k.rememberEarly(ev.MessageIDs, ev.NewStatus)
		k.msgs = view.UpdateStatus(k.msgs, ev.MessageIDs, ev.NewStatus)
		k.publishIfLoaded(updInPlace)
	}
}

// send starts sending text as typed (surrounding whitespace only decides
// emptiness); it reports whether the text was accepted (the caller then
// clears the composer). A send the backend rejected restores the draft; one
// it stored and failed to deliver stays in the timeline marked failed.
func (k *chatController) send(text string) bool {
	if !k.isOpen || strings.TrimSpace(text) == "" {
		return false
	}
	gen, c, id := k.gen, k.c, k.chat.ID
	go func() {
		m, err := c.Backend.SendText(c.Ctx, id, text)
		c.Post(func() { k.sent(gen, id, text, m, err) })
	}()
	return true
}

func (k *chatController) sent(gen int, chatID, text string, m model.Message, err error) {
	if err != nil {
		if k.c.Ctx.Err() != nil {
			return
		}
		log.Printf("chat %s: send: %v", chatID, err)
		k.c.toast("Message not sent")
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
	k.msgs = view.AppendNew(k.msgs, k.withEarly([]model.Message{m})[0])
	k.publishIfLoaded(updSent)
}

// rememberEarly records statuses for IDs not in the timeline yet; a later
// status replaces a remembered one only if it advances it (view.StatusAdvances:
// Failed only replaces Pending).
func (k *chatController) rememberEarly(ids []string, st model.MessageStatus) {
	have := make(map[string]struct{}, len(k.msgs))
	for _, m := range k.msgs {
		have[m.ID] = struct{}{}
	}
	for _, mid := range ids {
		if _, ok := have[mid]; ok {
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

func (k *chatController) publishIfLoaded(upd rowUpdate) {
	if k.loaded {
		k.publish(upd)
	}
}

func (k *chatController) publish(upd rowUpdate) {
	k.s.setRows(view.BuildRows(k.msgs, k.now()), upd)
}

// timelineDiff is the minimal splice turning one key list into another, plus
// the keys outside the splice whose content changed (to rebind in place).
type timelineDiff struct {
	pos, removed int
	added        []string
	changed      []string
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
		}
	}
	for j := 0; j < suf; j++ {
		o, n := old[len(old)-1-j], cur[len(cur)-1-j]
		if !timelineRowEqual(o, n) {
			d.changed = append(d.changed, n.Key)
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
	x, y := *a.Msg, *b.Msg
	return x.ID == y.ID && x.ChatID == y.ChatID && x.SenderID == y.SenderID &&
		x.SenderName == y.SenderName && x.FromMe == y.FromMe && x.At.Equal(y.At) &&
		x.Kind == y.Kind && x.Text == y.Text && x.FileName == y.FileName &&
		x.Status == y.Status && x.Edited == y.Edited && x.Forwarded == y.Forwarded &&
		x.Deleted == y.Deleted && x.ReplyToID == y.ReplyToID && x.ReplyToSender == y.ReplyToSender &&
		slices.Equal(x.Entities, y.Entities)
}
