package screencast

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

func forbidReality() {
	getenv = func(string) string { return "" }
	dialBus = func() (*dbus.Conn, error) { return nil, errReal }
	hasPlugin = func(context.Context, string) bool { return false }
}

func set[T any](t *testing.T, seam *T, v T) {
	old := *seam
	*seam = v
	t.Cleanup(func() { *seam = old })
}

// privateBus starts a message bus that knows no services: it can never start
// the real portal.
func privateBus(t *testing.T) (addr string, stop func()) {
	t.Helper()
	bin, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("no dbus-daemon")
	}
	dir := t.TempDir()
	conf := filepath.Join(dir, "bus.conf")
	if err := os.WriteFile(conf, []byte(`<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN" "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig>
  <type>session</type>
  <listen>unix:path=`+filepath.Join(dir, "bus")+`</listen>
  <policy context="default">
    <allow send_destination="*" eavesdrop="true"/><allow eavesdrop="true"/><allow own="*"/>
  </policy>
</busconfig>`), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "--config-file="+conf, "--nofork", "--nopidfile", "--print-address")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Skipf("dbus-daemon does not start: %v", err)
	}
	stop = sync.OnceFunc(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	t.Cleanup(stop)
	addr, err = bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Skipf("dbus-daemon gives no address: %v", err)
	}
	return strings.TrimSpace(addr), stop
}

// fakePortal is the desktop portal on a private bus. By default the user picks
// a screen of 1920×1080 at once.
type fakePortal struct {
	t    *testing.T
	conn *dbus.Conn
	stop func() // the bus

	mu    sync.Mutex
	calls []string // what was asked, and closed
	opts  map[string]map[string]dbus.Variant
	props map[string]any

	// on answers a method instead of the fake: it gets the caller's part of
	// the paths, and the path to answer at.
	on map[string]func(me string, request dbus.ObjectPath)

	methods map[string]any
	null    dbus.UnixFD // an open file to hand out, with nothing in it
}

func newFakePortal(t *testing.T) *fakePortal {
	addr, stop := privateBus(t)
	f := &fakePortal{t: t, stop: stop, opts: map[string]map[string]dbus.Variant{}, on: map[string]func(string, dbus.ObjectPath){},
		props: map[string]any{"AvailableSourceTypes": uint32(7), "AvailableCursorModes": uint32(7), "version": uint32(5)}}
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	f.null = dbus.UnixFD(null.Fd())
	f.conn = f.connect(addr) // closed before the file
	t.Cleanup(func() { _ = f.conn.Close(); _ = null.Close() })
	f.methods = map[string]any{
		"CreateSession": f.createSession, "SelectSources": f.selectSources, "Start": f.start,
		"OpenPipeWireRemote": func(session dbus.ObjectPath, _ map[string]dbus.Variant) (dbus.UnixFD, *dbus.Error) {
			f.note("remote of " + string(session))
			return f.null, nil
		},
	}
	f.serve()
	set(t, &getenv, func(name string) string {
		if name == "DBUS_SESSION_BUS_ADDRESS" {
			return addr
		}
		return ""
	})
	set(t, &dialBus, dialSessionBus)
	set(t, &hasPlugin, func(_ context.Context, name string) bool { return name == "pipewiresrc" })
	return f
}

func (f *fakePortal) connect(addr string) *dbus.Conn {
	conn, err := dbus.Connect(addr)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// replace has another function answer a method.
func (f *fakePortal) replace(method string, fn any) {
	f.methods[method] = fn
	if err := f.conn.ExportMethodTable(f.methods, portalPath, portalCast); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fakePortal) serve() {
	conn, path := f.conn, dbus.ObjectPath(portalPath)
	for _, err := range []error{
		conn.ExportMethodTable(f.methods, path, portalCast),
		conn.ExportMethodTable(map[string]any{"Get": f.get}, path, busName+".Properties"),
		conn.ExportSubtreeMethodTable(map[string]any{"Close": f.closed("session")}, path+"/session", portalSession),
		conn.ExportSubtreeMethodTable(map[string]any{"Close": f.closed("request")}, path+"/request", portalRequest),
	} {
		if err != nil {
			f.t.Fatal(err)
		}
	}
	if r, err := conn.RequestName(portalBus, dbus.NameFlagDoNotQueue); err != nil || r != dbus.RequestNameReplyPrimaryOwner {
		f.t.Fatal(r, err)
	}
}

// script has fn answer method.
func (f *fakePortal) script(method string, fn func(me string, request dbus.ObjectPath)) {
	f.mu.Lock()
	f.on[method] = fn
	f.mu.Unlock()
}

func (f *fakePortal) offer(props map[string]any) {
	f.mu.Lock()
	f.props = props
	f.mu.Unlock()
}

func (f *fakePortal) note(call string) {
	f.mu.Lock()
	f.calls = append(f.calls, call)
	f.mu.Unlock()
}

func (f *fakePortal) noted(call string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c == call {
			n++
		}
	}
	return n
}

func (f *fakePortal) wait(call string) {
	f.t.Helper()
	for end := time.Now().Add(5 * time.Second); f.noted(call) == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			f.t.Fatalf("no %s in %v", call, f.calls)
		}
	}
}

func (f *fakePortal) closed(what string) func() *dbus.Error {
	return func() *dbus.Error { f.note("close " + what); return nil }
}

func (f *fakePortal) get(iface, name string) (dbus.Variant, *dbus.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.props[name]
	if iface != portalCast || !ok {
		return dbus.Variant{}, dbus.NewError(busName+".Error.InvalidArgs", nil)
	}
	return dbus.MakeVariant(v), nil
}

// answer sends a Response.
func (f *fakePortal) answer(path dbus.ObjectPath, body ...any) {
	if err := f.conn.Emit(path, portalRequest+".Response", body...); err != nil {
		f.t.Error(err)
	}
}

func (f *fakePortal) sessionPath(me string) dbus.ObjectPath {
	return dbus.ObjectPath(portalPath + "/session/" + me + "/share")
}

func (f *fakePortal) end(me string) {
	if err := f.conn.Emit(f.sessionPath(me), portalSession+".Closed", map[string]dbus.Variant{}); err != nil {
		f.t.Error(err)
	}
}

func (f *fakePortal) handle(method string, sender dbus.Sender, options map[string]dbus.Variant, results map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	me := strings.ReplaceAll(strings.TrimPrefix(string(sender), ":"), ".", "_")
	token, _ := options["handle_token"].Value().(string)
	path := dbus.ObjectPath(portalPath + "/request/" + me + "/" + token)
	f.mu.Lock()
	f.opts[method] = options
	on := f.on[method]
	f.mu.Unlock()
	f.note(method)
	if on != nil {
		on(me, path)
	} else {
		f.answer(path, uint32(0), results)
	}
	return path, nil
}

func (f *fakePortal) createSession(sender dbus.Sender, options map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	me := strings.ReplaceAll(strings.TrimPrefix(string(sender), ":"), ".", "_")
	return f.handle("CreateSession", sender, options, map[string]dbus.Variant{"session_handle": dbus.MakeVariant(string(f.sessionPath(me)))})
}

func (f *fakePortal) selectSources(sender dbus.Sender, _ dbus.ObjectPath, options map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	return f.handle("SelectSources", sender, options, map[string]dbus.Variant{})
}

type fakeStream struct {
	Node  uint32
	About map[string]dbus.Variant
}

type fakeSize struct{ W, H int32 }

func fakeStreams(node uint32, w, h int32) map[string]dbus.Variant {
	return map[string]dbus.Variant{"streams": dbus.MakeVariant([]fakeStream{{node, map[string]dbus.Variant{
		"size": dbus.MakeVariant(fakeSize{w, h}), "source_type": dbus.MakeVariant(uint32(1)),
	}}})}
}

func (f *fakePortal) start(sender dbus.Sender, _ dbus.ObjectPath, _ string, options map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	return f.handle("Start", sender, options, fakeStreams(42, 1920, 1080))
}

func (f *fakePortal) option(method, name string) any {
	f.mu.Lock()
	defer f.mu.Unlock()
	if v, ok := f.opts[method][name]; ok {
		return v.Value()
	}
	return nil
}

// openFiles counts our open files.
func openFiles(t *testing.T) int {
	t.Helper()
	list, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Skip(err)
	}
	return len(list)
}

func children(t *testing.T) (names []string) {
	t.Helper()
	all, _ := filepath.Glob("/proc/[0-9]*/stat")
	for _, p := range all {
		b, _ := os.ReadFile(p)
		if i := strings.LastIndex(string(b), ")"); i > 0 {
			var state string
			var parent int
			if _, err := fmt.Sscan(string(b[i+1:]), &state, &parent); err == nil && parent == os.Getpid() {
				names = append(names, string(b[:i+1])+state)
			}
		}
	}
	return names
}

func TestChoose(t *testing.T) {
	enc := needEncoder(t)
	f := newFakePortal(t)
	before := openFiles(t)
	s, err := Choose(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		method, option string
		want           any
	}{
		{"SelectSources", "types", uint32(3)}, // a screen or a window
		{"SelectSources", "multiple", false},
		{"SelectSources", "persist_mode", uint32(0)},
		{"SelectSources", "cursor_mode", uint32(2)},
		{"Start", "restore_token", nil},
	} {
		if got := f.option(tc.method, tc.option); got != tc.want {
			t.Errorf("%s: %s is %v, want %v", tc.method, tc.option, got, tc.want)
		}
	}
	select {
	case <-s.Ended():
		t.Error("ended at once")
	default:
	}

	// What it films: here a test picture takes the place of PipeWire's node.
	var node uint32
	set(t, &pipeSource, func(n uint32) []string { node = n; return []string{"videotestsrc", "is-live=true"} })
	if _, err := exec.LookPath("gst-launch-1.0"); err == nil {
		c, err := s.Open(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		us := units(t, c, 3)
		if err := c.Close(); err != nil {
			t.Error(err)
		}
		if node != 42 {
			t.Errorf("films node %d", node)
		}
		checkStream(t, us, "1280", "720")
	}
	s.Close()
	s.Close()
	<-s.Ended()
	f.wait("close session")
	if left := children(t); len(left) != 1 { // the bus
		t.Errorf("left running: %v", left)
	}
	if after := openFiles(t); after > before {
		t.Errorf("%d open files, %d before", after, before)
	}
	_ = enc
}

func TestChooseWithAnOldPortal(t *testing.T) {
	needEncoder(t)
	f := newFakePortal(t)
	f.offer(map[string]any{"AvailableSourceTypes": uint32(1)})
	f.script("Start", func(_ string, at dbus.ObjectPath) {
		f.answer(at, uint32(0), map[string]dbus.Variant{"streams": dbus.MakeVariant([]fakeStream{{7, map[string]dbus.Variant{}}})})
	})
	s, err := Choose(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if types, cursor := f.option("SelectSources", "types"), f.option("SelectSources", "cursor_mode"); types != uint32(1) || cursor != nil {
		t.Errorf("types %v, cursor %v", types, cursor)
	}
}

// Whatever goes wrong while the user is asked, nothing is left of it.
func TestChooseFails(t *testing.T) {
	needEncoder(t)
	give := func(code uint32, results map[string]dbus.Variant) func(*fakePortal) func(string, dbus.ObjectPath) {
		return func(f *fakePortal) func(string, dbus.ObjectPath) {
			return func(_ string, at dbus.ObjectPath) { f.answer(at, code, results) }
		}
	}
	say := func(body ...any) func(*fakePortal) func(string, dbus.ObjectPath) {
		return func(f *fakePortal) func(string, dbus.ObjectPath) {
			return func(_ string, at dbus.ObjectPath) { f.answer(at, body...) }
		}
	}
	none := map[string]dbus.Variant{}
	for name, tc := range map[string]struct {
		method string
		on     func(*fakePortal) func(string, dbus.ObjectPath)
		want   error
		opened bool // there was a session, so it has to be closed
	}{
		"declined":                  {"Start", give(1, none), ErrDeclined, true},
		"declined when picking":     {"SelectSources", give(1, none), ErrDeclined, true},
		"broken off":                {"Start", give(2, none), errPortal, true},
		"no session":                {"CreateSession", give(0, none), errPortal, false},
		"session of a strange kind": {"CreateSession", give(0, map[string]dbus.Variant{"session_handle": dbus.MakeVariant(uint32(4))}), errPortal, false},
		"session with a bad path":   {"CreateSession", give(0, map[string]dbus.Variant{"session_handle": dbus.MakeVariant("no path")}), errPortal, false},
		"no session wanted":         {"CreateSession", give(1, none), ErrDeclined, false},
		"no streams":                {"Start", give(0, none), errPortal, true},
		"empty streams":             {"Start", give(0, map[string]dbus.Variant{"streams": dbus.MakeVariant([]fakeStream{})}), errPortal, true},
		"streams of a strange kind": {"Start", give(0, map[string]dbus.Variant{"streams": dbus.MakeVariant("42")}), errPortal, true},
		"answer without anything":   {"Start", say(), errPortal, true},
		"answer without results":    {"Start", say(uint32(0)), errPortal, true},
		"answer of a strange kind":  {"Start", say("yes", none), errPortal, true},
		"results of a strange kind": {"Start", say(uint32(0), []string{"streams"}), errPortal, true},
		"closed during Start": {"Start", func(f *fakePortal) func(string, dbus.ObjectPath) {
			return func(me string, _ dbus.ObjectPath) { f.end(me) }
		}, ErrEnded, true},
		"declined, then closed": {"Start", func(f *fakePortal) func(string, dbus.ObjectPath) {
			return func(me string, at dbus.ObjectPath) { f.answer(at, uint32(1), none); f.end(me) }
		}, ErrDeclined, true},
		"the portal goes away": {"Start", func(f *fakePortal) func(string, dbus.ObjectPath) {
			return func(string, dbus.ObjectPath) { _, _ = f.conn.ReleaseName(portalBus) }
		}, ErrEnded, true},
		"the bus goes away": {"Start", func(f *fakePortal) func(string, dbus.ObjectPath) { return func(string, dbus.ObjectPath) { f.stop() } }, nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakePortal(t)
			f.script(tc.method, tc.on(f))
			before := openFiles(t)
			s, err := Choose(context.Background(), false)
			if s != nil || err == nil || tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("%v, %v, want %v", s, err, tc.want)
			}
			if tc.opened {
				f.wait("close session")
			}
			if after := openFiles(t); after > before {
				t.Errorf("%d open files, %d before", after, before)
			}
		})
	}
}

func TestChooseCalledOff(t *testing.T) {
	needEncoder(t)
	wait := func(string, dbus.ObjectPath) {}
	for _, method := range []string{"CreateSession", "SelectSources", "Start"} {
		t.Run(method, func(t *testing.T) {
			f := newFakePortal(t)
			f.script(method, wait)
			ctx, cancel := context.WithCancelCause(context.Background())
			go func() { f.wait(method); cancel(errors.New("the call is over")) }()
			if _, err := Choose(ctx, false); err == nil || err.Error() != "the call is over" {
				t.Fatal(err)
			}
			f.wait("close request") // the dialog goes away
		})
	}
	t.Run("nobody answers", func(t *testing.T) {
		f := newFakePortal(t)
		f.script("Start", wait)
		set(t, &chooseTimeout, 200*time.Millisecond)
		if _, err := Choose(context.Background(), false); err != ErrDeclined {
			t.Fatal(err)
		}
		f.wait("close request")
		f.wait("close session")
	})
	t.Run("the portal hangs", func(t *testing.T) {
		f := newFakePortal(t)
		set(t, &replyTimeout, 200*time.Millisecond)
		hold := make(chan struct{})
		defer close(hold)
		f.script("Start", func(string, dbus.ObjectPath) { <-hold })
		if _, err := Choose(context.Background(), false); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
	})
	t.Run("before it began", func(t *testing.T) {
		newFakePortal(t)
		ctx, cancel := context.WithCancelCause(context.Background())
		cancel(ErrEnded)
		if _, err := Choose(ctx, false); err != ErrEnded {
			t.Fatal(err)
		}
	})
}

func TestChooseHandleElsewhere(t *testing.T) {
	needEncoder(t)
	f := newFakePortal(t)
	f.replace("Start", func(dbus.ObjectPath, string, map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
		return "/somewhere/else", nil
	})
	if _, err := Choose(context.Background(), false); !errors.Is(err, errPortal) {
		t.Fatal(err)
	}
	f.replace("Start", func(dbus.ObjectPath, string, map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
		return "", dbus.NewError("org.freedesktop.portal.Error.NotAllowed", nil)
	})
	if _, err := Choose(context.Background(), false); err == nil || !strings.Contains(err.Error(), "NotAllowed") {
		t.Fatal(err)
	}
}

func TestPipeWireRemote(t *testing.T) {
	needEncoder(t)
	type options = map[string]dbus.Variant
	for name, tc := range map[string]struct {
		give func(*fakePortal) any
		ok   bool
	}{
		"refused": {func(*fakePortal) any {
			return func(dbus.ObjectPath, options) (dbus.UnixFD, *dbus.Error) { return 0, dbus.NewError("x.y.No", nil) }
		}, false},
		"no file": {func(*fakePortal) any {
			return func(dbus.ObjectPath, options) (string, *dbus.Error) { return "3", nil }
		}, false},
		"nothing": {func(*fakePortal) any {
			return func(dbus.ObjectPath, options) *dbus.Error { return nil }
		}, false},
		"two": {func(f *fakePortal) any {
			return func(dbus.ObjectPath, options) (dbus.UnixFD, dbus.UnixFD, *dbus.Error) { return f.null, f.null, nil }
		}, true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakePortal(t)
			f.replace("OpenPipeWireRemote", tc.give(f))
			before := openFiles(t)
			s, err := Choose(context.Background(), false)
			if (err == nil) != tc.ok {
				t.Fatal(err)
			}
			if err != nil && !errors.Is(err, errPortal) {
				t.Error(err)
			}
			if s != nil {
				s.Close()
			}
			f.wait("close session")
			if after := openFiles(t); after > before {
				t.Errorf("%d open files, %d before", after, before)
			}
		})
	}
}

// The user stops it in the system's controls, or the portal crashes.
func TestShareEndedByTheSystem(t *testing.T) {
	needEncoder(t)
	for name, end := range map[string]func(f *fakePortal, me string){
		"session closed":  func(f *fakePortal, me string) { f.end(me) },
		"portal gone":     func(f *fakePortal, _ string) { _, _ = f.conn.ReleaseName(portalBus) },
		"bus gone":        func(f *fakePortal, _ string) { f.stop() },
		"portal restarts": func(f *fakePortal, _ string) { _ = f.conn.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakePortal(t)
			me := make(chan string, 1)
			f.script("Start", func(who string, at dbus.ObjectPath) {
				me <- who
				f.answer(at, uint32(0), fakeStreams(1, 800, 600))
			})
			s, err := Choose(context.Background(), false)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			end(f, <-me)
			select {
			case <-s.Ended():
			case <-time.After(5 * time.Second):
				t.Fatal("goes on")
			}
		})
	}
}

// Other programs on the bus can send us signals too.
func TestOthersCannotAnswer(t *testing.T) {
	needEncoder(t)
	f := newFakePortal(t)
	other := f.connect(getenv("DBUS_SESSION_BUS_ADDRESS"))
	f.script("Start", func(me string, at dbus.ObjectPath) {
		to := ":" + strings.ReplaceAll(me, "_", ".")
		for _, sig := range []struct {
			path dbus.ObjectPath
			name string
			body []any
		}{
			{at, portalRequest + ".Response", []any{uint32(0), fakeStreams(666, 1, 1)}},
			{f.sessionPath(me), portalSession + ".Closed", []any{map[string]dbus.Variant{}}},
			{busPath, busName + ".NameOwnerChanged", []any{portalBus, f.conn.Names()[0], ""}},
		} {
			emitTo(t, other, to, sig.path, sig.name, sig.body...)
		}
		// The portal's own signals about others' sessions are not about us.
		if err := f.conn.Emit(f.sessionPath("1_999"), portalSession+".Closed", map[string]dbus.Variant{}); err != nil {
			t.Error(err)
		}
		f.answer("/org/freedesktop/portal/desktop/request/x/y", uint32(1), map[string]dbus.Variant{})
		time.Sleep(50 * time.Millisecond)
		f.answer(at, uint32(0), fakeStreams(5, 1, 1))
	})
	s, err := Choose(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	select {
	case <-s.Ended():
		t.Error("ended by somebody else")
	case <-time.After(50 * time.Millisecond):
	}
}

const busPath = "/org/freedesktop/DBus"

// emitTo sends a signal straight to one connection, past its match rules.
func emitTo(t *testing.T, conn *dbus.Conn, to string, path dbus.ObjectPath, name string, body ...any) {
	t.Helper()
	i := strings.LastIndex(name, ".")
	msg := &dbus.Message{Type: dbus.TypeSignal, Body: body, Headers: map[dbus.HeaderField]dbus.Variant{
		dbus.FieldDestination: dbus.MakeVariant(to), dbus.FieldPath: dbus.MakeVariant(path),
		dbus.FieldInterface: dbus.MakeVariant(name[:i]), dbus.FieldMember: dbus.MakeVariant(name[i+1:]),
		dbus.FieldSignature: dbus.MakeVariant(dbus.SignatureOf(body...)),
	}}
	if c := conn.Send(msg, nil); c != nil && c.Err != nil {
		t.Error(c.Err)
	}
}

func TestChooseWithoutAPortal(t *testing.T) {
	needEncoder(t)
	env := map[string]string{}
	set(t, &getenv, func(name string) string { return env[name] })
	ctx := context.Background()
	if _, err := Choose(ctx, true); err != ErrUnsupported {
		t.Errorf("no display: %v", err)
	}
	env["DISPLAY"], env["WAYLAND_DISPLAY"] = ":77", "wayland-1"
	if _, err := Choose(ctx, true); err != ErrUnsupported {
		t.Errorf("Wayland: %v", err)
	}
	env = map[string]string{"DISPLAY": ":77", "XDG_SESSION_TYPE": "wayland"}
	if _, err := Choose(ctx, true); err != ErrUnsupported {
		t.Errorf("a Wayland session: %v", err)
	}
	if out, _ := exec.Command("ffmpeg", "-hide_banner", "-devices").Output(); strings.Contains(string(out), " x11grab ") {
		env = map[string]string{"DISPLAY": ":77"}
		if _, err := Choose(ctx, false); err != ErrAskUser {
			t.Errorf("X11: %v", err)
		}
		if s, err := Choose(ctx, true); err != nil || s == nil { // not opened
			t.Errorf("X11, agreed: %v", err)
		}
	}
	set(t, &findEncoder, func(context.Context) (string, error) { return "", errReal })
	if _, err := Choose(ctx, true); err != ErrUnsupported {
		t.Errorf("no encoder: %v", err)
	}
	if _, err := wholeScreen(ctx, "lavfi", "x", true); err != ErrUnsupported {
		t.Errorf("no encoder: %v", err)
	}
}

func TestChooseWithoutThePlugin(t *testing.T) {
	needEncoder(t)
	f := newFakePortal(t)
	set(t, &hasPlugin, func(context.Context, string) bool { return false })
	_, err := Choose(context.Background(), true)
	if err != ErrNoPlugin || !errors.Is(err, ErrUnsupported) {
		t.Error(err)
	}
	if f.noted("CreateSession") != 0 {
		t.Error("asked the user in vain")
	}
}

func TestPortalThatCannotFilm(t *testing.T) {
	needEncoder(t)
	f := newFakePortal(t)
	for name, props := range map[string]map[string]any{
		"no interface": {}, "nothing to film": {"AvailableSourceTypes": uint32(4)}, "strange": {"AvailableSourceTypes": "all"},
	} {
		f.offer(props)
		if _, err := Choose(context.Background(), true); err != ErrUnsupported {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestDialSessionBus(t *testing.T) {
	addr, _ := privateBus(t)
	env := map[string]string{}
	set(t, &getenv, func(name string) string { return env[name] })
	for _, tc := range []struct {
		address, dir string
		ok           bool
	}{
		{"", "", false}, {"autolaunch:", "", false}, {"", "relative", false}, {"", t.TempDir(), false},
		{addr, "", true}, {"", filepath.Dir(strings.Split(strings.TrimPrefix(addr, "unix:path="), ",")[0]), true},
	} {
		env["DBUS_SESSION_BUS_ADDRESS"], env["XDG_RUNTIME_DIR"] = tc.address, tc.dir
		conn, err := dialSessionBus()
		if (err == nil) != tc.ok {
			t.Errorf("%+v: %v", tc, err)
		}
		if conn != nil {
			_ = conn.Close()
		}
	}
}

func TestListenOnAClosedConnection(t *testing.T) {
	addr, _ := privateBus(t)
	conn, err := dbus.Connect(addr)
	if err != nil {
		t.Fatal(err)
	}
	p := &portal{conn: conn, ended: make(chan struct{})}
	_ = conn.Close()
	p.listen(make(chan *dbus.Signal))
	<-p.ended
}
