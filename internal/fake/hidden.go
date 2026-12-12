package fake

import "github.com/lugvitc/whats4linux/internal/model"

// hidden mirrors store.Hidden (the fake does not import the store): a
// message of a type that could not be converted, stored without payload,
// is never shown. Revoked ones show as deleted.
func hidden(m model.Message) bool {
	return m.Kind == model.KindUnsupported && !m.Deleted
}

// visibleOnly drops the hidden messages of msgs (in place, order kept).
func visibleOnly(msgs []model.Message) []model.Message {
	out := msgs[:0]
	for _, m := range msgs {
		if !hidden(m) {
			out = append(out, m)
		}
	}
	return out
}
