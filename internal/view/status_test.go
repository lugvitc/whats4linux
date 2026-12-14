package view

import (
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestStoryKindOf(t *testing.T) {
	cases := []struct {
		m    model.Message
		want StoryKind
	}{
		{model.Message{Kind: model.KindText, Text: "hi"}, StoryText},
		{model.Message{Kind: model.KindText}, StoryText},
		{model.Message{Kind: model.KindImage}, StoryImage},
		{model.Message{Kind: model.KindVideo}, StoryVideo},
		{model.Message{Kind: model.KindVideo, Media: &model.Media{GIF: true}}, StoryVideo},
		{model.Message{Kind: model.KindAudio}, StoryUnsupported},
		{model.Message{Kind: model.KindDocument}, StoryUnsupported},
		{model.Message{Kind: model.KindSticker}, StoryUnsupported},
		{model.Message{Kind: model.KindPoll}, StoryUnsupported},
		{model.Message{Kind: model.KindDeleted}, StoryUnsupported},
		{model.Message{Kind: model.KindUnsupported}, StoryUnsupported},
		{model.Message{Kind: model.KindPinNotice}, StoryUnsupported},
		{model.Message{Kind: model.KindImage, Deleted: true}, StoryUnsupported},
		{model.Message{Kind: model.MessageKind(999)}, StoryUnsupported},
	}
	for i, c := range cases {
		if got := StoryKindOf(c.m); got != c.want {
			t.Errorf("%d: kind %d deleted %v → %d, want %d", i, c.m.Kind, c.m.Deleted, got, c.want)
		}
	}
}

// tickN ticks p n times by dt, returning how many ticks reported a change.
func tickN(p *StoryPlayer, n int, dt time.Duration) int {
	changed := 0
	for range n {
		if p.Tick(dt) {
			changed++
		}
	}
	return changed
}

func TestStoryPlayerAdvance(t *testing.T) {
	p := NewStoryPlayer(3)
	if p.Done() || p.Index() != 0 || p.Len() != 3 || !p.Running() {
		t.Fatal("fresh player")
	}
	const dt = 50 * time.Millisecond
	steps := int(StoryDuration / dt)
	if got := tickN(p, steps-1, dt); got != steps-1 || p.Index() != 0 {
		t.Fatalf("before the end: %d changes, idx %d", got, p.Index())
	}
	if !p.Tick(dt) || p.Index() != 1 || p.Fraction(1) != 0 || p.Fraction(0) != 1 {
		t.Fatalf("advance: idx %d", p.Index())
	}
	// A big tick never skips an item.
	if !p.Tick(time.Hour) || p.Index() != 2 {
		t.Fatalf("big tick idx %d", p.Index())
	}
	if !p.Tick(StoryDuration) || !p.Done() || p.Running() {
		t.Fatal("not done after the last item")
	}
	if p.Tick(dt) || p.Index() != 2 {
		t.Fatal("tick after done")
	}
	for i := range 3 {
		if p.Fraction(i) != 1 {
			t.Fatalf("done fraction %d = %v", i, p.Fraction(i))
		}
	}
	// Zero and negative ticks change nothing.
	q := NewStoryPlayer(2)
	if q.Tick(0) || q.Tick(-time.Second) || q.Fraction(0) != 0 {
		t.Fatal("zero tick changed the player")
	}
}

func TestStoryPlayerPauseLoadingVideo(t *testing.T) {
	p := NewStoryPlayer(2)
	p.Tick(time.Second)
	p.SetPaused(true)
	if !p.Paused() || p.Running() || p.Tick(time.Second) || p.Fraction(0) != 0.2 {
		t.Fatalf("paused: %v", p.Fraction(0))
	}
	p.SetPaused(false)
	p.SetLoading(true)
	if !p.Loading() || p.Running() || p.Tick(time.Hour) || p.Index() != 0 {
		t.Fatal("loading advanced")
	}
	p.SetLoading(false)
	if !p.Running() || !p.Tick(time.Second) || p.Fraction(0) != 0.4 {
		t.Fatalf("resumed %v", p.Fraction(0))
	}

	// Video: the clock does not move it; progress comes from the stream
	// and it advances on Next (ended).
	p.SetVideo(true)
	if !p.Video() || p.Running() || p.Tick(time.Hour) || p.Index() != 0 {
		t.Fatal("video advanced on the clock")
	}
	if p.Fraction(0) != 0 {
		t.Fatalf("video fraction before progress %v", p.Fraction(0))
	}
	for _, c := range []struct{ in, want float64 }{{0.5, 0.5}, {-1, 0}, {7, 1}, {math.NaN(), 0}, {math.Inf(1), 1}} {
		p.SetVideoProgress(c.in)
		if got := p.Fraction(0); got != c.want {
			t.Fatalf("video progress %v → %v, want %v", c.in, got, c.want)
		}
	}
	p.Next()
	if p.Index() != 1 || p.Video() || p.Loading() || p.Fraction(1) != 0 {
		t.Fatal("per-item flags survived Next")
	}
	// Paused survives item changes (the user's choice).
	p.SetPaused(true)
	p.Prev()
	if !p.Paused() || p.Index() != 0 {
		t.Fatal("pause lost on Prev")
	}
	// Setters on a done player are harmless.
	d := NewStoryPlayer(0)
	d.SetPaused(true)
	d.SetLoading(true)
	d.SetVideo(true)
	d.SetVideoProgress(0.5)
	if !d.Done() || d.Running() || d.Tick(time.Second) {
		t.Fatal("done player moved")
	}
}

func TestStoryPlayerPrevNext(t *testing.T) {
	p := NewStoryPlayer(3)
	p.Tick(2 * time.Second)
	p.Prev() // first: restart the current one
	if p.Index() != 0 || p.Fraction(0) != 0 || p.Done() {
		t.Fatalf("prev on first: idx %d frac %v", p.Index(), p.Fraction(0))
	}
	p.SetVideo(true)
	p.SetVideoProgress(0.7)
	p.Prev() // restart keeps the item's video flag, resets its progress
	if !p.Video() || p.Fraction(0) != 0 {
		t.Fatal("restart of a video")
	}
	p.Next()
	p.Next()
	if p.Index() != 2 || p.Done() {
		t.Fatalf("idx %d", p.Index())
	}
	p.Tick(time.Second)
	p.Prev()
	if p.Index() != 1 || p.Fraction(1) != 0 || p.Fraction(2) != 0 {
		t.Fatal("prev from the last")
	}
	p.Next()
	p.Next() // past the last
	if !p.Done() || p.Index() != 2 {
		t.Fatalf("next on last: done %v idx %d", p.Done(), p.Index())
	}
	p.Next()
	p.Prev()
	if !p.Done() || p.Index() != 2 {
		t.Fatal("moved after done")
	}
}

func TestStoryPlayerFraction(t *testing.T) {
	p := NewStoryPlayer(4)
	p.Next()
	p.Tick(StoryDuration / 4)
	want := []float64{1, 0.25, 0, 0}
	for i, w := range want {
		if got := p.Fraction(i); got != w {
			t.Fatalf("fraction %d = %v, want %v", i, got, w)
		}
	}
	for _, i := range []int{-1, 4, 100} {
		if p.Fraction(i) != 0 {
			t.Fatalf("out of range %d", i)
		}
	}
}

func TestStoryPlayerEmpty(t *testing.T) {
	for _, n := range []int{0, -1, math.MinInt} {
		p := NewStoryPlayer(n)
		if !p.Done() || p.Len() != 0 || p.Index() != 0 || p.Running() || p.Fraction(0) != 0 {
			t.Fatalf("n=%d: not done", n)
		}
		p.Next()
		p.Prev()
		if p.Tick(time.Second) {
			t.Fatal("tick changed an empty player")
		}
	}
	one := NewStoryPlayer(1)
	one.Prev()
	if one.Done() || one.Index() != 0 {
		t.Fatal("prev on a single item")
	}
	if !one.Tick(StoryDuration) || !one.Done() || one.Fraction(0) != 1 {
		t.Fatal("single item not done after its duration")
	}
	two := NewStoryPlayer(1)
	two.Next()
	if !two.Done() {
		t.Fatal("next on a single item")
	}
}

func TestStatusCountLabel(t *testing.T) {
	for n, want := range map[int]string{1: "1 update", 0: "0 updates", 3: "3 updates", -2: "0 updates", 1000: "1000 updates"} {
		if got := StatusCountLabel(n); got != want {
			t.Errorf("%d → %q, want %q", n, got, want)
		}
	}
}

func statusMsg(id, sender string, at time.Time) model.Message {
	return model.Message{ID: id, ChatID: model.StatusBroadcastJID, SenderID: sender, At: at, Kind: model.KindText}
}

func TestPruneStatuses(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	edge := now.Add(-StatusWindow)
	in := []model.StatusGroup{
		{SenderID: "a", Name: "A", Updates: []model.Message{
			statusMsg("a1", "a", edge),                      // exactly 24 h: gone
			statusMsg("a2", "a", edge.Add(time.Nanosecond)), // stays
			statusMsg("a3", "a", now.Add(-time.Hour)),
		}, LastAt: now.Add(-time.Hour)},
		{SenderID: "b", Name: "B", Updates: []model.Message{statusMsg("b1", "b", edge.Add(-time.Hour))}, LastAt: edge.Add(-time.Hour)},
		{SenderID: "c", Name: "C", Updates: nil},
		{SenderID: "d", Name: "D", Updates: []model.Message{statusMsg("d1", "d", now.Add(-2*time.Hour))}, LastAt: now.Add(-2 * time.Hour)},
	}
	orig := slices.Clone(in[0].Updates)
	got := PruneStatuses(in, now)
	if len(got) != 2 || got[0].SenderID != "a" || got[1].SenderID != "d" {
		t.Fatalf("groups %+v", got)
	}
	if ids := []string{got[0].Updates[0].ID, got[0].Updates[1].ID}; !slices.Equal(ids, []string{"a2", "a3"}) || len(got[0].Updates) != 2 {
		t.Fatalf("a updates %v", ids)
	}
	if !got[0].LastAt.Equal(now.Add(-time.Hour)) {
		t.Fatal("LastAt")
	}
	// The input is not modified.
	if !slices.EqualFunc(in[0].Updates, orig, func(a, b model.Message) bool { return a.ID == b.ID }) || len(in) != 4 {
		t.Fatal("input mutated")
	}
	got[0].Updates[0].ID = "x"
	if in[0].Updates[1].ID != "a2" {
		t.Fatal("result shares the input's backing array")
	}
	if out := PruneStatuses(nil, now); out == nil || len(out) != 0 {
		t.Fatal("nil input")
	}
	// LastAt is the newest remaining update even when it was stale.
	stale := []model.StatusGroup{{SenderID: "e", Updates: []model.Message{
		statusMsg("e1", "e", now.Add(-3*time.Hour)), statusMsg("e2", "e", now.Add(-time.Hour)),
	}}}
	if g := PruneStatuses(stale, now); !g[0].LastAt.Equal(now.Add(-time.Hour)) {
		t.Fatalf("LastAt %v", g[0].LastAt)
	}
	// Big input: 10 000 updates in one group.
	var big []model.Message
	for i := range 10000 {
		big = append(big, statusMsg(strings.Repeat("x", i%7)+string(rune('a'+i%26)), "z", now.Add(-time.Duration(i)*10*time.Second)))
	}
	g := PruneStatuses([]model.StatusGroup{{SenderID: "z", Updates: big}}, now)
	if len(g) != 1 || len(g[0].Updates) != 8640 {
		t.Fatalf("big %d", len(g[0].Updates))
	}
}

func TestStoryPlayerRemove(t *testing.T) {
	p := NewStoryPlayer(4)
	p.Next()
	p.Next() // idx 2
	p.Tick(time.Second)
	p.Remove(3) // after: nothing moves
	if p.Len() != 3 || p.Index() != 2 || p.Fraction(2) == 0 {
		t.Fatalf("after current: len %d idx %d", p.Len(), p.Index())
	}
	p.Remove(0) // before: the index follows
	if p.Len() != 2 || p.Index() != 1 || p.Fraction(1) == 0 {
		t.Fatalf("before current: len %d idx %d", p.Len(), p.Index())
	}
	p.Remove(-1)
	p.Remove(2)
	if p.Len() != 2 {
		t.Fatal("out of range removed")
	}
	// The current one: the next shows from the start.
	q := NewStoryPlayer(3)
	q.SetVideo(true)
	q.SetVideoProgress(0.5)
	q.SetLoading(true)
	q.Remove(0)
	if q.Len() != 2 || q.Index() != 0 || q.Done() || q.Video() || q.Loading() || q.Fraction(0) != 0 {
		t.Fatal("current removed: next from the start")
	}
	// The current and last: Done.
	q.Next()
	q.Remove(1)
	if !q.Done() || q.Len() != 1 {
		t.Fatal("last removed: done")
	}
	q.Remove(0) // done: nothing
	if q.Len() != 1 {
		t.Fatal("removed after done")
	}
	// The only one.
	r := NewStoryPlayer(1)
	r.Remove(0)
	if !r.Done() || r.Len() != 0 {
		t.Fatal("only one removed")
	}
}
