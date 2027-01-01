package updater

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// stub is a Source whose answers the test sets.
type stub struct {
	packaged   bool
	version    string
	err        error
	restartErr error
	asked      atomic.Int32
	gate       chan struct{} // if set, every action waits for it
	restarted  string
}

func (s *stub) CanInstall() bool { return !s.packaged }
func (s *stub) Started() bool    { return true }

func (s *stub) wait(ctx context.Context) error {
	if s.gate != nil {
		select {
		case <-s.gate:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return s.err
}

func (s *stub) Latest(ctx context.Context, ch Channel) (Release, error) {
	s.asked.Add(1)
	return Release{Channel: ch, Version: s.version}, s.wait(ctx)
}

func (s *stub) Download(ctx context.Context, rel Release, progress func(done, total int64)) (string, error) {
	progress(0, 1000)
	progress(1, 1000) // too little to show
	progress(500, 1000)
	progress(100, 2000) // started over with the whole file
	if err := s.wait(ctx); err != nil {
		return "", err
	}
	progress(2000, 2000)
	return "file of " + rel.Version, nil
}

func (s *stub) Restart(file string) error {
	s.restarted = file
	return s.restartErr
}

func TestUpdateFromCheckToRestart(t *testing.T) {
	src := &stub{version: "0.2.0"}
	m := NewManager(src, "0.1.0", Stable)
	if s := m.Snapshot(); s.State != Idle || s.Channel != Stable || m.Build() != Stable || !m.CanInstall() || !m.Started() {
		t.Fatalf("start: %+v", s)
	}
	m.Download(t.Context()) // nothing found yet
	if m.Restart() || m.Snapshot().State != Idle {
		t.Fatal("acted without a release")
	}
	var seen []int64
	stop := m.Subscribe(func() {
		if s := m.Snapshot(); s.State == Downloading {
			seen = append(seen, s.Done)
		}
	})
	if !m.Check(t.Context()) {
		t.Fatal("no check")
	}
	if s := m.Snapshot(); s.State != Available || s.Offer != Update || s.Release.Version != "0.2.0" {
		t.Fatalf("checked: %+v", s)
	}
	m.Download(t.Context())
	if s := m.Snapshot(); s.State != Ready || s.Total != 2000 {
		t.Fatalf("downloaded: %+v", s)
	}
	if want := []int64{0, 500, 100, 2000}; !slices.Equal(seen, want) {
		t.Errorf("progress %v, want %v", seen, want)
	}
	stop()
	n := len(seen)
	if m.Check(t.Context()) || m.Snapshot().State != Ready {
		t.Error("a check threw the download away")
	}
	src.restartErr = errors.New("read-only")
	if m.Restart() {
		t.Error("restart without an update")
	}
	if s := m.Snapshot(); s.State != Ready || s.Failed != RestartStep || s.Err == nil {
		t.Errorf("failed restart: %+v", s)
	}
	src.restartErr = nil
	if !m.Restart() || src.restarted != "file of 0.2.0" || m.Snapshot().State != Restarting {
		t.Errorf("restart: %q %+v", src.restarted, m.Snapshot())
	}
	m.SetChannel(Nightly)
	if m.Restart() || m.Check(t.Context()) || m.Snapshot().Channel != Stable {
		t.Error("something else started while restarting")
	}
	if len(seen) != n {
		t.Error("told after the subscription ended")
	}
}

func TestUpToDateAndErrors(t *testing.T) {
	src := &stub{version: "0.1.0"}
	m := NewManager(src, "0.1.0", Stable)
	m.Check(t.Context())
	if s := m.Snapshot(); s.State != Current || s.Offer != NoOffer {
		t.Fatalf("same version: %+v", s)
	}
	src.err = errors.New("offline")
	m.Check(t.Context())
	if s := m.Snapshot(); s.State != Idle || s.Failed != CheckStep || s.Err != src.err {
		t.Fatalf("failed check: %+v", s)
	}
	src.version, src.err = "0.2.0", nil
	m.Check(t.Context())
	src.err = errors.New("offline")
	m.Download(t.Context())
	if s := m.Snapshot(); s.State != Available || s.Failed != DownloadStep || s.Release.Version != "0.2.0" {
		t.Fatalf("failed download: %+v", s)
	}
	src.err = nil
	m.Download(t.Context())
	if s := m.Snapshot(); s.State != Ready || s.Failed != NoStep || s.Err != nil {
		t.Fatalf("second try: %+v", s)
	}
}

func TestPackagedBuildNeverDownloads(t *testing.T) {
	m := NewManager(&stub{version: "0.2.0", packaged: true}, "0.1.0", Stable)
	m.Check(t.Context())
	m.Download(t.Context())
	if s := m.Snapshot(); s.State != Available || m.Restart() {
		t.Fatalf("%+v", s)
	}
}

func TestCancelAndSwitch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := &stub{version: "0.2.0"}
		m := NewManager(src, "0.1.0", Stable)
		m.Cancel()
		m.Check(t.Context())
		src.gate = make(chan struct{})
		go m.Download(t.Context())
		synctest.Wait()
		if m.Snapshot().State != Downloading || m.Check(t.Context()) {
			t.Fatal("not downloading, or a check ran beside it")
		}
		m.Cancel()
		synctest.Wait()
		if s := m.Snapshot(); s.State != Available || s.Failed != NoStep {
			t.Fatalf("cancelled: %+v", s)
		}

		// The answer for the old channel arrives after the switch.
		go m.Check(t.Context())
		synctest.Wait()
		m.SetChannel(Nightly)
		m.SetChannel(Nightly)
		synctest.Wait()
		if s := m.Snapshot(); s.State != Idle || s.Channel != Nightly || s.Release.Version != "" || s.Failed != NoStep {
			t.Fatalf("switched: %+v", s)
		}
		close(src.gate)
		src.version = "2027.01.01.1"
		m.Check(t.Context())
		if s := m.Snapshot(); s.Offer != Switch || s.Release.Channel != Nightly {
			t.Fatalf("other channel: %+v", s)
		}
	})
}

func TestDailyCheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := &stub{version: "0.2.0"}
		m := NewManager(src, "0.1.0", Stable)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		on, last, found := true, time.Time{}, 0
		go m.Run(ctx, Schedule{
			Enabled: func() bool { return on },
			Last:    func() time.Time { return last },
			Checked: func(at time.Time) { last = at },
			Found:   func(Snapshot) { found++ },
		})
		after := func(d time.Duration, asked int32, toasts int, what string) {
			t.Helper()
			time.Sleep(d)
			synctest.Wait()
			if src.asked.Load() != asked || found != toasts {
				t.Fatalf("%s: asked %d times (want %d), told %d times (want %d)", what, src.asked.Load(), asked, found, toasts)
			}
		}
		after(time.Second, 0, 0, "just started")
		after(time.Minute, 1, 1, "first check")
		after(22*time.Hour, 1, 1, "same day")
		after(3*time.Hour, 2, 2, "next day, still open")
		on = false
		after(72*time.Hour, 2, 2, "switched off")
		on, src.err = true, errors.New("offline")
		after(time.Hour+time.Minute, 3, 2, "offline")
		src.err = nil
		after(time.Hour, 4, 3, "online an hour later")
		src.version = "0.1.0"
		after(25*time.Hour, 5, 3, "up to date")
		last = time.Now().Add(1000 * time.Hour) // the clock was wrong
		after(time.Hour, 6, 3, "last check in the future")
		src.version = "0.2.0"
		m.Check(ctx)
		m.Download(ctx) // ready: nothing to look for
		after(72*time.Hour, 7, 3, "update waits for the restart")
		cancel()
		after(72*time.Hour, 7, 3, "app closed")
	})
}
