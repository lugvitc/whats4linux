package gtkui

import (
	"slices"
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Pure helpers of the Status tab and the story viewer (React Status.tsx).

// statusShown reports whether m belongs in the status list: an incoming,
// not deleted update in status@broadcast that the viewer has a kind for
// (the backend applies the same rules, see B3 groupStatuses).
func statusShown(m model.Message) bool {
	if m.ChatID != model.StatusBroadcastJID || m.ID == "" || m.SenderID == "" || m.FromMe || m.Deleted {
		return false
	}
	switch m.Kind {
	case model.KindDeleted, model.KindUnsupported, model.KindPinNotice:
		return false
	}
	return true
}

// statusEventMessage extracts the update of a live EventStatusUpdate.
// Only that event counts: the backend publishes it once per update and
// never for a blocked sender (B3 statusHook), while the plain
// EventNewMessage of status@broadcast has no blocklist filter.
func statusEventMessage(ev model.Event) (model.Message, bool) {
	if ev.Message == nil || ev.Type != model.EventStatusUpdate {
		return model.Message{}, false
	}
	m := *ev.Message
	if m.ChatID == "" {
		m.ChatID = ev.ChatID
	}
	if m.ChatID == "" {
		m.ChatID = model.StatusBroadcastJID
	}
	return m, m.ChatID == model.StatusBroadcastJID
}

// statusDisplayName is the list/viewer name of a sender: the contact name,
// else the push name, else "+<number>" ("" for an unusable JID). Invalid
// UTF-8 is replaced and line breaks flattened.
func statusDisplayName(senderID, name, pushName string) string {
	clean := func(s string) string {
		s = strings.ToValidUTF8(s, "�")
		s = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(s)
		return strings.TrimSpace(s)
	}
	if n := clean(name); n != "" {
		return n
	}
	if n := clean(pushName); n != "" {
		return n
	}
	user, _, _ := strings.Cut(senderID, "@")
	user, _, _ = strings.Cut(user, ":")
	if user == "" {
		return ""
	}
	return "+" + user
}

// mergeStatusEvent returns gs with the live update m: appended to its
// sender's updates (kept in time order) or to a new group named from name
// (see statusDisplayName). A group whose newest update this becomes moves
// up to its place by LastAt (first for a fresh update); an older update
// leaves its group where it is. A duplicate ID (the same update announced
// twice), an update the list does not show, or one already
// view.StatusWindow old at now returns gs unchanged. gs is never modified.
func mergeStatusEvent(gs []model.StatusGroup, m model.Message, name string, now time.Time) []model.StatusGroup {
	if !statusShown(m) || !m.At.After(now.Add(-view.StatusWindow)) {
		return gs
	}
	at := -1
	for i, g := range gs {
		if slices.ContainsFunc(g.Updates, func(u model.Message) bool { return u.ID == m.ID }) {
			return gs
		}
		if g.SenderID == m.SenderID {
			at = i
		}
	}
	var g model.StatusGroup
	if at >= 0 {
		g = gs[at]
	} else {
		g = model.StatusGroup{SenderID: m.SenderID, Name: statusDisplayName(m.SenderID, name, m.SenderName)}
	}
	ups := make([]model.Message, 0, len(g.Updates)+1)
	ups = append(ups, g.Updates...)
	ups = append(ups, m)
	slices.SortStableFunc(ups, func(a, b model.Message) int { return model.CursorOf(a).Compare(model.CursorOf(b)) })
	g.Updates = ups
	if at >= 0 && !m.At.After(g.LastAt) {
		out := slices.Clone(gs)
		out[at] = g
		return out
	}
	if m.At.After(g.LastAt) {
		g.LastAt = m.At
	}
	out := make([]model.StatusGroup, 0, len(gs)+1)
	placed := false
	for i, o := range gs {
		if i == at {
			continue
		}
		if !placed && !o.LastAt.After(g.LastAt) {
			out = append(out, g)
			placed = true
		}
		out = append(out, o)
	}
	if !placed {
		out = append(out, g)
	}
	return out
}

// firstUnseenStatus combines the linked-device and local view records.
// It returns -1 when there is nothing left to view.
func firstUnseenStatus(g model.StatusGroup, viewed map[string]bool) int {
	for i, m := range g.Updates {
		if !viewed[m.ID] && !slices.Contains(g.Viewed, m.ID) {
			return i
		}
	}
	return -1
}

func statusAllViewed(g model.StatusGroup, viewed map[string]bool) bool {
	return len(g.Updates) > 0 && firstUnseenStatus(g, viewed) < 0
}

// statusDisplayOrder keeps each section in newest-first order.
func statusDisplayOrder(gs []model.StatusGroup, viewed map[string]bool) []model.StatusGroup {
	out := make([]model.StatusGroup, 0, len(gs))
	for _, seen := range []bool{false, true} {
		for _, g := range gs {
			if statusAllViewed(g, viewed) == seen {
				out = append(out, g)
			}
		}
	}
	return out
}

// removeStatusUpdates drops the updates with the given IDs (revoked
// statuses) and groups left empty; changed reports whether any went. gs
// is never modified.
func removeStatusUpdates(gs []model.StatusGroup, ids []string) (out []model.StatusGroup, changed bool) {
	if len(ids) == 0 {
		return gs, false
	}
	out = make([]model.StatusGroup, 0, len(gs))
	for _, g := range gs {
		keep := slices.DeleteFunc(slices.Clone(g.Updates), func(u model.Message) bool { return slices.Contains(ids, u.ID) })
		if len(keep) == len(g.Updates) {
			out = append(out, g)
			continue
		}
		changed = true
		if len(keep) == 0 {
			continue
		}
		g.Updates = keep
		g.LastAt = keep[0].At
		for _, u := range keep[1:] {
			if u.At.After(g.LastAt) {
				g.LastAt = u.At
			}
		}
		out = append(out, g)
	}
	if !changed {
		return gs, false
	}
	return out, true
}

// storyCaption is the text of a text update or the caption of a media
// update with its styles, mentions resolved through name (nil: as sent).
func storyCaption(m model.Message, name view.NameFunc) (text string, spans []view.AttrSpan) {
	return view.CaptionRichWithNames(m, name)
}

// storyZone maps a click at x on a stage w wide to the viewer's zones
// (React: prev/next buttons over the left and right thirds): -1 previous,
// +1 next, 0 the middle (or an unknown width).
func storyZone(x, w float64) int {
	switch {
	case w <= 0:
		return 0
	case x < w/3:
		return -1
	case x >= 2*w/3:
		return 1
	}
	return 0
}

// barSeg is one progress bar segment: x offset and width in pixels.
type barSeg struct{ x, w float64 }

// storyBarLayout splits width into n segments separated by gap pixels
// (React: flex-1 bars with gap-1); widths never go negative.
func storyBarLayout(n int, width, gap float64) []barSeg {
	if n <= 0 || width <= 0 {
		return nil
	}
	w := max((width-gap*float64(n-1))/float64(n), 0)
	out := make([]barSeg, n)
	for i := range out {
		out[i] = barSeg{x: float64(i) * (w + gap), w: w}
	}
	return out
}

// storyKey is what a key does in the viewer.
type storyKey int

const (
	storyKeyNone storyKey = iota
	storyKeyClose
	storyKeyPrev
	storyKeyNext
	storyKeyPause
)

// storyKeyFor maps a GDK key name (gdk.KeyvalName) to a viewer action
// (React: Escape, ArrowLeft, ArrowRight; Space pauses).
func storyKeyFor(name string) storyKey {
	switch name {
	case "Escape":
		return storyKeyClose
	case "Left", "KP_Left":
		return storyKeyPrev
	case "Right", "KP_Right":
		return storyKeyNext
	case "space", "KP_Space":
		return storyKeyPause
	}
	return storyKeyNone
}
