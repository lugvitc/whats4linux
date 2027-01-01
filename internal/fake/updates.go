package fake

import (
	"context"
	"time"

	"github.com/lugvitc/whats4linux/internal/updater"
)

var _ updater.Source = (*Updates)(nil)

// Updates is an update source that never touches the network or the installed
// program: every channel has a newer version, and downloading it takes
// Steps times Step.
type Updates struct {
	Packaged bool // a package manager updates this installation
	Step     time.Duration
	Steps    int
	// Err fails the next action.
	Err error
}

// updateSize is what an update of the AppImage really downloads.
const updateSize = 20 << 20

func (u *Updates) CanInstall() bool { return !u.Packaged }

func (u *Updates) Started() bool { return false }

func (u *Updates) Latest(ctx context.Context, ch updater.Channel) (updater.Release, error) {
	if err := u.wait(ctx); err != nil {
		return updater.Release{}, err
	}
	rel := updater.Release{
		Channel: ch, Version: "9.9.9", Published: time.Date(2099, 1, 2, 0, 0, 0, 0, time.UTC),
		Page: "https://github.com/lugvitc/whats4linux/releases",
	}
	if ch == updater.Nightly {
		rel.Version = "2099.01.02.1"
	}
	return rel, nil
}

func (u *Updates) Download(ctx context.Context, _ updater.Release, progress func(done, total int64)) (string, error) {
	for i := range u.Steps {
		progress(int64(i)*updateSize/int64(u.Steps), updateSize)
		if err := u.wait(ctx); err != nil {
			return "", err
		}
	}
	return "fake", nil
}

func (u *Updates) Restart(string) error { return u.failure() }

func (u *Updates) wait(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(u.Step):
	}
	return u.failure()
}

func (u *Updates) failure() error {
	err := u.Err
	u.Err = nil
	return err
}
