package gtkui

import (
	"errors"
	"slices"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Lightbox ←/→ navigation (pure). The neighbours of the shown message
// come from model.MediaGallery pages (GalleryMedia: images, videos, GIFs),
// newest → oldest. ChatGallery only pages backwards, so the items newer
// than the shown one are found by scanNewer, which pages down from the
// newest item until it reaches them (WhatsApp Web: ← older, → newer).

const (
	navPageSize = 30 // one ChatGallery page
	navMaxPages = 3  // items kept: at most navMaxPages pages
	navPrefetch = 3  // ask for the next page this close to an end
	navScanMax  = 40 // pages scanNewer reads at most (1200 items)
)

// navMaxItems is how many items a mediaNav keeps.
const navMaxItems = navPageSize * navMaxPages

// mediaNav keeps the shown message and its neighbours, newest → oldest.
// It never holds more than navMaxPages pages: past that, items on the far
// side of the shown one are dropped (and that end can be paged again).
// Older/Newer return false at the ends or before the page arrived. Not
// safe for concurrent use (main thread).
type mediaNav struct {
	items     []model.Message // newest → oldest; items[cur] is shown
	cur       int
	olderDone bool // the oldest item is the chat's oldest media
	newerDone bool // the newest item is the chat's newest media
	// olderFrom is where the next older page starts when the last one
	// held nothing the lightbox can show (nil: the oldest item).
	olderFrom *model.Cursor
}

func newMediaNav(current model.Message) *mediaNav {
	return &mediaNav{items: []model.Message{current}}
}

// Current is the shown message.
func (n *mediaNav) Current() model.Message { return n.items[n.cur] }

// Len is how many items are kept.
func (n *mediaNav) Len() int { return len(n.items) }

// lightboxable reports whether m can be shown in the lightbox.
func lightboxable(m model.Message) bool {
	return !m.Deleted && m.Media != nil && m.ID != "" && (m.Kind == model.KindImage || m.Kind == model.KindVideo)
}

// AddPage merges a gallery page: older pages hold messages before the
// oldest item, newer ones messages after the newest. Messages on the
// wrong side, duplicates and ones the lightbox cannot show are skipped.
// end marks that side as complete (a short page or the end of a scan).
func (n *mediaNav) AddPage(msgs []model.Message, older, end bool) {
	edge := model.CursorOf(n.items[len(n.items)-1])
	if !older {
		edge = model.CursorOf(n.items[0])
	}
	var add []model.Message
	for _, m := range msgs {
		if c := model.CursorOf(m); older && c.Before(edge) && (n.olderFrom == nil || c.Before(*n.olderFrom)) {
			n.olderFrom = &c
		}
		if !lightboxable(m) || n.index(m.ID) >= 0 || slices.ContainsFunc(add, func(a model.Message) bool { return a.ID == m.ID }) {
			continue
		}
		c := model.CursorOf(m)
		if (older && !c.Before(edge)) || (!older && !edge.Before(c)) {
			continue
		}
		add = append(add, m)
	}
	slices.SortStableFunc(add, func(a, b model.Message) int { return model.CursorOf(b).Compare(model.CursorOf(a)) })
	if older {
		n.items = append(n.items, add...)
		n.olderDone = end
	} else {
		n.items = append(add, n.items...)
		n.cur += len(add)
		n.newerDone = end
	}
	n.trim()
}

// AddPageFrom is AddPage for a page requested from cursor from (the
// NeedOlder/NeedNewer cursor at request time). When that edge has moved
// meanwhile (a trim or a removal), merging would leave a gap, so the page
// is dropped (false) and the caller asks again.
func (n *mediaNav) AddPageFrom(msgs []model.Message, older, end bool, from model.Cursor) bool {
	edge := n.newerCursor()
	if older {
		edge = n.olderCursor()
	}
	if edge.Compare(from) != 0 {
		return false
	}
	n.AddPage(msgs, older, end)
	return true
}

// trim drops items on the side farther from the shown one until at most
// navMaxItems remain.
func (n *mediaNav) trim() {
	for len(n.items) > navMaxItems {
		if n.cur < len(n.items)-1-n.cur { // more items on the older side
			n.items = n.items[:len(n.items)-1]
			n.olderDone, n.olderFrom = false, nil
			continue
		}
		n.items = slices.Delete(n.items, 0, 1)
		n.cur--
		n.newerDone = false
	}
}

func (n *mediaNav) index(id string) int {
	return slices.IndexFunc(n.items, func(m model.Message) bool { return m.ID == id })
}

// Older moves to the next older item (← key).
func (n *mediaNav) Older() (model.Message, bool) {
	if n.cur+1 >= len(n.items) {
		return model.Message{}, false
	}
	n.cur++
	return n.items[n.cur], true
}

// Newer moves to the next newer item (→ key).
func (n *mediaNav) Newer() (model.Message, bool) {
	if n.cur == 0 {
		return model.Message{}, false
	}
	n.cur--
	return n.items[n.cur], true
}

// HasOlder and HasNewer report whether a move is possible now.
func (n *mediaNav) HasOlder() bool { return n.cur+1 < len(n.items) }
func (n *mediaNav) HasNewer() bool { return n.cur > 0 }

// NeedOlder returns the cursor to page older items from (ChatGallery's
// before) when the shown item is within navPrefetch of the oldest one.
func (n *mediaNav) NeedOlder() (*model.Cursor, bool) {
	if n.olderDone || len(n.items)-1-n.cur > navPrefetch {
		return nil, false
	}
	c := n.olderCursor()
	return &c, true
}

// olderCursor is where the next older page starts.
func (n *mediaNav) olderCursor() model.Cursor {
	c := model.CursorOf(n.items[len(n.items)-1])
	if n.olderFrom != nil && n.olderFrom.Before(c) {
		c = *n.olderFrom
	}
	return c
}

// newerCursor is the newest item's cursor (scanNewer's above).
func (n *mediaNav) newerCursor() model.Cursor { return model.CursorOf(n.items[0]) }

// NeedNewer returns the cursor of the newest item (scanNewer's above)
// when the shown item is within navPrefetch of it.
func (n *mediaNav) NeedNewer() (*model.Cursor, bool) {
	if n.newerDone || n.cur > navPrefetch {
		return nil, false
	}
	c := n.newerCursor()
	return &c, true
}

// SetEnd marks a side complete without a page (e.g. the scan failed).
func (n *mediaNav) SetEnd(older bool) {
	if older {
		n.olderDone = true
	} else {
		n.newerDone = true
	}
}

// Update replaces the item with m's ID (a download state change); false
// when it is not kept.
func (n *mediaNav) Update(m model.Message) bool {
	i := n.index(m.ID)
	if i < 0 {
		return false
	}
	n.items[i] = m
	return true
}

// Remove drops message id (deleted); the shown item cannot be removed
// (false) — the lightbox closes instead.
func (n *mediaNav) Remove(id string) bool {
	i := n.index(id)
	if i < 0 || i == n.cur {
		return false
	}
	n.items = slices.Delete(n.items, i, i+1)
	if i < n.cur {
		n.cur--
	}
	return true
}

// errNavScanTooDeep: the shown item is more than navScanMax pages below
// the newest media; newer neighbours are not offered.
var errNavScanTooDeep = errors.New("lightbox: newer media too far from the newest")

// scanNewer finds the (at most keep) items immediately newer than above:
// it pages fetch (ChatGallery with before; nil = newest; pages of limit,
// newest → oldest) from the top until it meets an item at or before
// above. Items the lightbox cannot show are skipped. top reports that every newer item was returned (nothing newer
// is left). Reading more than maxPages pages fails with
// errNavScanTooDeep. Runs off the main thread.
func scanNewer(fetch func(before *model.Cursor) ([]model.Message, error), above model.Cursor, limit, keep, maxPages int) (newer []model.Message, top bool, err error) {
	keep = max(keep, 1)
	var before *model.Cursor
	dropped := false
	var window []model.Message
	for range maxPages {
		page, err := fetch(before)
		if err != nil {
			return nil, false, err
		}
		for _, m := range page {
			if !above.Before(model.CursorOf(m)) {
				return window, !dropped, nil
			}
			if !lightboxable(m) {
				continue
			}
			window = append(window, m)
			if len(window) > keep {
				window = slices.Delete(window, 0, 1)
				dropped = true
			}
		}
		if len(page) < limit || len(page) == 0 {
			return window, !dropped, nil // above is older than every page
		}
		c := model.CursorOf(page[len(page)-1])
		before = &c
	}
	return nil, false, errNavScanTooDeep
}
