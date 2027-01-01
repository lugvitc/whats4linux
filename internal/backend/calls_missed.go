package backend

import (
	"github.com/lugvitc/whats4linux/internal/voip"
)

// callEndReason is info.EndReason for the user. A call that was missed longer
// ago than callNoticeMaxAge waited at the server until we connected: it is in
// the chat and the call log, but no news any more.
func (b *Backend) callEndReason(info voip.Info) string {
	if info.EndReason == voip.EndMissed && !info.EndedAt.IsZero() && b.serverNow().Sub(info.EndedAt) > callNoticeMaxAge {
		return ""
	}
	return info.EndReason
}
