package screencast

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

// The desktop portal's ScreenCast interface: it shows the system's own dialog,
// in which the user picks a screen or a window, and hands out a connection to
// PipeWire on which there is nothing else.
const (
	portalBus     = "org.freedesktop.portal.Desktop"
	portalPath    = "/org/freedesktop/portal/desktop"
	portalCast    = "org.freedesktop.portal.ScreenCast"
	portalRequest = "org.freedesktop.portal.Request"
	portalSession = "org.freedesktop.portal.Session"
	busName       = "org.freedesktop.DBus"

	castMonitor, castWindow = 1, 2 // AvailableSourceTypes
	cursorEmbedded          = 2    // AvailableCursorModes

	answered, declined = 0, 1 // of a Response
)

// Variables for the tests.
var (
	// replyTimeout is for what the portal does without the user.
	replyTimeout = 10 * time.Second
	// chooseTimeout is for the user, who may have to look for the window.
	chooseTimeout = 5 * time.Minute

	dialBus = dialSessionBus
)

var errPortal = errors.New("unexpected answer of the desktop portal")

// portal is one connection to the portal, for one share.
type portal struct {
	conn  *dbus.Conn
	obj   dbus.BusObject
	me    string // our name on the bus as the portal puts it into paths
	owner string // the portal's name; nobody else is listened to

	types, cursors uint32 // what can be asked for

	mu       sync.Mutex
	answers  map[dbus.ObjectPath]chan answer
	requests int

	session dbus.ObjectPath
	ended   chan struct{} // closed when the session or the portal is gone
}

// answer is a Response of the portal.
type answer struct {
	code    uint32
	results map[string]dbus.Variant
}

// dialSessionBus connects to the running session bus; it never starts one.
func dialSessionBus() (*dbus.Conn, error) {
	addr := getenv("DBUS_SESSION_BUS_ADDRESS")
	if addr == "" {
		if dir := getenv("XDG_RUNTIME_DIR"); filepath.IsAbs(dir) {
			addr = "unix:path=" + dbus.EscapeBusAddressValue(filepath.Join(dir, "bus"))
		}
	}
	if addr == "" || strings.HasPrefix(addr, "autolaunch:") {
		return nil, errors.New("no session bus")
	}
	return dbus.Connect(addr)
}

// openPortal finds a portal that can film the screen.
func openPortal(ctx context.Context) (*portal, error) {
	conn, err := dialBus()
	if err != nil {
		return nil, err
	}
	p := &portal{conn: conn, obj: conn.Object(portalBus, portalPath), answers: map[dbus.ObjectPath]chan answer{}, ended: make(chan struct{})}
	if err := p.greet(ctx); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return p, nil
}

func (p *portal) greet(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, replyTimeout)
	defer cancel()
	if !p.conn.SupportsUnixFDs() || len(p.conn.Names()) == 0 {
		return errors.New("the session bus cannot pass files")
	}
	p.me = strings.ReplaceAll(strings.TrimPrefix(p.conn.Names()[0], ":"), ".", "_")
	// This also starts the portal if it is not running.
	types, err := p.property(ctx, "AvailableSourceTypes")
	if err != nil {
		return err
	}
	if p.types = types & (castMonitor | castWindow); p.types == 0 {
		return errors.New("the desktop portal has no screen to share")
	}
	p.cursors, _ = p.property(ctx, "AvailableCursorModes") // not in version 1
	if err := p.conn.BusObject().CallWithContext(ctx, busName+".GetNameOwner", 0, portalBus).Store(&p.owner); err != nil {
		return err
	}
	p.obj = p.conn.Object(p.owner, portalPath) // not to one that takes its place
	signals := make(chan *dbus.Signal, 16)
	p.conn.Signal(signals)
	go p.listen(signals)
	for _, rule := range [][]dbus.MatchOption{
		{dbus.WithMatchSender(portalBus), dbus.WithMatchInterface(portalRequest), dbus.WithMatchMember("Response")},
		{dbus.WithMatchSender(portalBus), dbus.WithMatchInterface(portalSession), dbus.WithMatchMember("Closed")},
		{dbus.WithMatchSender(busName), dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, portalBus)},
	} {
		if err := p.conn.AddMatchSignalContext(ctx, rule...); err != nil {
			return err
		}
	}
	return nil
}

func (p *portal) property(ctx context.Context, name string) (uint32, error) {
	var v dbus.Variant
	if err := p.obj.CallWithContext(ctx, busName+".Properties.Get", 0, portalCast, name).Store(&v); err != nil {
		return 0, err
	}
	n, ok := v.Value().(uint32)
	if !ok {
		return 0, fmt.Errorf("%w: %s", errPortal, name)
	}
	return n, nil
}

// listen takes the portal's signals until the connection is closed.
func (p *portal) listen(signals <-chan *dbus.Signal) {
	over := sync.OnceFunc(func() { close(p.ended) })
	defer over()
	for {
		select {
		case sig, ok := <-signals:
			if !ok {
				return
			}
			if p.hear(sig) {
				over()
			}
		case <-p.conn.Context().Done(): // closed before it knew signals
			return
		}
	}
}

// hear passes an answer on, and reports whether the session or the portal is
// gone.
func (p *portal) hear(sig *dbus.Signal) (gone bool) {
	switch {
	case sig.Name == busName+".NameOwnerChanged" && sig.Sender == busName:
		old, ok := argument[string](sig, 1)
		return ok && old == p.owner
	case sig.Sender != p.owner: // anybody can send us signals
	case sig.Name == portalSession+".Closed":
		return strings.HasPrefix(string(sig.Path), portalPath+"/session/"+p.me+"/")
	case sig.Name == portalRequest+".Response":
		code, ok := argument[uint32](sig, 0)
		results, ok2 := argument[map[string]dbus.Variant](sig, 1)
		if !ok || !ok2 {
			code, results = ^uint32(0), nil
		}
		p.mu.Lock()
		waiting := p.answers[sig.Path]
		delete(p.answers, sig.Path)
		p.mu.Unlock()
		if waiting != nil {
			waiting <- answer{code, results}
		}
	}
	return false
}

func argument[T any](sig *dbus.Signal, i int) (T, bool) {
	var none T
	if i >= len(sig.Body) {
		return none, false
	}
	v, ok := sig.Body[i].(T)
	return v, ok
}

// request calls method and waits for what comes of it, which may be up to the
// user.
func (p *portal) request(ctx context.Context, method string, options map[string]dbus.Variant, args ...any) (map[string]dbus.Variant, error) {
	p.requests++
	token := "share" + strconv.Itoa(p.requests)
	path := dbus.ObjectPath(portalPath + "/request/" + p.me + "/" + token)
	options["handle_token"] = dbus.MakeVariant(token)
	// The answer can come before the call returns.
	waiting := make(chan answer, 1)
	p.mu.Lock()
	p.answers[path] = waiting
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.answers, path)
		p.mu.Unlock()
	}()

	calledOff := func() error {
		// Takes the dialog away.
		p.conn.Object(p.owner, path).Go(portalRequest+".Close", dbus.FlagNoReplyExpected, nil)
		return context.Cause(ctx)
	}
	callCtx, cancel := context.WithTimeout(ctx, replyTimeout)
	defer cancel()
	var handle dbus.ObjectPath
	if err := p.obj.CallWithContext(callCtx, portalCast+"."+method, 0, append(args, options)...).Store(&handle); err != nil {
		if ctx.Err() != nil {
			return nil, calledOff()
		}
		return nil, fmt.Errorf("%s: %w", method, err)
	}
	if handle != path {
		return nil, fmt.Errorf("%w: %s answers elsewhere", errPortal, method)
	}
	select {
	case a := <-waiting:
		return a.result(method)
	case <-p.ended:
		select {
		case a := <-waiting: // it said why first
			return a.result(method)
		default:
			return nil, fmt.Errorf("%w during %s", ErrEnded, method)
		}
	case <-ctx.Done():
		return nil, calledOff()
	}
}

func (a answer) result(method string) (map[string]dbus.Variant, error) {
	switch {
	case a.code == answered && a.results != nil:
		return a.results, nil
	case a.code == declined:
		return nil, ErrDeclined
	}
	return nil, fmt.Errorf("%w to %s: %d", errPortal, method, a.code)
}

// choose shows the system's dialog and returns what the user picked. Unless it
// succeeds, nothing is left of p.
func (p *portal) choose(ctx context.Context, encoder string) (_ *Source, err error) {
	defer func() {
		if err != nil {
			p.close()
		}
	}()
	ctx, cancel := context.WithTimeoutCause(ctx, chooseTimeout, ErrDeclined)
	defer cancel()

	res, err := p.request(ctx, "CreateSession", map[string]dbus.Variant{"session_handle_token": dbus.MakeVariant("share")})
	if err != nil {
		return nil, err
	}
	handle, _ := res["session_handle"].Value().(string) // not an object path, by an old mistake
	if p.session = dbus.ObjectPath(handle); handle == "" || !p.session.IsValid() {
		p.session = ""
		return nil, fmt.Errorf("%w: no session", errPortal)
	}

	options := map[string]dbus.Variant{
		"types":    dbus.MakeVariant(p.types),
		"multiple": dbus.MakeVariant(false),
		// The user is asked every time.
		"persist_mode": dbus.MakeVariant(uint32(0)),
	}
	if p.cursors&cursorEmbedded != 0 {
		options["cursor_mode"] = dbus.MakeVariant(uint32(cursorEmbedded))
	}
	if _, err := p.request(ctx, "SelectSources", options, p.session); err != nil {
		return nil, err
	}
	res, err = p.request(ctx, "Start", map[string]dbus.Variant{}, p.session, "")
	if err != nil {
		return nil, err
	}
	node, w, h, err := stream(res["streams"])
	if err != nil {
		return nil, err
	}
	remote, err := p.remote(ctx)
	if err != nil {
		return nil, err
	}
	w, h = fit(w, h)
	return &Source{
		open:  func(ctx context.Context) (*Capture, error) { return film(ctx, pipeSource(node), remote, w, h, encoder) },
		ended: p.ended,
		close: func() {
			_ = remote.Close()
			p.close()
		},
	}, nil
}

// stream reads the one stream in the answer to Start: its number and, if the
// portal says so, its size.
func stream(v dbus.Variant) (node uint32, w, h int, err error) {
	var streams []struct {
		Node  uint32
		About map[string]dbus.Variant
	}
	if v.Value() == nil {
		return 0, 0, 0, fmt.Errorf("%w: no stream", errPortal)
	}
	if err := dbus.Store([]any{v.Value()}, &streams); err != nil || len(streams) == 0 {
		return 0, 0, 0, fmt.Errorf("%w: no stream (%v)", errPortal, err)
	}
	var size struct{ W, H int32 }
	if v, ok := streams[0].About["size"]; ok && dbus.Store([]any{v.Value()}, &size) == nil {
		w, h = int(size.W), int(size.H)
	}
	return streams[0].Node, w, h, nil
}

// remote opens the connection to PipeWire that has only what the user picked.
func (p *portal) remote(ctx context.Context) (*os.File, error) {
	ctx, cancel := context.WithTimeout(ctx, replyTimeout)
	defer cancel()
	call := p.obj.CallWithContext(ctx, portalCast+".OpenPipeWireRemote", 0, p.session, map[string]dbus.Variant{})
	var remote *os.File
	for _, v := range call.Body {
		if fd, ok := v.(dbus.UnixFD); ok {
			if f := os.NewFile(uintptr(fd), "pipewire"); remote == nil {
				remote = f
			} else {
				_ = f.Close()
			}
		}
	}
	if remote == nil {
		return nil, fmt.Errorf("%w: no connection to PipeWire (%v)", errPortal, call.Err)
	}
	return remote, nil
}

// close ends the session; the portal then stops filming.
func (p *portal) close() {
	if p.session != "" {
		p.conn.Object(p.owner, p.session).Go(portalSession+".Close", dbus.FlagNoReplyExpected, nil)
	}
	_ = p.conn.Close()
	<-p.ended
}
