package gtkui

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// trayBackend is a stubBackend with the windowHost tray hooks.
type trayBackend struct {
	stubBackend
	err     error
	started chan struct{}
}

func (b *trayBackend) SetWindowHandler(func(model.WindowCommand)) {}
func (b *trayBackend) StartTray() error {
	defer close(b.started)
	return b.err
}

func TestTrayRunningAfterStart(t *testing.T) {
	for _, c := range []struct {
		err  error
		want bool
	}{{nil, true}, {errors.New("no helper"), false}} {
		b := &trayBackend{err: c.err, started: make(chan struct{})}
		p, drain := queuePoster()
		ctx, cancel := context.WithCancel(context.Background())
		u := &ui{b: b, ctx: ctx, poster: p}
		u.startTray()
		if u.trayRunning {
			t.Fatal("tray marked running before StartTray returned")
		}
		<-b.started
		deadline := time.Now().Add(5 * time.Second)
		for c.want && !u.trayRunning && time.Now().Before(deadline) {
			drain()
			time.Sleep(time.Millisecond)
		}
		drain()
		if u.trayRunning != c.want {
			t.Fatalf("StartTray err %v: trayRunning = %v", c.err, u.trayRunning)
		}
		cancel()
	}
	// No tray capability: nothing starts.
	u := &ui{b: &stubBackend{}}
	u.startTray()
	if u.trayRunning {
		t.Fatal("running without a tray")
	}
}
