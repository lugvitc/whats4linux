package gtkui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

var navBase = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

// navMsg is gallery item i (larger i = older).
func navMsg(i int) model.Message {
	return model.Message{ID: fmt.Sprintf("n%04d", i), ChatID: "c", Kind: model.KindImage,
		At: navBase.Add(-time.Duration(i) * time.Minute), Media: &model.Media{}}
}

func navRange(from, to int) []model.Message {
	var out []model.Message
	for i := from; i < to; i++ {
		out = append(out, navMsg(i))
	}
	return out
}

func navIDs(n *mediaNav) []string {
	var ids []string
	for _, m := range n.items {
		ids = append(ids, m.ID)
	}
	return ids
}

func TestMediaNav(t *testing.T) {
	n := newMediaNav(navMsg(10))
	if n.Current().ID != "n0010" || n.HasOlder() || n.HasNewer() || n.Len() != 1 {
		t.Fatal("fresh nav")
	}
	if _, ok := n.Older(); ok {
		t.Fatal("older before any page")
	}
	if _, ok := n.Newer(); ok {
		t.Fatal("newer before any page")
	}
	c, ok := n.NeedOlder()
	if !ok || c.ID != "n0010" {
		t.Fatalf("NeedOlder %v %v", c, ok)
	}
	c, ok = n.NeedNewer()
	if !ok || c.ID != "n0010" {
		t.Fatalf("NeedNewer %v %v", c, ok)
	}

	// Older page (with a duplicate of the current and a newer stray, both skipped).
	page := append(navRange(11, 14), navMsg(10), navMsg(3), navMsg(12))
	n.AddPage(page, true, false)
	if got := navIDs(n); !slices.Equal(got, []string{"n0010", "n0011", "n0012", "n0013"}) {
		t.Fatalf("after older page %v", got)
	}
	// Newer page arrives unsorted.
	n.AddPage([]model.Message{navMsg(9), navMsg(7), navMsg(8), navMsg(15)}, false, true)
	if got := navIDs(n); !slices.Equal(got, []string{"n0007", "n0008", "n0009", "n0010", "n0011", "n0012", "n0013"}) {
		t.Fatalf("after newer page %v", got)
	}
	if n.Current().ID != "n0010" {
		t.Fatalf("current moved: %s", n.Current().ID)
	}
	if _, ok := n.NeedNewer(); ok {
		t.Fatal("newer end reached but NeedNewer")
	}

	// ← older, → newer, ends stop.
	for _, want := range []string{"n0011", "n0012", "n0013"} {
		m, ok := n.Older()
		if !ok || m.ID != want {
			t.Fatalf("older → %s %v want %s", m.ID, ok, want)
		}
	}
	if _, ok := n.Older(); ok {
		t.Fatal("past the oldest")
	}
	if c, ok := n.NeedOlder(); !ok || c.ID != "n0013" {
		t.Fatalf("NeedOlder at the end %v %v", c, ok)
	}
	n.AddPage(nil, true, true)
	if _, ok := n.NeedOlder(); ok {
		t.Fatal("older end reached but NeedOlder")
	}
	for range 6 {
		n.Newer()
	}
	if n.Current().ID != "n0007" || n.HasNewer() {
		t.Fatalf("newest %s", n.Current().ID)
	}
	if _, ok := n.Newer(); ok {
		t.Fatal("past the newest")
	}
}

func TestMediaNavSkipsUnviewable(t *testing.T) {
	n := newMediaNav(navMsg(0))
	doc := navMsg(1)
	doc.Kind = model.KindDocument
	del := navMsg(2)
	del.Deleted = true
	noMedia := navMsg(3)
	noMedia.Media = nil
	video := navMsg(4)
	video.Kind = model.KindVideo
	noID := navMsg(5)
	noID.ID = ""
	n.AddPage([]model.Message{doc, del, noMedia, video, noID}, true, false)
	if got := navIDs(n); !slices.Equal(got, []string{"n0000", "n0004"}) {
		t.Fatalf("items %v", got)
	}
}

func TestMediaNavOlderFromSkippedPage(t *testing.T) {
	// A full page of unviewable items: the next request starts after it.
	n := newMediaNav(navMsg(0))
	var page []model.Message
	for i := 1; i <= 5; i++ {
		m := navMsg(i)
		m.Kind = model.KindAudio
		page = append(page, m)
	}
	n.AddPage(page, true, false)
	c, ok := n.NeedOlder()
	if !ok || c.ID != "n0005" {
		t.Fatalf("NeedOlder %v %v", c, ok)
	}
	// Then real items arrive: the cursor follows the oldest kept item.
	n.AddPage(navRange(6, 8), true, false)
	if c, _ := n.NeedOlder(); c.ID != "n0007" {
		t.Fatalf("NeedOlder after items %v", c.ID)
	}
}

func TestMediaNavPageCap(t *testing.T) {
	n := newMediaNav(navMsg(0))
	for p := range 5 {
		n.AddPage(navRange(1+p*navPageSize, 1+(p+1)*navPageSize), true, false)
		if n.Len() > navMaxItems {
			t.Fatalf("page %d: %d items", p, n.Len())
		}
	}
	// The current (newest) is kept; the oldest beyond the cap were dropped
	// and can be paged again.
	if n.Current().ID != "n0000" || n.Len() != navMaxItems {
		t.Fatalf("current %s len %d", n.Current().ID, n.Len())
	}
	// Walk to the far end: newer items are dropped as older pages arrive.
	for n.HasOlder() {
		n.Older()
	}
	if c, ok := n.NeedOlder(); !ok || c.ID != n.items[n.Len()-1].ID {
		t.Fatalf("NeedOlder after trim %v %v", c, ok)
	}
	last := n.Current().ID
	n.AddPage(navRange(navMaxItems, navMaxItems+navPageSize), true, false)
	if n.Len() > navMaxItems || n.Current().ID != last {
		t.Fatalf("after far page: len %d current %s want %s", n.Len(), n.Current().ID, last)
	}
	if n.newerDone {
		t.Fatal("dropping newer items must reopen the newer side")
	}
	if c, ok := n.NeedNewer(); ok {
		t.Fatalf("NeedNewer far from the newest end: %v", c)
	}
	// Newer pages trim the farther (newer) side; the older side stays.
	n2 := newMediaNav(navMsg(200))
	n2.AddPage(navRange(201, 201+navPageSize), true, true)
	for p := range 4 {
		n2.AddPage(navRange(200-(p+1)*navPageSize, 200-p*navPageSize), false, false)
	}
	if n2.Len() > navMaxItems || n2.Current().ID != "n0200" || !n2.olderDone || n2.newerDone || n2.items[n2.Len()-1].ID != "n0230" {
		t.Fatalf("newer trim: len %d current %s olderDone %v newerDone %v", n2.Len(), n2.Current().ID, n2.olderDone, n2.newerDone)
	}
	// Older pages with the shown item near the newest trim the older side.
	n3 := newMediaNav(navMsg(0))
	n3.AddPage(navRange(1, 100), true, true)
	if n3.Len() != navMaxItems || n3.olderDone {
		t.Fatalf("older trim: len %d olderDone %v", n3.Len(), n3.olderDone)
	}
}

func TestMediaNavCurrentNotInFirstPage(t *testing.T) {
	// The shown item (a sticker opened from its bubble) is not a gallery
	// item: neighbours are still placed around it by time.
	cur := navMsg(5)
	cur.Kind = model.KindSticker
	n := newMediaNav(cur)
	n.AddPage(navRange(6, 9), true, true)
	n.AddPage(navRange(0, 5), false, true)
	if got := navIDs(n); len(got) != 9 || n.Current().ID != "n0005" || n.cur != 5 {
		t.Fatalf("items %v cur %d", got, n.cur)
	}
}

func TestMediaNavUpdateRemove(t *testing.T) {
	n := newMediaNav(navMsg(2))
	n.AddPage(navRange(3, 6), true, true)
	n.AddPage(navRange(0, 2), false, true)
	up := navMsg(4)
	up.Media = &model.Media{State: model.MediaReady}
	if !n.Update(up) || n.items[4].Media.State != model.MediaReady {
		t.Fatal("update")
	}
	if n.Update(navMsg(99)) {
		t.Fatal("update of an unknown item")
	}
	if n.Remove("n0002") {
		t.Fatal("removed the current item")
	}
	if n.Remove("n0099") {
		t.Fatal("removed an unknown item")
	}
	if !n.Remove("n0000") || n.Current().ID != "n0002" || n.cur != 1 {
		t.Fatalf("remove newer: cur %d %s", n.cur, n.Current().ID)
	}
	if !n.Remove("n0005") || n.Current().ID != "n0002" || n.Len() != 4 {
		t.Fatalf("remove older: %v", navIDs(n))
	}
	n.SetEnd(true)
	n.SetEnd(false)
	n2 := newMediaNav(navMsg(0))
	n2.SetEnd(true)
	n2.SetEnd(false)
	if _, ok := n2.NeedOlder(); ok {
		t.Fatal("SetEnd(older)")
	}
	if _, ok := n2.NeedNewer(); ok {
		t.Fatal("SetEnd(newer)")
	}
}

// galleryFetch pages all (newest → oldest) like ChatGallery.
func galleryFetch(all []model.Message, limit int, calls *int) func(*model.Cursor) ([]model.Message, error) {
	return func(before *model.Cursor) ([]model.Message, error) {
		*calls++
		var out []model.Message
		for _, m := range all {
			if before != nil && !model.CursorOf(m).Before(*before) {
				continue
			}
			if out = append(out, m); len(out) == limit {
				break
			}
		}
		return out, nil
	}
}

func TestScanNewer(t *testing.T) {
	all := navRange(0, 100)
	calls := 0
	// Item 50: the 10 items right above it, more exist (not top).
	got, top, err := scanNewer(galleryFetch(all, 7, &calls), model.CursorOf(navMsg(50)), 7, 10, navScanMax)
	if err != nil || top {
		t.Fatalf("err %v top %v", err, top)
	}
	if ids := idsOf(got); !slices.Equal(ids, idsOf(navRange(40, 50))) {
		t.Fatalf("window %v", ids)
	}
	// Near the top: everything newer, top.
	got, top, err = scanNewer(galleryFetch(all, 7, &calls), model.CursorOf(navMsg(3)), 7, 10, navScanMax)
	if err != nil || !top || !slices.Equal(idsOf(got), idsOf(navRange(0, 3))) {
		t.Fatalf("top scan %v %v %v", idsOf(got), top, err)
	}
	// The newest item: nothing newer.
	got, top, err = scanNewer(galleryFetch(all, 7, &calls), model.CursorOf(navMsg(0)), 7, 10, navScanMax)
	if err != nil || !top || len(got) != 0 {
		t.Fatalf("newest %v %v %v", got, top, err)
	}
	// An item older than everything: every item, short last page ends it.
	got, top, err = scanNewer(galleryFetch(all, 7, &calls), model.CursorOf(navMsg(1000)), 7, 200, navScanMax)
	if err != nil || !top || len(got) != 100 {
		t.Fatalf("below all: %d %v %v", len(got), top, err)
	}
	// Too deep.
	calls = 0
	if _, _, err = scanNewer(galleryFetch(all, 7, &calls), model.CursorOf(navMsg(99)), 7, 10, 3); !errors.Is(err, errNavScanTooDeep) || calls != 3 {
		t.Fatalf("deep: %v after %d calls", err, calls)
	}
	// Fetch errors pass through.
	boom := errors.New("boom")
	if _, _, err = scanNewer(func(*model.Cursor) ([]model.Message, error) { return nil, boom }, model.Cursor{}, 7, 10, 3); !errors.Is(err, boom) {
		t.Fatalf("error %v", err)
	}
	// Empty gallery.
	if got, top, err = scanNewer(func(*model.Cursor) ([]model.Message, error) { return nil, nil }, model.CursorOf(navMsg(1)), 7, 0, 3); err != nil || !top || got != nil {
		t.Fatalf("empty %v %v %v", got, top, err)
	}
	// Unviewable items are skipped (and do not count toward keep).
	mixed := navRange(0, 6)
	mixed[1].Kind = model.KindDocument
	mixed[2].Deleted = true
	got, top, _ = scanNewer(galleryFetch(mixed, 10, &calls), model.CursorOf(navMsg(5)), 10, 2, 3)
	if !slices.Equal(idsOf(got), []string{"n0003", "n0004"}) || top {
		t.Fatalf("mixed %v top %v", idsOf(got), top)
	}
}

func idsOf(ms []model.Message) []string {
	ids := make([]string, 0, len(ms))
	for _, m := range ms {
		ids = append(ids, m.ID)
	}
	return ids
}

// galleryPages is a MediaGallery over a fixed newest → oldest list.
type galleryPages struct {
	all   []model.Message
	err   error
	calls int
}

func (g *galleryPages) ChatGallery(_ context.Context, chatID string, kind model.GalleryKind, limit int, before *model.Cursor) ([]model.Message, error) {
	g.calls++
	if g.err != nil {
		return nil, g.err
	}
	calls := 0
	return galleryFetch(g.all, limit, &calls)(before)
}

func TestFindGalleryMessage(t *testing.T) {
	g := &galleryPages{all: navRange(0, 100)}
	m, err := findGalleryMessage(context.Background(), g, "c", "n0075")
	if err != nil || m.ID != "n0075" || g.calls != 3 {
		t.Fatalf("found %q %v after %d pages", m.ID, err, g.calls)
	}
	if _, err := findGalleryMessage(context.Background(), g, "c", "nope"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	boom := errors.New("boom")
	if _, err := findGalleryMessage(context.Background(), &galleryPages{err: boom}, "c", "x"); !errors.Is(err, boom) {
		t.Fatalf("error: %v", err)
	}
	// Deeper than the scan bound: not found.
	deep := &galleryPages{all: navRange(0, navPageSize*navScanMax+5)}
	if _, err := findGalleryMessage(context.Background(), deep, "c", navMsg(navPageSize*navScanMax+1).ID); !errors.Is(err, model.ErrNotFound) || deep.calls != navScanMax {
		t.Fatalf("deep: %v after %d pages", err, deep.calls)
	}
}

// TestLightboxShotIDs keeps the screenshot IDs in step with the fake.
func TestLightboxShotIDs(t *testing.T) {
	if shotM4ChatID != fake.M4ChatID || shotM4Image != fake.M4MsgImage || shotM4Portrait != fake.M4MsgImagePortrait || shotM4Video != fake.M4MsgVideo {
		t.Fatal("lightbox screenshot IDs differ from the fake m4 fixtures")
	}
}

// TestMediaNavAddPageFrom: a page requested from an edge that moved
// meanwhile (trim, removal) is dropped instead of leaving a gap.
func TestMediaNavAddPageFrom(t *testing.T) {
	n := newMediaNav(navMsg(0))
	n.AddPage(navRange(1, 91), true, false) // trimmed to 90: oldest n0089
	asked := n.olderCursor()
	if asked.ID != "n0089" {
		t.Fatalf("older cursor %s", asked.ID)
	}
	// Newer items arrive first and trim the older side: oldest n0084.
	var newer []model.Message
	for i := 5; i >= 1; i-- {
		m := navMsg(0)
		m.ID, m.At = fmt.Sprintf("m%d", i), navBase.Add(time.Duration(i)*time.Minute)
		newer = append(newer, m)
	}
	if !n.AddPageFrom(newer, false, true, n.newerCursor()) || n.items[len(n.items)-1].ID != "n0084" {
		t.Fatalf("newer page: oldest %s", n.items[len(n.items)-1].ID)
	}
	before := navIDs(n)
	if n.AddPageFrom(navRange(90, 120), true, false, asked) || !slices.Equal(navIDs(n), before) {
		t.Fatal("stale older page merged (gap n0085–n0089)")
	}
	n.Newer() // shown nearer the middle so the page is kept
	n.Older()
	for range 40 {
		n.Older()
	}
	if !n.AddPageFrom(navRange(85, 115), true, false, n.olderCursor()) || n.index("n0085") < 0 {
		t.Fatal("fresh older page dropped")
	}
	// Newer side: the newest item removed while the scan ran.
	n2 := newMediaNav(navMsg(50))
	n2.AddPage(navRange(45, 50), false, false)
	above := n2.newerCursor()
	n2.Remove("n0045")
	if n2.AddPageFrom(navRange(40, 45), false, true, above) || n2.newerDone {
		t.Fatal("stale newer page merged")
	}
	if !n2.AddPageFrom(navRange(40, 46), false, true, n2.newerCursor()) || n2.items[0].ID != "n0040" || !n2.newerDone {
		t.Fatalf("fresh newer page: %v", navIDs(n2))
	}
}

func TestMediaDownloadsHeld(t *testing.T) {
	var none *mediaDownloads
	if none.Held("c", "m") {
		t.Fatal("nil holds")
	}
	d := &mediaDownloads{holds: map[mediaKey]int{}}
	if d.Held("c", "m") {
		t.Fatal("held before Hold")
	}
	d.Hold("c", "m")
	d.Hold("c", "m")
	d.Release("c", "m")
	if !d.Held("c", "m") || d.Held("c", "other") {
		t.Fatal("Held after Hold×2, Release×1")
	}
}
