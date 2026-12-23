package notify

import (
	"bytes"
	"errors"
	"log"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeDriver records what the worker asks of the system.
type fakeDriver struct {
	mu        sync.Mutex
	ops       []string // "push <title>" and "clear"
	activated func(args, reply string)
	fail      func(op string) error // may panic; nil = everything works
}

func (d *fakeDriver) op(s string) error {
	if d.fail != nil {
		if err := d.fail(s); err != nil {
			return err
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.ops = append(d.ops, s)
	return nil
}

func (d *fakeDriver) push(xml string) error {
	_, s, _ := strings.Cut(xml, "<text>")
	title, _, _ := strings.Cut(s, "</text>")
	return d.op("push " + title)
}

func (d *fakeDriver) clear() error { return d.op("clear") }

func (d *fakeDriver) log() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.ops)
}

// newTestToaster is a toaster on a fakeDriver; sync waits for the worker to
// finish what was queued.
func newTestToaster(t *testing.T, fail func(op string) error) (tr *toaster, d *fakeDriver, sync func()) {
	t.Helper()
	d = &fakeDriver{fail: fail}
	tr = newToaster(func(activated func(args, reply string)) driver {
		d.activated = activated
		return d
	})
	t.Cleanup(tr.Close)
	return tr, d, func() {
		t.Helper()
		done := make(chan struct{})
		tr.do(func(driver) { close(done) })
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("the worker does not answer")
		}
	}
}

func note(id string) Options { return Options{ID: id, Title: id, ChatID: id} }

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(prev) })
	return &buf
}

func TestToasterShowsInOrderAndClearsWhenNoneIsCurrent(t *testing.T) {
	tr, d, sync := newTestToaster(t, nil)
	for _, id := range []string{"a", "b", "a"} {
		tr.Show(note(id))
	}
	tr.Withdraw("unknown")
	tr.Withdraw("a") // b is still current: nothing can be taken back yet
	sync()
	if want := []string{"push a", "push b", "push a"}; !slices.Equal(d.log(), want) {
		t.Fatalf("ops %q, want %q", d.log(), want)
	}
	tr.Withdraw("b")
	tr.Withdraw("b")
	sync()
	if want := []string{"push a", "push b", "push a", "clear"}; !slices.Equal(d.log(), want) {
		t.Fatalf("ops %q, want %q", d.log(), want)
	}
}

func TestToasterFailures(t *testing.T) {
	buf := captureLog(t)
	tr, d, sync := newTestToaster(t, func(op string) error {
		switch op {
		case "push refused":
			return errors.New("access denied")
		case "push panics":
			panic(errors.New("no such interface"))
		case "clear":
			return errors.New("clear refused")
		}
		return nil
	})
	tr.Show(note("refused"))
	tr.Show(note("panics"))
	tr.Withdraw("refused") // never shown: nothing to clear
	tr.Withdraw("panics")
	sync()
	if got := buf.String(); strings.Contains(got, "clear refused") || !strings.Contains(got, "access denied") {
		t.Fatalf("log %q", got)
	}
	tr.Show(note("ok")) // the worker goes on
	tr.Withdraw("ok")
	sync()
	if want := []string{"push ok"}; !slices.Equal(d.log(), want) {
		t.Fatalf("ops %q, want %q", d.log(), want)
	}
	if !strings.Contains(buf.String(), "clear refused") {
		t.Fatalf("log %q", buf.String())
	}
}

func TestToasterActivation(t *testing.T) {
	tr, d, sync := newTestToaster(t, nil)
	tr.Show(note("a"))
	sync()
	d.activated("action=open&chat=c", "") // no handler yet
	var got []Action
	tr.SetHandler(func(a Action) { got = append(got, a) })
	d.activated("action=reply&chat=c&session=s", "hi")
	d.activated("action=reply&chat=c", " ") // nothing typed
	d.activated("someone else's toast", "")
	if want := []Action{{Kind: Reply, Session: "s", ChatID: "c", Text: "hi"}}; !slices.Equal(got, want) {
		t.Fatalf("got %+v", got)
	}
	tr.Close()
	d.activated("action=open&chat=c", "")
	if len(got) != 1 {
		t.Fatal("activation after Close")
	}
}

// Activations come from a system thread while the UI replaces the handler
// (meaningful with -race).
func TestToasterHandlerRace(t *testing.T) {
	tr, d, waitIdle := newTestToaster(t, nil)
	tr.Show(note("a"))
	waitIdle()
	var wg sync.WaitGroup
	wg.Go(func() {
		for range 500 {
			d.activated("action=open&chat=c", "")
		}
	})
	for range 500 {
		tr.SetHandler(func(Action) {})
		tr.SetHandler(nil)
	}
	wg.Wait()
}

func TestToasterClose(t *testing.T) {
	t.Run("takes everything back", func(t *testing.T) {
		tr, d, sync := newTestToaster(t, nil)
		tr.Show(note("a"))
		sync()
		tr.Close()
		tr.Close()
		tr.Show(note("late"))
		tr.Withdraw("a")
		if want := []string{"push a", "clear"}; !slices.Equal(d.log(), want) {
			t.Fatalf("ops %q, want %q", d.log(), want)
		}
	})
	t.Run("nothing shown", func(t *testing.T) {
		tr := newToaster(func(func(args, reply string)) driver {
			t.Error("Close opened the driver")
			return &fakeDriver{}
		})
		tr.Close()
		tr.Show(note("late"))
	})
	t.Run("everything withdrawn", func(t *testing.T) {
		tr, d, _ := newTestToaster(t, nil)
		tr.Show(note("a"))
		tr.Withdraw("a")
		for len(d.log()) < 2 {
			time.Sleep(time.Millisecond)
		}
		tr.Close()
		if want := []string{"push a", "clear"}; !slices.Equal(d.log(), want) {
			t.Fatalf("ops %q, want %q", d.log(), want)
		}
	})
	t.Run("a stuck system does not hold the app", func(t *testing.T) {
		entered, release := make(chan struct{}), make(chan struct{})
		tr, _, _ := newTestToaster(t, func(string) error { close(entered); <-release; return errors.New("gone") })
		tr.Show(note("a"))
		<-entered
		start := time.Now()
		tr.Close()
		if d := time.Since(start); d < closeWait || d > closeWait+2*time.Second {
			t.Fatalf("Close took %v", d)
		}
		close(release)
	})
}

func TestNewWithoutToasts(t *testing.T) {
	if tr := New(); tr != nil {
		tr.Close()
		t.Skip("this platform has toasts")
	}
}
