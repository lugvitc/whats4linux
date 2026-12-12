package fake

import (
	"context"
	"slices"

	"github.com/lugvitc/whats4linux/internal/model"
)

var _ model.StatusService = (*Backend)(nil)

// statusTTL is how long a status update is visible.
const statusTTL = day

// StatusUpdates groups the last 24 h of status updates by sender (oldest
// update first), newest group first.
func (b *Backend) StatusUpdates(ctx context.Context) ([]model.StatusGroup, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, ErrClosed
	}
	cutoff := b.opts.Now().Add(-statusTTL)
	byID := map[string]int{}
	out := []model.StatusGroup{}
	// m5 stores its updates as the messages of status@broadcast (as the
	// real backend does); x.statuses holds extra ones (tests).
	all := append(slices.Clone(b.msgs[model.StatusBroadcastJID]), b.x.statuses...)
	for _, m := range all {
		if !m.At.After(cutoff) {
			continue
		}
		i, ok := byID[m.SenderID]
		if !ok {
			i = len(out)
			byID[m.SenderID] = i
			name := b.contactNameLocked(m.SenderID)
			if name == "" {
				name = m.SenderName
			}
			out = append(out, model.StatusGroup{SenderID: m.SenderID, Name: name})
		}
		g := &out[i]
		g.Updates = append(g.Updates, m)
		if m.At.After(g.LastAt) {
			g.LastAt = m.At
		}
	}
	for i := range out {
		slices.SortStableFunc(out[i].Updates, func(a, c model.Message) int { return a.At.Compare(c.At) })
		for _, m := range out[i].Updates {
			if slices.ContainsFunc(b.x.statusViews, func(v StatusViewCall) bool { return v.ID == m.ID }) {
				out[i].Viewed = append(out[i].Viewed, m.ID)
			}
		}
	}
	slices.SortStableFunc(out, func(a, c model.StatusGroup) int { return c.LastAt.Compare(a.LastAt) })
	return out, nil
}

// StatusViewCall is one MarkStatusViewed call (tests read them with
// StatusViewCalls).
type StatusViewCall struct{ Poster, ID string }

// MarkStatusViewed records the call (no receipts exist in the fake); the
// update then counts as viewed in StatusUpdates.
func (b *Backend) MarkStatusViewed(ctx context.Context, posterJID, statusID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return ErrClosed
	}
	b.x.statusViews = append(b.x.statusViews, StatusViewCall{Poster: posterJID, ID: statusID})
	return nil
}

// StatusViewCalls returns the MarkStatusViewed calls so far (tests).
func (b *Backend) StatusViewCalls() []StatusViewCall {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.x.statusViews)
}
