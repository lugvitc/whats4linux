package wake

import (
	"bufio"
	"context"
	"errors"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/godbus/dbus/v5"
)

func TestResumed(t *testing.T) {
	sig := func(name string, body ...any) *dbus.Signal { return &dbus.Signal{Name: name, Body: body} }
	const name = "org.freedesktop.login1.Manager.PrepareForSleep"
	for _, tc := range []struct {
		what string
		sig  *dbus.Signal
		want bool
	}{
		{"waking", sig(name, false), true},
		{"going to sleep", sig(name, true), false},
		{"another signal", sig("org.freedesktop.login1.Manager.PrepareForShutdown", false), false},
		{"no argument", sig(name), false},
		{"wrong type", sig(name, "false"), false},
		{"nil", nil, false},
	} {
		if got := resumed(tc.sig); got != tc.want {
			t.Errorf("%s: %v", tc.what, got)
		}
	}
}

// privateBus starts a message bus of its own; the computer's stays out of
// the test. connect opens connections to it.
func privateBus(t *testing.T) (connect func(...dbus.ConnOption) (*dbus.Conn, error), stop func()) {
	t.Helper()
	bin, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("no dbus-daemon")
	}
	cmd := exec.Command(bin, "--session", "--nofork", "--nopidfile", "--print-address", "--address=unix:tmpdir=/tmp")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Skipf("dbus-daemon does not start: %v", err)
	}
	stopped := false
	stop = func() {
		if !stopped {
			stopped = true
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}
	t.Cleanup(stop)
	addr, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Skipf("dbus-daemon gives no address: %v", err)
	}
	return func(opts ...dbus.ConnOption) (*dbus.Conn, error) {
		return dbus.Connect(strings.TrimSpace(addr), opts...)
	}, stop
}

func TestFollowLogind(t *testing.T) {
	connect, stop := privateBus(t)
	logind, err := connect()
	if err != nil {
		t.Fatal(err)
	}
	defer logind.Close()

	woke := make(chan struct{}, 8)
	follow := func(ctx context.Context) chan error {
		done := make(chan error, 1)
		go func() { done <- followLogind(ctx, connect, func() { woke <- struct{}{} }) }()
		return done
	}
	wait := func(done chan error) error {
		t.Helper()
		select {
		case err := <-done:
			return err
		case <-time.After(5 * time.Second):
			t.Fatal("still following")
			return nil
		}
	}

	// Nobody to ask on this bus.
	if err := wait(follow(context.Background())); !errors.Is(err, errNoLogind) {
		t.Fatalf("without logind: %v", err)
	}

	if _, err := logind.RequestName(logindName, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := follow(ctx)
	emit := func(sleeping bool) {
		t.Helper()
		if err := logind.Emit(logindPath, logindManager+"."+prepareForSleep, sleeping); err != nil {
			t.Fatal(err)
		}
	}
	// Until the first one arrives the follower may still be subscribing.
	for deadline := time.Now().Add(5 * time.Second); len(woke) == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("wake not reported")
		}
		emit(false)
	}
	time.Sleep(50 * time.Millisecond)
	for len(woke) > 0 {
		<-woke
	}
	emit(true)
	time.Sleep(50 * time.Millisecond)
	if len(woke) != 0 {
		t.Fatal("going to sleep taken for waking")
	}
	emit(false)
	select {
	case <-woke:
	case <-time.After(5 * time.Second):
		t.Fatal("second wake not reported")
	}
	// Somebody else on the bus cannot pretend.
	other, err := connect()
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if err := other.Emit(logindPath, logindManager+"."+prepareForSleep, false); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if len(woke) != 0 {
		t.Fatal("a stranger's signal was believed")
	}

	cancel()
	if err := wait(done); !errors.Is(err, context.Canceled) {
		t.Fatalf("after cancel: %v", err)
	}
	// The bus goes away: the caller falls back.
	done = follow(context.Background())
	time.Sleep(100 * time.Millisecond)
	stop()
	if err := wait(done); err == nil {
		t.Fatal("no error after the bus died")
	}
	// And it cannot be reached at all.
	if err := wait(follow(context.Background())); err == nil {
		t.Fatal("connected to a dead bus")
	}
}

func TestFollowClock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var slept atomic.Int64 // timers stand still while asleep, the clock does not
		now := func() time.Time { return time.Now().Add(time.Duration(slept.Load())) }
		var woke atomic.Int64
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			followClock(ctx, now, func() {
				woke.Add(1)
				time.Sleep(time.Minute) // a slow reconnect is not another sleep
			})
		}()
		step := func(what string, sleep time.Duration, want int64) {
			t.Helper()
			synctest.Wait()
			slept.Add(int64(sleep))
			time.Sleep(3 * time.Minute)
			synctest.Wait()
			if n := woke.Load(); n != want {
				t.Fatalf("%s: %d wakes, want %d", what, n, want)
			}
		}
		step("awake", 0, 0)
		step("a second lost", time.Second, 0)
		step("an hour asleep", time.Hour, 1)
		step("the clock set back", -2*time.Hour, 1)
		step("another night", 8*time.Hour, 2)
		cancel()
		<-done
	})
}

// Watch falls back to the clock without logind, and ends with its context.
func TestWatch(t *testing.T) {
	old := systemBus
	defer func() { systemBus = old }()
	asked := make(chan struct{}, 1)
	systemBus = func(...dbus.ConnOption) (*dbus.Conn, error) {
		asked <- struct{}{}
		return nil, errors.New("no bus here")
	}
	for _, ended := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		if ended {
			cancel()
		}
		done := make(chan struct{})
		go func() { defer close(done); Watch(ctx, func() { t.Error("woke") }) }()
		<-asked
		if !ended {
			select {
			case <-done:
				t.Fatal("gave up without logind")
			case <-time.After(50 * time.Millisecond):
			}
		}
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("still watching")
		}
	}
}
