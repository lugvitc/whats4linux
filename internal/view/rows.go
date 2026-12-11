package view

import (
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
	FirstInGroup, LastInGroup bool
}

func sameGroup(a, b model.Message) bool {
	return a.FromMe == b.FromMe && a.SenderID == b.SenderID && SameDay(a.At, b.At)
}

// BuildRows inserts a separator before the first message of each local day;
// a group is consecutive messages with equal FromMe and SenderID on the same day.
func BuildRows(msgs []model.Message, now time.Time) []Row {
	if len(msgs) == 0 {
		return nil
	}
	rows := make([]Row, 0, len(msgs)+4)
	for i := range msgs {
		m := msgs[i] // copy: rows must not alias the caller's slice
		if i == 0 || !SameDay(msgs[i-1].At, m.At) {
			rows = append(rows, Row{
				Kind:  RowSeparator,
				Key:   "d_" + m.At.Format("2006-01-02"),
				Label: DaySeparatorLabel(m.At, now),
			})
		}
		rows = append(rows, Row{
			Kind:         RowMessage,
			Key:          "m_" + m.ID,
			Msg:          &m,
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

// AppendNew appends m unless its ID exists, in which case it replaces that
// entry in the returned copy; the status only changes when m's advances it
// (see StatusAdvances), because the backend's pending echo of a send, the
// send's own result and receipts can arrive in any order.
func AppendNew(cur []model.Message, m model.Message) []model.Message {
	out := make([]model.Message, len(cur), len(cur)+1)
	copy(out, cur)
	for i := range out {
		if out[i].ID == m.ID {
			if !StatusAdvances(out[i].Status, m.Status) {
				m.Status = out[i].Status
			}
			out[i] = m
			return out
		}
	}
	return append(out, m)
}

// StatusAdvances reports whether a message in status cur should move to next:
// statuses only move forward, and StatusFailed (terminal) only replaces
// StatusPending — a message the server acknowledged cannot fail afterwards.
func StatusAdvances(cur, next model.MessageStatus) bool {
	if next == model.StatusFailed {
		return cur == model.StatusPending
	}
	return next > cur
}

// UpdateStatus advances the status of the listed messages (see StatusAdvances).
func UpdateStatus(cur []model.Message, ids []string, st model.MessageStatus) []model.Message {
	set := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		set[id] = struct{}{}
	}
	out := make([]model.Message, len(cur))
	copy(out, cur)
	for i := range out {
		if _, ok := set[out[i].ID]; ok && StatusAdvances(out[i].Status, st) {
			out[i].Status = st
		}
	}
	return out
}
