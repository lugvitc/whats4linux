package gtkui

import (
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Both sidebar pages read and update the same chats, folder state and
// pending operations. Only their GTK models and last rendered rows differ.
type chatListData struct {
	chats    []model.Chat // sorted (view.SortChats)
	byID     map[string]model.Chat
	query    string
	filter   string
	folders  model.ChatFolders
	selected string
	// unfocused: the window lost focus, so the open chat's new messages
	// are not seen and count as unread (view.SeenChat).
	unfocused bool
	// groupNamed: a group got a name or another one since the last redraw;
	// messages on screen may mention it.
	groupNamed bool

	ops   map[chatOp]*opChain // pending optimistic changes per chat and field
	opSeq int

	transient map[string]model.Chat // entries opened by Host.SelectChat, not from the backend (transient.go)
}

// chatList tracks the IDs and chat values rendered in one list model.
type chatList struct {
	*chatListData
	archived  bool
	shown     []string              // IDs in the GTK model, in order
	shownChat map[string]model.Chat // chat value each shown row was bound with
	shownSel  string                // selection the shown rows were bound with
	shownArch bool                  // view (archived or main) the shown rows were bound in
}

// listSplice is a gtk.StringList.Splice call.
type listSplice struct {
	pos, removed int
	added        []string
}

func (s listSplice) empty() bool { return s.removed == 0 && len(s.added) == 0 }

func newChatList() *chatList {
	return &chatList{chatListData: &chatListData{
		byID: map[string]model.Chat{}, ops: map[chatOp]*opChain{},
	}}
}

// set replaces all chats. The open (selected) chat keeps Unread at 0 even
// if a refreshed list still counts messages the user is looking at (as
// apply does); its marked-unread dot stays until Select/MarkRead clears it
// (the backend then syncs the read to the other devices).
func (l *chatList) set(chats []model.Chat) {
	sorted := view.SortChats(chats)
	if seen := l.seenChat(); seen != "" {
		sorted = view.ZeroUnread(sorted, seen)
	}
	l.replace(sorted)
	l.keepTransient()
	l.reapplyPending()
}

// reset forgets every chat, the query, the selection, the archived view
// and pending changes (logout). The shown rows stay recorded, so the next
// diff removes them.
func (l *chatList) reset() {
	l.replace(nil)
	l.filter = ""
	l.folders = model.ChatFolders{}
	l.query, l.selected, l.archived = "", "", false
	l.ops = map[chatOp]*opChain{}
	l.transient = nil
}

// reapplyPending re-applies, after chat data from the backend replaced the
// list (a ListChats refresh, the echo of our own change), the newest
// optimistic change of every field whose backend call has not finished
// failing: the row keeps showing what the user chose until the outcome.
func (l *chatList) reapplyPending() {
	for _, ch := range l.ops {
		for i := len(ch.ops) - 1; i >= 0; i-- {
			if !ch.ops[i].failed {
				ch.ops[i].apply()
				break
			}
		}
	}
}

// nextMuteExpiry is the soonest end of a timed mute after now.
func (l *chatList) nextMuteExpiry(now time.Time) (time.Time, bool) {
	var at time.Time
	for _, c := range l.chats {
		if c.Muted && c.MutedUntil.After(now) && (at.IsZero() || c.MutedUntil.Before(at)) {
			at = c.MutedUntil
		}
	}
	return at, !at.IsZero()
}

// expireMutes unmutes the chats whose timed mute has ended by now (their
// rows then rebind without the bell). It reports whether any did.
func (l *chatList) expireMutes(now time.Time) bool {
	changed := false
	for i := range l.chats {
		c := &l.chats[i]
		if c.Muted && !c.MutedUntil.IsZero() && !c.MutedUntil.After(now) {
			c.Muted = false
			c.MutedUntil = time.Time{}
			l.byID[c.ID] = *c
			changed = true
		}
	}
	return changed
}

func (l *chatList) replace(sorted []model.Chat) {
	old := l.byID
	l.chats = sorted
	l.byID = make(map[string]model.Chat, len(sorted))
	for _, c := range sorted {
		if _, dup := l.byID[c.ID]; !dup {
			l.byID[c.ID] = c
			if c.Kind == model.ChatGroup && len(old) > 0 && old[c.ID].Name != c.Name {
				l.groupNamed = true
			}
		}
	}
}

// chatLess matches view.SortChats: pinned first, then LastAt descending.
func chatLess(a, b model.Chat) bool {
	if a.Pinned != b.Pinned {
		return a.Pinned
	}
	return a.LastAt.After(b.LastAt)
}

func (l *chatList) indexOf(id string) int {
	for i := range l.chats {
		if l.chats[i].ID == id {
			return i
		}
	}
	return -1
}

// updateInPlace mutates a chat whose sort key (Pinned, LastAt) is unchanged.
func (l *chatList) updateInPlace(id string, fn func(*model.Chat)) bool {
	if _, ok := l.byID[id]; !ok {
		return false
	}
	idx := l.indexOf(id)
	if idx < 0 {
		return false
	}
	fn(&l.chats[idx])
	l.byID[id] = l.chats[idx]
	return true
}

// chatInsertPos is the stable-sort insertion point for c: the first row c
// strictly precedes, skipping rows with the same sort key so a new chat
// lands after existing ones with an equal (e.g. zero) LastAt, as
// SortChats' stable sort would leave them.
func chatInsertPos(chats []model.Chat, c model.Chat) int {
	return sort.Search(len(chats), func(i int) bool {
		return (c.Pinned != chats[i].Pinned || !c.LastAt.Equal(chats[i].LastAt)) && chatLess(c, chats[i])
	})
}

// upsertSorted updates or inserts c in O(log n) binary search instead of
// re-sorting the whole list or rebuilding byID.
func (l *chatList) upsertSorted(c model.Chat) {
	l.byID[c.ID] = c
	idx := l.indexOf(c.ID)
	if idx < 0 {
		l.chats = slices.Insert(l.chats, chatInsertPos(l.chats, c), c)
		return
	}
	old := l.chats[idx]
	l.chats[idx] = c
	if old.Pinned == c.Pinned && old.LastAt.Equal(c.LastAt) {
		return
	}
	inOrder := (idx == 0 || !chatLess(c, l.chats[idx-1])) &&
		(idx == len(l.chats)-1 || !chatLess(l.chats[idx+1], c))
	if inOrder {
		return
	}
	// Remove from idx, binary-search new position, shift once.
	copy(l.chats[idx:], l.chats[idx+1:])
	rest := l.chats[:len(l.chats)-1]
	pos := chatInsertPos(rest, c)
	copy(l.chats[pos+1:], rest[pos:])
	l.chats[pos] = c
}

// drop removes chat id's row; it reports whether there was one.
func (l *chatList) drop(id string) bool {
	if _, ok := l.byID[id]; !ok {
		return false
	}
	if idx := l.indexOf(id); idx >= 0 {
		l.chats = slices.Delete(l.chats, idx, idx+1)
	}
	delete(l.byID, id)
	return true
}

// seenChat is the chat whose messages are seen as they arrive: the open
// one while the window has focus (view.SeenChat).
func (l *chatList) seenChat() string { return view.SeenChat(l.selected, !l.unfocused) }

// chat returns the current value of a chat.
func (l *chatList) chat(id string) (model.Chat, bool) {
	c, ok := l.byID[id]
	return c, ok
}

// apply folds a backend event into the list. It reports whether anything
// may have changed.
func (l *chatList) apply(ev model.Event) bool {
	switch ev.Type {
	case model.EventNewMessage:
		if ev.Message == nil || ev.Message.ChatID == "" {
			return false
		}
		m := *ev.Message
		if !view.ListedChatID(m.ChatID) {
			return false // status updates and channel posts have their own tabs
		}
		delete(l.transient, m.ChatID) // a message makes it a real chat
		if m.Kind != model.KindGroupNotice {
			c, exists := l.byID[m.ChatID]
			if !exists {
				c = model.Chat{ID: m.ChatID, Name: newChatName(m)}
				if strings.HasSuffix(m.ChatID, "@g.us") {
					c.Kind = model.ChatGroup
				}
			}
			// Linked devices can replay old call records after newer messages.
			if !(m.Kind == model.KindCall && m.At.Before(c.LastAt)) {
				lastMsg := m
				if m.Deleted || m.Kind == model.KindDeleted {
					lastMsg.Kind, lastMsg.Deleted, lastMsg.Text, lastMsg.FileName, lastMsg.Entities = model.KindDeleted, true, "", "", nil
				}
				c.LastMessage = lastMsg.Text
				c.LastEntities = lastMsg.Entities
				c.LastKind = lastMsg.Kind
				c.LastFileName, c.LastGIF, c.LastVideoNote = view.ChatMediaFields(m)
				c.LastSender = m.SenderName
				c.LastFromMe = m.FromMe
				c.LastStatus = m.Status
				c.LastAt = m.At
				if !m.FromMe && m.ChatID != l.seenChat() && !m.Kind.IsNotice() {
					c.Unread++
				}
				l.upsertSorted(c)
			}
		}
	case model.EventMessageStatus:
		l.updateInPlace(ev.ChatID, func(c *model.Chat) {
			if c.LastFromMe && view.StatusAdvances(c.LastStatus, ev.NewStatus) {
				c.LastStatus = ev.NewStatus
			}
		})
	case model.EventChatMuted:
		l.updateInPlace(ev.ChatID, func(c *model.Chat) {
			c.Muted = ev.Muted
			switch {
			case !ev.Muted:
				c.MutedUntil = time.Time{}
			case ev.Chat != nil:
				c.MutedUntil = ev.Chat.MutedUntil
			}
			// Muted without a stored row: keep the previous end, as
			// ApplyMuted did (a timed mute keeps its end).
		})
	case model.EventChatUpdate:
		if ev.Chat == nil {
			return false
		}
		c := *ev.Chat
		if c.ID == "" {
			c.ID = ev.ChatID
		}
		if c.ID == "" {
			return false
		}
		if old, ok := l.byID[c.ID]; ok && c.ParentJID == old.ParentJID && c.ParentName == "" {
			c.ParentName = old.ParentName
		}
		if !view.ListedChat(c) {
			return l.drop(c.ID) // a stray row of a channel or status chat goes
		}
		if c.ID == l.seenChat() {
			c.Unread = 0 // the user is looking at it
		}
		l.upsertSorted(c)
	default:
		return false
	}
	l.reapplyPending()
	return true
}

// newChatName names a chat first seen through an incoming message: the
// sender for direct chats, else the user part of the JID.
func newChatName(m model.Message) string {
	if !m.FromMe && m.SenderName != "" && !strings.HasSuffix(m.ChatID, "@g.us") {
		return m.SenderName
	}
	user, _, _ := strings.Cut(m.ChatID, "@")
	return user
}

// setQuery changes the search filter.
func (l *chatList) setQuery(q string) { l.query = q }

// selectChat marks id selected and clears its unread counter. It reports
// whether id is a known chat.
func (l *chatList) selectChat(id string) (model.Chat, bool) {
	if _, ok := l.byID[id]; !ok {
		return model.Chat{}, false
	}
	l.selected = id
	l.dropTransientExcept(id)
	l.updateInPlace(id, func(c *model.Chat) { c.Unread, c.MarkedUnread = 0, false })
	return l.byID[id], true
}

// selectUnlisted makes a chat without a list entry (a channel) the open one:
// no row is highlighted and no listed chat's messages count as seen.
func (l *chatList) selectUnlisted(id string) {
	l.selected = id
	l.dropTransientExcept("")
}

// setArchivedView switches between the main and the archived list.
func (l *chatList) setArchivedView(on bool) { l.archived = on }

// archivedCount is the number of archived chats (the "Archived" entry).
func (l *chatList) archivedCount() int { return view.ArchivedCount(l.chats) }

// archivedUnreadChatCount is the number of archived chats with unread messages.
func (l *chatList) archivedUnreadChatCount() int {
	n := 0
	for _, c := range l.chats {
		if c.Archived && c.Unread > 0 {
			n++
		}
	}
	return n
}

// setPinned, setArchived and setMute apply an optimistic chat-menu change.
func (l *chatList) setPinned(id string, pinned bool, at time.Time) {
	c, ok := l.byID[id]
	if !ok {
		return
	}
	if !pinned {
		at = time.Time{}
	}
	c.Pinned, c.PinnedAt = pinned, at
	l.upsertSorted(c)
}

func (l *chatList) setArchived(id string, archived bool) {
	l.updateInPlace(id, func(c *model.Chat) { c.Archived = archived })
}

func (l *chatList) setMute(id string, muted bool, until time.Time) {
	if !muted {
		until = time.Time{}
	}
	l.updateInPlace(id, func(c *model.Chat) { c.Muted, c.MutedUntil = muted, until })
}

// chatField names the chat field an optimistic change touches.
type chatField int

const (
	fieldPin chatField = iota
	fieldArchive
	fieldMute
)

type chatOp struct {
	id    string
	field chatField
}

// pendingOp is one optimistic change waiting for its backend call.
type pendingOp struct {
	seq    int
	apply  func() // re-applies the change
	failed bool
	done   bool
}

// opChain is the run of overlapping changes of one chat field: restore
// brings back the value from before the first of them.
type opChain struct {
	restore func()
	ops     []*pendingOp
}

// beginOp applies an optimistic change of id's field (apply) and records
// it; restore must bring back the current value. It returns the sequence
// number for endOp.
func (l *chatList) beginOp(id string, f chatField, apply, restore func()) int {
	k := chatOp{id, f}
	ch := l.ops[k]
	if ch == nil {
		ch = &opChain{restore: restore}
		l.ops[k] = ch
	}
	l.opSeq++
	ch.ops = append(ch.ops, &pendingOp{seq: l.opSeq, apply: apply})
	apply()
	return l.opSeq
}

// endOp records the outcome of change seq. After a failure the field shows
// the newest change that has not failed, or the value from before the
// chain when all failed. It reports whether the list changed.
func (l *chatList) endOp(id string, f chatField, seq int, failed bool) bool {
	k := chatOp{id, f}
	ch := l.ops[k]
	if ch == nil {
		return false
	}
	idx := slices.IndexFunc(ch.ops, func(o *pendingOp) bool { return o.seq == seq })
	if idx < 0 || ch.ops[idx].done {
		return false
	}
	ch.ops[idx].done, ch.ops[idx].failed = true, failed
	changed := false
	if failed {
		j := len(ch.ops) - 1
		for j >= 0 && ch.ops[j].failed {
			j--
		}
		switch {
		case j < 0:
			ch.restore()
			changed = true
		case j < len(ch.ops)-1:
			ch.ops[j].apply()
			changed = true
		}
	}
	if !slices.ContainsFunc(ch.ops, func(o *pendingOp) bool { return !o.done }) {
		delete(l.ops, k)
	}
	return changed
}

// visible returns the IDs the list should show, in order: the main list
// hides archived chats, the archived view shows only them (React
// useChatStore.ts useFilteredChatIds(showArchived)). Like WhatsApp, a
// search in the main list also finds archived chats, listed after the
// other matches and tagged (archivedTag).
func (l *chatList) visible() []string {
	filtered := l.chats
	if l.query != "" {
		filtered = view.FilterChats(l.chats, l.query)
	}
	ids := make([]string, 0, len(filtered))
	seen := make(map[string]struct{}, len(filtered))
	add := func(archived bool) {
		for _, c := range filtered {
			if c.Archived != archived || (!l.archived && !l.inFolder(c)) {
				continue
			}
			if _, dup := seen[c.ID]; dup {
				continue
			}
			seen[c.ID] = struct{}{}
			ids = append(ids, c.ID)
		}
	}
	add(l.archived)
	if !l.archived && l.query != "" {
		add(true)
	}
	return ids
}

// archivedTag reports whether c's row is tagged "Archived": an archived
// chat found by a search of the main list.
func (l *chatList) archivedTag(c model.Chat) bool { return c.Archived && !l.archived }

// dirty compares the latest chat data with the last render of this page.
func (l *chatList) dirty(id string) bool {
	return !view.SameChat(l.shownChat[id], l.byID[id]) ||
		(id == l.selected) != (id == l.shownSel) ||
		l.archived != l.shownArch
}

// maxRowSplices bounds smallSplices: beyond it (another folder, a search)
// replacing the whole range once costs less.
const maxRowSplices = 64

// smallSplices turns the rows old into next, keeping as many rows as
// possible: a chat that moved is taken out and put back in, the rows it
// passed stay. Replacing them all would rebuild up to 200 row widgets for
// every message. Each splice applies to the result of those before it.
func smallSplices(old, next []string) []listSplice {
	keepOld, keepNext := keptRows(old, next)
	var out []listSplice
	for i, j := 0, 0; i < len(old) || j < len(next); {
		if i < len(old) && j < len(next) && keepOld[i] && keepNext[j] {
			i, j = i+1, j+1
			continue
		}
		sp := listSplice{pos: j} // the rows before are next's already
		for i < len(old) && !keepOld[i] {
			i, sp.removed = i+1, sp.removed+1
		}
		for j < len(next) && !keepNext[j] {
			sp.added = append(sp.added, next[j])
			j++
		}
		if out = append(out, sp); len(out) > maxRowSplices {
			return []listSplice{{removed: len(old), added: slices.Clone(next)}}
		}
	}
	return out
}

// keptRows marks the longest run of rows old and next share in the same
// order (the longest increasing subsequence of their old positions). Both
// slices mark the same number of rows.
func keptRows(old, next []string) (keepOld, keepNext []bool) {
	keepOld, keepNext = make([]bool, len(old)), make([]bool, len(next))
	at := make(map[string]int, len(old))
	for i, id := range old {
		at[id] = i
	}
	var tails []int                // tails[k]: where in next the best run of k+1 rows ends
	prev := make([]int, len(next)) // the row before each one in its run (-1: none)
	for j, id := range next {
		i, ok := at[id]
		if !ok {
			continue
		}
		k, _ := slices.BinarySearchFunc(tails, i, func(t, i int) int { return at[next[t]] - i })
		prev[j] = -1
		if k > 0 {
			prev[j] = tails[k-1]
		}
		if k == len(tails) {
			tails = append(tails, j)
		} else {
			tails[k] = j
		}
	}
	if len(tails) > 0 {
		for j := tails[len(tails)-1]; j >= 0; j = prev[j] {
			keepOld[at[next[j]]], keepNext[j] = true, true
		}
	}
	return keepOld, keepNext
}

// diff computes the splice turning the shown IDs into the visible ones and
// records the new state as shown. Unchanged rows at both ends are kept;
// everything between the first and last changed row is replaced.
func (l *chatList) diff() listSplice {
	next := l.visible()
	old := l.shown
	pre := 0
	for pre < len(old) && pre < len(next) && old[pre] == next[pre] && !l.dirty(next[pre]) {
		pre++
	}
	suf := 0
	for suf < len(old)-pre && suf < len(next)-pre &&
		old[len(old)-1-suf] == next[len(next)-1-suf] && !l.dirty(next[len(next)-1-suf]) {
		suf++
	}
	sp := listSplice{pos: pre, removed: len(old) - pre - suf}
	if added := next[pre : len(next)-suf]; len(added) > 0 {
		sp.added = append([]string(nil), added...)
	}

	if sp.empty() {
		return sp
	}
	l.shown = next
	l.shownChat = make(map[string]model.Chat, len(next))
	for _, id := range next {
		l.shownChat[id] = l.byID[id]
	}
	l.shownSel, l.shownArch = l.selected, l.archived
	return sp
}

// position is the index of id among the shown rows, or -1.
func (l *chatList) position(id string) int {
	for i, s := range l.shown {
		if s == id {
			return i
		}
	}
	return -1
}

const (
	folderAll       = ""
	folderUnread    = "unread"
	folderFavorites = "favorites"
	folderGroups    = "groups"
)

func (l *chatList) inFolder(c model.Chat) bool {
	switch l.filter {
	case folderAll:
		return true
	case folderUnread:
		return view.ShowsUnread(c)
	case folderGroups:
		return c.Kind == model.ChatGroup
	case folderFavorites:
		return l.folders.Favorites[c.ID]
	}
	for _, f := range l.folders.Custom {
		if l.filter == "list:"+f.ID {
			return f.Chats[c.ID]
		}
	}
	return false
}
