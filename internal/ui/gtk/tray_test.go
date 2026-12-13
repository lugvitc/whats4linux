package gtkui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// trayBackend is a stubBackend with the windowHost tray hooks.
type trayBackend struct {
	stubBackend
	err     error
	started chan struct{}
	env     []string
}

func (b *trayBackend) SetWindowHandler(func(model.WindowCommand)) {}
func (b *trayBackend) StartTray(env []string) error {
	b.env = env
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

// Pre-existing bug (2026-12-13 review): the tray helper started on a
// goroutine before scrubEnv/scrubInitEnv ran, so it could inherit the
// GSK_RENDERER, GNOTIFICATION_BACKEND and GDK_DISABLE the app set only for
// its own GTK. startTray now hands the helper an explicit environment
// without them; the user's other variables stay.
func TestTrayHelperEnvironment(t *testing.T) {
	t.Setenv("GSK_RENDERER", "cairo")
	t.Setenv("GNOTIFICATION_BACKEND", "freedesktop")
	t.Setenv("GDK_DISABLE", "gl,vulkan")
	t.Setenv("W4L_USER_VAR", "kept")
	b := &trayBackend{started: make(chan struct{})}
	p, drain := queuePoster()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	u := &ui{b: b, ctx: ctx, poster: p, opts: Options{
		TransientEnv: []string{"GSK_RENDERER", "GNOTIFICATION_BACKEND"}, InitEnv: []string{"GDK_DISABLE"}}}
	u.startTray()
	u.opts.TransientEnv = nil // scrubEnv ran meanwhile: the helper's env was fixed before
	<-b.started
	drain()
	for _, kv := range b.env {
		for _, k := range []string{"GSK_RENDERER=", "GNOTIFICATION_BACKEND=", "GDK_DISABLE="} {
			if strings.HasPrefix(kv, k) {
				t.Fatalf("helper inherits %s", kv)
			}
		}
	}
	if !slices.Contains(b.env, "W4L_USER_VAR=kept") {
		t.Fatalf("user variable dropped: %v", b.env)
	}
}

func TestHelperEnv(t *testing.T) {
	env := []string{"A=1", "GSK_RENDERER=gl", "B=2", "NOEQUALS", "GSK_RENDERER_X=y", "GDK_DISABLE="}
	got := helperEnv(env, []string{"GSK_RENDERER", "GDK_DISABLE", ""})
	if want := []string{"A=1", "B=2", "NOEQUALS", "GSK_RENDERER_X=y"}; !slices.Equal(got, want) {
		t.Fatalf("helperEnv %v, want %v", got, want)
	}
	if env[1] != "GSK_RENDERER=gl" {
		t.Fatal("input modified")
	}
	if got := helperEnv(env, nil); !slices.Equal(got, env) {
		t.Fatalf("no keys: %v", got)
	}
	if got := helperEnv(nil, []string{"A"}); got == nil || len(got) != 0 {
		t.Fatalf("empty env must stay explicit (non-nil): %#v", got)
	}
}
