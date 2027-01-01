package fake

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/updater"
)

func TestUpdates(t *testing.T) {
	u := &Updates{Steps: 4}
	m := updater.NewManager(u, "0.1.0", updater.Stable)
	if !m.CanInstall() || m.Started() {
		t.Fatal("a packaged or just updated app")
	}
	m.Check(t.Context())
	if s := m.Snapshot(); s.State != updater.Available || s.Offer != updater.Update {
		t.Fatalf("checked: %+v", s)
	}
	m.Download(t.Context())
	if s := m.Snapshot(); s.State != updater.Ready || s.Total != updateSize {
		t.Fatalf("downloaded: %+v", s)
	}
	if !m.Restart() {
		t.Fatal("no restart")
	}

	m = updater.NewManager(&Updates{Packaged: true}, "0.1.0", updater.Stable)
	m.SetChannel(updater.Nightly)
	m.Check(t.Context())
	if s := m.Snapshot(); s.Offer != updater.Switch || m.CanInstall() {
		t.Fatalf("nightly: %+v", s)
	}

	u = &Updates{Err: errors.New("offline"), Steps: 1}
	if _, err := u.Latest(t.Context(), updater.Stable); err == nil {
		t.Error("no error")
	}
	if _, err := u.Latest(t.Context(), updater.Stable); err != nil {
		t.Errorf("the error stays: %v", err)
	}
	u.Step = time.Hour
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := u.Download(ctx, updater.Release{}, func(int64, int64) {}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}
