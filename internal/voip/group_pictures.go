package voip

import (
	"cmp"
	"errors"
	"slices"
)

// MaxPictures is the most people whose pictures can be decoded at once.
const MaxPictures = 9

// SetPictures chooses how many people's pictures are decoded in the current
// call, 1 to MaxPictures. New places go to the people who wait for one; taken
// away are the places of those whose pictures cannot be shown, then the newest.
// It is for this call only.
func (m *Manager) SetPictures(n int) error {
	if m == nil {
		return errors.New("voip is not ready")
	}
	m.mu.Lock()
	if m.call == nil || callEndedFn(m.call) {
		m.mu.Unlock()
		return ErrNoActiveCall
	}
	m.pictures = min(max(n, 1), MaxPictures)
	gone := m.group.shrinkLocked(m.pictures)
	m.mu.Unlock()
	for _, rx := range gone {
		_ = rx.Close()
	}
	if len(gone) > 0 {
		m.notify()
	}
	return nil
}

// placesLocked is how many people's pictures may be decoded now.
func (m *Manager) placesLocked() int { return cmp.Or(m.pictures, groupPictures) }

// shrinkLocked leaves places for n people. The caller closes the receivers
// without m.mu.
func (g *groupCall) shrinkLocked(n int) []*videoReceiver {
	if g == nil || len(g.video) <= n {
		return nil
	}
	ids := make([]string, 0, len(g.video))
	for id := range g.video {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b string) int {
		x, y := g.video[a], g.video[b]
		if x.failed != y.failed {
			if x.failed {
				return 1
			}
			return -1
		}
		return cmp.Compare(x.place, y.place)
	})
	var gone []*videoReceiver
	for _, id := range ids[n:] {
		gone = append(gone, g.takePlaceLocked(id))
	}
	return gone
}

// takePlaceLocked has the person wait for a place again.
func (g *groupCall) takePlaceLocked(id string) *videoReceiver {
	v := g.video[id]
	delete(g.video, id)
	g.more[id] = waitingVideo{last: v.last, failed: v.failed}
	return v.rx
}
