package view

import (
	"fmt"
	"math"
	"time"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// Status updates and the story viewer (React Status.tsx: StatusList,
// StoryViewer, STORY_MS).

// StoryDuration is how long a text or image update shows (React STORY_MS).
const StoryDuration = 5 * time.Second

// StatusWindow is how long a status update stays visible.
const StatusWindow = 24 * time.Hour

// StoryKind is how the story viewer shows an update.
type StoryKind int

const (
	StoryText        StoryKind = iota // centred rich text
	StoryImage                        // picture with the caption over it
	StoryVideo                        // video (or its thumbnail) with the caption over it
	StoryAudio                        // playable voice status
	StoryUnsupported                  // a notice that it cannot be shown
)

// StoryKindOf classifies m for the viewer: deleted updates and kinds a
// status cannot be shown as (documents, stickers…) are
// StoryUnsupported.
func StoryKindOf(m model.Message) StoryKind {
	if m.Deleted {
		return StoryUnsupported
	}
	switch m.Kind {
	case model.KindText:
		return StoryText
	case model.KindImage:
		return StoryImage
	case model.KindVideo:
		return StoryVideo
	case model.KindAudio:
		if m.Media != nil {
			return StoryAudio
		}
	}
	return StoryUnsupported
}

// StoryPlayer is the story viewer's clock: which update shows and how far
// its progress bar is. Text and image updates advance after
// StoryDuration of running time; a video advances when it ends (Next) and
// reports its own progress. Not safe for concurrent use (the UI drives it
// from the main thread).
type StoryPlayer struct {
	n, idx    int
	elapsed   time.Duration // running time of the current update
	paused    bool          // the user paused (survives item changes)
	loading   bool          // the current update's media is loading
	video     bool          // the current update is a playing video
	videoFrac float64       // its progress, 0..1
	done      bool          // moved past the last update (or n ≤ 0)
}

// NewStoryPlayer starts at the first of n updates; n ≤ 0 is done at once.
func NewStoryPlayer(n int) *StoryPlayer {
	return &StoryPlayer{n: max(n, 0), done: n <= 0}
}

// Len is the number of updates.
func (p *StoryPlayer) Len() int { return p.n }

// Index is the current update.
func (p *StoryPlayer) Index() int { return p.idx }

// Done reports that the viewer should close (past the last update).
func (p *StoryPlayer) Done() bool { return p.done }

// Paused reports the user's pause.
func (p *StoryPlayer) Paused() bool { return p.paused }

// Loading reports that the current update's media is loading.
func (p *StoryPlayer) Loading() bool { return p.loading }

// Video reports that the current update is a playing video.
func (p *StoryPlayer) Video() bool { return p.video }

// Running reports whether Tick can move the player: the UI keeps its
// timer only while this holds.
func (p *StoryPlayer) Running() bool {
	return !p.done && !p.paused && !p.loading && !p.video
}

// Tick adds dt of running time (ignored unless Running); at
// StoryDuration the next update starts, past the last the player is done.
// It reports whether anything changed. One tick never skips an update.
func (p *StoryPlayer) Tick(dt time.Duration) bool {
	if !p.Running() || dt <= 0 {
		return false
	}
	p.elapsed += dt
	if p.elapsed >= StoryDuration {
		p.Next()
	}
	return true
}

// Next moves to the next update (a video ended, a click on the right, →);
// from the last one the player is done.
func (p *StoryPlayer) Next() {
	if p.done {
		return
	}
	if p.idx >= p.n-1 {
		p.done = true
		return
	}
	p.idx++
	p.resetItem()
}

// Prev moves to the previous update; on the first it restarts it.
func (p *StoryPlayer) Prev() {
	if p.done {
		return
	}
	if p.idx == 0 {
		p.elapsed, p.videoFrac = 0, 0
		return
	}
	p.idx--
	p.resetItem()
}

// resetItem clears the per-update state for a new current update.
// Remove drops update i (revoked while shown): later updates shift down;
// removing the current one shows the one after it from the start (Done
// when it was the last). Out of range or Done: nothing.
func (p *StoryPlayer) Remove(i int) {
	if p.done || i < 0 || i >= p.n {
		return
	}
	p.n--
	switch {
	case i < p.idx:
		p.idx--
	case i == p.idx:
		p.resetItem()
		if p.idx >= p.n {
			p.done = true
		}
	}
}

func (p *StoryPlayer) resetItem() {
	p.elapsed, p.loading, p.video, p.videoFrac = 0, false, false, 0
}

// SetPaused pauses or resumes (Space).
func (p *StoryPlayer) SetPaused(on bool) { p.paused = on }

// SetLoading holds the clock while the current update's media loads.
func (p *StoryPlayer) SetLoading(on bool) {
	if !p.done {
		p.loading = on
	}
}

// SetVideo marks the current update as a playing video: its progress comes
// from SetVideoProgress and it advances on Next (when it ended).
func (p *StoryPlayer) SetVideo(on bool) {
	if !p.done {
		p.video = on
	}
}

// SetVideoProgress sets the current video's progress (clamped to 0..1;
// NaN counts as 0).
func (p *StoryPlayer) SetVideoProgress(f float64) {
	if math.IsNaN(f) {
		f = 0
	}
	p.videoFrac = min(max(f, 0), 1)
}

// Fraction is how full update i's progress bar is: 1 before the current
// update (and for all once done), 0 after it and out of range, the
// current progress for the current one.
func (p *StoryPlayer) Fraction(i int) float64 {
	switch {
	case i < 0 || i >= p.n:
		return 0
	case p.done || i < p.idx:
		return 1
	case i > p.idx:
		return 0
	case p.video:
		return p.videoFrac
	}
	return min(float64(p.elapsed)/float64(StoryDuration), 1)
}

// StatusCountLabel is a status list row's subtitle ("1 update",
// "3 updates").
func StatusCountLabel(n int) string {
	return fmt.Sprintf(i18n.N("%d update", "%d updates", n), max(n, 0))
}

// PruneStatuses returns gs without the updates that are StatusWindow old
// or older at now (exactly 24 h old is gone) and without groups left
// empty; LastAt follows the newest remaining update. The input is not
// modified and the result shares no slices with it.
func PruneStatuses(gs []model.StatusGroup, now time.Time) []model.StatusGroup {
	cutoff := now.Add(-StatusWindow)
	out := make([]model.StatusGroup, 0, len(gs))
	for _, g := range gs {
		var ups []model.Message
		for _, m := range g.Updates {
			if m.At.After(cutoff) {
				ups = append(ups, m)
			}
		}
		if len(ups) == 0 {
			continue
		}
		g.Updates = ups
		g.LastAt = ups[0].At
		for _, m := range ups[1:] {
			if m.At.After(g.LastAt) {
				g.LastAt = m.At
			}
		}
		out = append(out, g)
	}
	return out
}
