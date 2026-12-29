package gtkui

import (
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
	"testing"
	"time"
)

func TestPresenceLabel(t *testing.T) {
	now := time.Date(2026, 1, 1, 1, 10, 0, 0, time.FixedZone("local", 19800))
	for _, c := range []struct {
		e    model.Event
		want string
	}{
		{model.Event{Online: true}, "online"},
		{model.Event{}, ""},
		{model.Event{At: time.Unix(0, 0)}, ""},
		{model.Event{At: now.UTC()}, "last seen today at " + view.Clock(now)},
		{model.Event{At: now.Add(-2 * time.Hour)}, "last seen yesterday at " + view.Clock(now.Add(-2*time.Hour))},
		{model.Event{At: now.AddDate(0, 0, -2)}, "last seen " + view.Date(now.AddDate(0, 0, -2)) + " at " + view.Clock(now)},
	} {
		if got := presenceLabel(c.e, now); got != c.want {
			t.Errorf("%q, want %q", got, c.want)
		}
	}
}
