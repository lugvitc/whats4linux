package view

import (
	"slices"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// RowKind discriminates timeline rows.
type RowKind int

const (
	RowSeparator RowKind = iota
	RowMessage
)

// Row is one timeline entry: a day separator or a message.
type Row struct {
	Kind                      RowKind
	Key                       string // "d_YYYY-MM-DD" or "m_<id>"
	Label                     string // separator label
	Msg                       *model.Message
	Album                     []model.Message // all displayed children, including Msg
	AlbumID                   string          // consecutive rows with one ID are one album; "" = none
	albumKeys                 []string        // the children's own row keys
	FirstInGroup, LastInGroup bool
}

// SameGroup reports whether consecutive messages a and b share a sender group.
func SameGroup(a, b model.Message) bool {
	return sameGroup(a, b)
}

func sameGroup(a, b model.Message) bool {
	// Each invitation has its own sender and menu, even back-to-back.
	if a.Event != nil && a.Event.PrimaryOnly() || b.Event != nil && b.Event.PrimaryOnly() {
		return false
	}
	return sameSender(a, b) && SameDay(a.At, b.At)
}

// sameSender: our messages are all ours, under whichever of our JIDs.
func sameSender(a, b model.Message) bool {
	return a.FromMe == b.FromMe && (a.FromMe || a.SenderID == b.SenderID)
}

// DaySeparator is the row above the first message of at's local day.
func DaySeparator(at, now time.Time) Row {
	return Row{Kind: RowSeparator, Key: "d_" + at.Format("2006-01-02"), Label: DaySeparatorLabel(at, now)}
}

// BuildRows inserts a separator before the first message of each local day;
// a group is consecutive messages of one sender on the same day.
func BuildRows(msgs []model.Message, now time.Time) []Row {
	if len(msgs) == 0 {
		return nil
	}
	rows := make([]Row, 0, len(msgs)+4)
	for i := range msgs {
		m := msgs[i] // copy: rows must not alias the caller's slice
		if i == 0 || !SameDay(msgs[i-1].At, m.At) {
			rows = append(rows, DaySeparator(m.At, now))
		}
		album := ""
		if m.Media != nil {
			album = m.Media.AlbumID
		}
		rows = append(rows, Row{
			Kind:         RowMessage,
			Key:          "m_" + m.ID,
			Msg:          &m,
			AlbumID:      album,
			FirstInGroup: i == 0 || !sameGroup(msgs[i-1], m),
			LastInGroup:  i == len(msgs)-1 || !sameGroup(m, msgs[i+1]),
		})
	}
	return rows
}

// MergeOlder prepends older (oldest→newest) to cur, dropping IDs already in
// cur. It returns a new slice and never modifies its inputs.
func MergeOlder(cur, older []model.Message) []model.Message {
	have := make(map[string]struct{}, len(cur))
	for _, m := range cur {
		have[m.ID] = struct{}{}
	}
	out := make([]model.Message, 0, len(cur)+len(older))
	for _, m := range older {
		if _, dup := have[m.ID]; !dup {
			have[m.ID] = struct{}{} // also dedupes repeats inside older (first wins)
			out = append(out, m)
		}
	}
	return append(out, cur...)
}

// AppendNew inserts m at its place in the timeline order (model.Cursor:
// At, then Seq, then ID; the store's paging order), so messages arriving out of order still list like
// a fresh fetch. If m's ID exists, that entry is replaced (and re-placed if
// its time changed); the status only changes when m's advances it (see
// StatusAdvances), because the backend's pending echo of a send, the send's
// own result and receipts can arrive in any order. It returns a new slice
// and never modifies cur.
func AppendNew(cur []model.Message, m model.Message) []model.Message {
	out := make([]model.Message, 0, len(cur)+1)
	for _, x := range cur {
		if x.ID == m.ID {
			m = mergeUpdate(x, m)
			continue
		}
		out = append(out, x)
	}
	key := model.CursorOf(m)
	i := len(out)
	for i > 0 && key.Before(model.CursorOf(out[i-1])) {
		i--
	}
	return slices.Insert(out, i, m)
}

// ReplaceMessage swaps in m (an edited copy from the backend) for the entry
// with its ID, keeping the more advanced status; it reports false (and
// returns cur) when the ID is not in cur. A copy with another time (an own
// message moved to the server's time once its send is acknowledged) is
// re-placed in the timeline order, like AppendNew; a zero time keeps the
// entry's time and place. Times compare at second precision (IsRetime):
// the store keeps whole seconds, so a copy differing only below the second
// keeps the entry's time and place too.
func ReplaceMessage(cur []model.Message, m model.Message) ([]model.Message, bool) {
	for i := range cur {
		if cur[i].ID == m.ID {
			if IsRetime(cur[i].At, m.At) {
				return AppendNew(cur, m), true
			}
			if !m.At.IsZero() {
				m.At = cur[i].At // same second: keep the place
			}
			out := slices.Clone(cur)
			out[i] = mergeUpdate(cur[i], m)
			return out, true
		}
	}
	return cur, false
}

// IsRetime reports whether an update's time at moves a message shown at
// old: at is set and falls in another second (the store keeps whole
// seconds, so sub-second differences are noise).
func IsRetime(old, at time.Time) bool {
	return !at.IsZero() && at.Unix() != old.Unix()
}

// mergeUpdate is the newer copy m of message old: the status only advances
// (StatusAdvances), display fields the backend fills only when paging
// (SenderName; store.Message leaves it empty), Seq (0 in a live echo) and
// a zero At are
// kept from old when m lacks them, and so are old's aux pointers (Quote, Media, Poll, Contact,
// LinkPreview, Reactions) where m's are nil: an update carries no aux data.
// A non-nil aux pointer in m replaces old's (an empty ReactionSet clears
// the reactions). Exception: an edit (m.Edited) replaces LinkPreview with
// m's, nil if none, because the preview belonged to the old text.
//
// A revoke keeps the aux pointers too: bubble parts must check m.Deleted
// (or Kind == KindDeleted) and show nothing of the aux data for it.
func mergeUpdate(old, m model.Message) model.Message {
	if !StatusAdvances(old.Status, m.Status) {
		m.Status = old.Status
	}
	if m.SenderName == "" {
		m.SenderName = old.SenderName
	}
	if m.SenderID == "" {
		m.SenderID = old.SenderID
	}
	if m.Seq == 0 {
		m.Seq = old.Seq
	}
	if m.At.IsZero() {
		m.At = old.At
	}
	m.Quote = keepAux(m.Quote, old.Quote)
	m.Media = keepAux(m.Media, old.Media)
	m.Poll = keepAux(m.Poll, old.Poll)
	m.Event = keepAux(m.Event, old.Event)
	m.Contact = keepAux(m.Contact, old.Contact)
	if !m.Edited {
		// An edit drops the old text's preview and business card (the
		// store deletes an edited message's card).
		m.LinkPreview = keepAux(m.LinkPreview, old.LinkPreview)
		m.Card = keepAux(m.Card, old.Card)
	}
	m.Reactions = keepAux(m.Reactions, old.Reactions)
	return m
}

// keepAux returns cur, or old when cur is nil.
func keepAux[T any](cur, old *T) *T {
	if cur == nil {
		return old
	}
	return cur
}

// MergeMessages merges page into cur in one pass: page entries replace the
// cur entries with their IDs (see mergeUpdate), new ones are added, and the
// result is in timeline order (At, then Seq, then ID: model.Cursor).
// Inputs are not modified.
func MergeMessages(cur, page []model.Message) []model.Message {
	idx := make(map[string]int, len(cur))
	out := slices.Clone(cur)
	for i, m := range out {
		idx[m.ID] = i
	}
	for _, m := range page {
		if i, ok := idx[m.ID]; ok {
			out[i] = mergeUpdate(out[i], m)
			continue
		}
		idx[m.ID] = len(out)
		out = append(out, m)
	}
	// The order of model.Cursor: time, then arrival sequence, then ID.
	slices.SortStableFunc(out, func(a, b model.Message) int {
		return model.CursorOf(a).Compare(model.CursorOf(b))
	})
	return out
}

// MarkDeleted flags the listed messages as revoked ("deleted for everyone")
// and reports whether any was in cur. It returns a new slice when it changes
// anything.
func MarkDeleted(cur []model.Message, ids []string) ([]model.Message, bool) {
	set := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		set[id] = struct{}{}
	}
	var out []model.Message
	for i := range cur {
		if _, ok := set[cur[i].ID]; !ok || cur[i].Deleted {
			continue
		}
		if out == nil {
			out = slices.Clone(cur)
		}
		out[i].Deleted = true
	}
	if out == nil {
		return cur, false
	}
	return out, true
}

// StatusAdvances reports whether a message in status cur should move to next:
// a pending message can fail or become unconfirmed; receipts can settle
// unconfirmed messages. A message the server acknowledged cannot fail.
func StatusAdvances(cur, next model.MessageStatus) bool {
	if next == model.StatusFailed {
		return cur == model.StatusPending
	}
	if next == model.StatusUnconfirmed {
		return cur == model.StatusPending
	}
	if cur == model.StatusUnconfirmed {
		return next >= model.StatusSent && next <= model.StatusPlayed
	}
	return next > cur
}

// UpdateStatus advances the status of the listed messages (see StatusAdvances).
// The input slice is never mutated. The same slice is returned when no message
// actually advances, so callers can skip a model refresh on no-op receipts.
func UpdateStatus(cur []model.Message, ids []string, st model.MessageStatus) []model.Message {
	if len(cur) == 0 || len(ids) == 0 {
		return cur
	}
	set := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		set[id] = struct{}{}
	}
	// Find the first message that would advance before copying anything:
	// receipt bursts often reference messages already at/after the new status.
	first := -1
	for i := range cur {
		if _, ok := set[cur[i].ID]; ok && StatusAdvances(cur[i].Status, st) {
			first = i
			break
		}
	}
	if first < 0 {
		return cur
	}
	out := slices.Clone(cur)
	for i := first; i < len(out); i++ {
		if _, ok := set[out[i].ID]; ok && StatusAdvances(out[i].Status, st) {
			out[i].Status = st
		}
	}
	return out
}
