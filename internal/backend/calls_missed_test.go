package backend

import (
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/voip"
)

// Calls from the time without a connection are not reported as missed: after a
// night there could be many.
func TestMissedCallIsNews(t *testing.T) {
	b := groupCallBackend(t)
	now := b.serverNow()
	for name, tc := range map[string]struct {
		reason string
		at     time.Time
		want   string
	}{
		"just now":        {voip.EndMissed, now, model.CallEndMissed},
		"no time given":   {voip.EndMissed, time.Time{}, model.CallEndMissed},
		"a moment ago":    {voip.EndMissed, now.Add(-callNoticeMaxAge / 2), model.CallEndMissed},
		"clocks disagree": {voip.EndMissed, now.Add(time.Hour), model.CallEndMissed},
		"while offline":   {voip.EndMissed, now.Add(-callNoticeMaxAge - time.Minute), ""},
		"another reason":  {voip.EndRefused, now.Add(-time.Hour), model.CallEndRefused},
		"none":            {"", now.Add(-time.Hour), ""},
	} {
		c := b.callFrom(voip.Info{ID: "m", Peer: dm, ChatJID: dm, State: model.CallStateEnded, Direction: model.CallIncoming, EndReason: tc.reason, EndedAt: tc.at})
		if c.EndReason != tc.want {
			t.Errorf("%s: %q, want %q", name, c.EndReason, tc.want)
		}
	}
}
