package backend

import (
	"container/list"
	"sync"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
)

// Reaction times (M3 T12): the reactions table keeps no time, so the
// backend remembers, per session, when each sender's newest live (or own)
// reaction to a message was stored. A live reaction older than the one
// recorded is dropped (offline delivery out of order), and history sync
// never overwrites a reaction that is as new or newer than the one it
// lists. Stored live and own reactions are recorded in one map, stored
// history reactions in another, so a big sync never evicts live entries.
// Keys use the canonical sender (our own reactions: ownJID, whatever form
// the echo carries).

// reactionTimesMax bounds the remembered (message, sender) times per
// session; the least recently used are forgotten first.
const reactionTimesMax = 4096

type (
	reactionTimesKey     struct{}
	historyReactTimesKey struct{}
)

// reactionTimes is a bounded LRU of reaction times in Unix milliseconds.
// Safe for concurrent use.
type reactionTimes struct {
	mu    sync.Mutex
	cap   int
	order *list.List // of string keys, most recent at the back
	at    map[string]*list.Element
	ms    map[string]int64
}

func newReactionTimes(n int) *reactionTimes {
	if n <= 0 {
		n = reactionTimesMax
	}
	return &reactionTimes{cap: n, order: list.New(), at: map[string]*list.Element{}, ms: map[string]int64{}}
}

// reactTimes is the current session's times of stored live and own
// reactions (what history must not overwrite).
func (b *Backend) reactTimes() *reactionTimes {
	return sessionValue(b.cur(), reactionTimesKey{}, func() *reactionTimes { return newReactionTimes(reactionTimesMax) })
}

// historyReactTimes is the current session's times of reactions stored
// from history sync, kept apart so a big sync never evicts live entries;
// a late live reaction older than one of them is dropped too.
func (b *Backend) historyReactTimes() *reactionTimes {
	return sessionValue(b.cur(), historyReactTimesKey{}, func() *reactionTimes { return newReactionTimes(reactionTimesMax) })
}

// reactionTimeKey identifies sender's reaction to message target of chat.
func reactionTimeKey(chat, target, sender string) string {
	return chat + "\x00" + target + "\x00" + sender
}

// newer reports whether the reaction recorded for key is newer than ms
// (a live reaction at ms is then older and dropped; an equal time is a
// duplicate and applies). An unknown time 0 is never refused. It records
// nothing.
func (t *reactionTimes) newer(key string, ms int64) bool {
	if ms <= 0 {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	prev, ok := t.ms[key]
	if ok {
		t.touch(key)
	}
	return ok && prev > ms
}

// record raises key's time to ms (never lowers it); 0 records nothing.
// Our own reactions are authoritative: they are recorded, never refused.
func (t *reactionTimes) record(key string, ms int64) {
	if ms <= 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if prev, ok := t.ms[key]; ok && ms < prev {
		ms = prev
	}
	t.set(key, ms)
}

// covers reports whether the reaction recorded for key is as new as ms or
// newer (any recorded reaction covers an unknown time 0): history must not
// overwrite it. It records nothing.
func (t *reactionTimes) covers(key string, ms int64) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	prev, ok := t.ms[key]
	return ok && prev >= ms
}

func (t *reactionTimes) len() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.ms)
}

// set stores ms under key as the most recent entry, evicting the least
// recently used beyond cap. t.mu held.
func (t *reactionTimes) set(key string, ms int64) {
	t.ms[key] = ms
	if e, ok := t.at[key]; ok {
		t.order.MoveToBack(e)
		return
	}
	t.at[key] = t.order.PushBack(key)
	for len(t.ms) > t.cap {
		old := t.order.Remove(t.order.Front()).(string)
		delete(t.at, old)
		delete(t.ms, old)
	}
}

// touch marks key recently used. t.mu held.
func (t *reactionTimes) touch(key string) {
	if e, ok := t.at[key]; ok {
		t.order.MoveToBack(e)
	}
}

// reactionTime is when a live reaction was made: its SenderTimestampMS,
// else the time of the message carrying it.
func reactionTime(content *waE2E.Message, at time.Time) time.Time {
	if ms := content.GetReactionMessage().GetSenderTimestampMS(); ms > 0 {
		return time.UnixMilli(ms)
	}
	return at
}

// unixMS is t in Unix milliseconds; 0 for the zero time.
func unixMS(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}
