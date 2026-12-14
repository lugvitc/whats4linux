package backend

import (
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/lugvitc/whats4linux/internal/model"
)

// enricher attaches aux data to freshly read messages of one chat (store
// reads only, no network). It may set aux fields on the elements of msgs,
// which the caller owns and has not published yet. Errors are logged by the
// enricher and leave the field nil.
//
// Aux values are immutable once attached (see model.Message): an enricher
// always attaches new values and never edits one reached through a pointer.
// Enrichers run on backend goroutines, never on the GTK main thread, and
// must be safe for concurrent use: paging, sends and the event handler call
// enrich at the same time for different (or the same) chats, so any state
// an enricher keeps (caches, counters) needs its own locking.
type enricher func(b *Backend, chatID string, msgs []model.Message)

var (
	enrichMu  sync.RWMutex // guards enrichers (written by init and tests)
	enrichers = map[string]enricher{}
)

// registerEnricher adds an enricher under a unique name. Call it from init()
// only (a milestone's enrich_<area>.go). It panics on an empty or duplicate
// name or a nil f.
func registerEnricher(name string, f enricher) {
	if name == "" {
		panic("backend: enricher with empty name")
	}
	if f == nil {
		panic(fmt.Sprintf("backend: enricher %q is nil", name))
	}
	enrichMu.Lock()
	defer enrichMu.Unlock()
	if _, dup := enrichers[name]; dup {
		panic(fmt.Sprintf("backend: enricher %q registered twice", name))
	}
	enrichers[name] = f
}

// enrich runs all enrichers on msgs (messages of chatID that the caller
// owns and has not published) in name order. A panicking enricher is
// recovered and logged; the others still run. Empty msgs is a no-op.
//
// Called by FetchMessages (after fillSenderNames), by Send for the pending
// echo and the result, and by the handler on a copy before publishing
// EventNewMessage. EventMessageUpdate is not enriched: the UI merge keeps
// the aux pointers of the message it replaces.
func (b *Backend) enrich(chatID string, msgs []model.Message) {
	if len(msgs) == 0 {
		return
	}
	type named struct {
		name string
		f    enricher
	}
	enrichMu.RLock()
	list := make([]named, 0, len(enrichers))
	for n, f := range enrichers {
		list = append(list, named{n, f})
	}
	enrichMu.RUnlock()
	slices.SortFunc(list, func(a, b named) int { return strings.Compare(a.name, b.name) })
	for _, e := range list {
		b.runEnricher(e.name, e.f, chatID, msgs)
	}
}

func (b *Backend) runEnricher(name string, f enricher, chatID string, msgs []model.Message) {
	defer func() {
		if r := recover(); r != nil {
			b.log.Errorf("enricher %s panicked on chat %s: %v", name, chatID, r)
		}
	}()
	f(b, chatID, msgs)
}
