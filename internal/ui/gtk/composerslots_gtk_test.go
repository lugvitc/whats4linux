// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// probeAccessory is a ComposerAccessory recording SetChat calls; with
// opts it is also a SendOptionSource.
type probeAccessory struct {
	root  *gtk.Label
	chats []string
}

func (a *probeAccessory) Root() gtk.Widgetter       { return a.root }
func (a *probeAccessory) SetChat(c model.Chat)      { a.chats = append(a.chats, c.ID) }
func newProbeAccessory(name string) *probeAccessory { return &probeAccessory{root: gtk.NewLabel(name)} }

type replyAccessory struct {
	*probeAccessory
	quoted string
	sent   []string
}

func (r *replyAccessory) SendOptions(string) model.SendOptions {
	return model.SendOptions{QuotedID: r.quoted}
}
func (r *replyAccessory) Sent(chatID string) { r.sent = append(r.sent, chatID); r.quoted = "" }

func childNames(box *gtk.Box) []string {
	var out []string
	for c := box.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		w := gtk.BaseWidget(c)
		name := w.Type().Name()
		if l, ok := w.Cast().(*gtk.Label); ok {
			name = l.Text()
		}
		out = append(out, name)
	}
	return out
}

func TestComposerSlots(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	// Defaults present without registrations.
	k := newComposer(testRowContext())
	pill := gtk.BaseWidget(k.root).FirstChild().(*gtk.Box)
	if got := childNames(pill); !slices.Equal(got, []string{"GtkDrawingArea", "GtkOverlay", "GtkDrawingArea"}) {
		t.Fatalf("default pill %v", got)
	}
	if k.attach != nil || len(k.acc.all) != 0 {
		t.Fatal("extras without registrations")
	}

	isolateExtensions(t)
	var made []*probeAccessory
	mk := func(name string) func(*Host) ComposerAccessory {
		return func(*Host) ComposerAccessory { a := newProbeAccessory(name); made = append(made, a); return a }
	}
	reply := &replyAccessory{probeAccessory: newProbeAccessory("reply")}
	registerComposerAccessory(ComposerAccessorySpec{ID: "emoji", Slot: ComposerLeft, New: mk("emoji-picker")})
	registerComposerAccessory(ComposerAccessorySpec{ID: "sticker", Slot: ComposerLeft, Order: 5, New: mk("sticker")})
	registerComposerAccessory(ComposerAccessorySpec{ID: "camera", Slot: ComposerAttach, New: mk("camera")})
	registerComposerAccessory(ComposerAccessorySpec{ID: "reply", Slot: ComposerAbove, New: func(*Host) ComposerAccessory { return reply }})
	var attached []string
	registerAttachMenuItem(AttachMenuItem{ID: "doc", Label: "Document", Order: 20, Activate: func(h *Host, chatID string) {
		attached = append(attached, "doc:"+chatID)
	}})
	registerAttachMenuItem(AttachMenuItem{ID: "photos", Label: "Photos & videos", Icon: iconChatAttach.d, Order: 10,
		Activate: func(h *Host, chatID string) { attached = append(attached, "photos:"+chatID) }})

	c := testRowContext()
	v := NewChatView(c)
	k = v.input
	// Above bar on top of the input row.
	root := gtk.BaseWidget(k.root)
	if !root.HasCSSClass("composer") {
		t.Fatal("composer class moved")
	}
	bar := root.FirstChild().(*gtk.Box)
	row := gtk.BaseWidget(bar).NextSibling().(*gtk.Box)
	if !bar.HasCSSClass("composer-above") || !slices.Equal(childNames(bar), []string{"reply"}) {
		t.Fatalf("above bar %v", childNames(bar))
	}
	pill = row.FirstChild().(*gtk.Box)
	// "emoji" replaces the decorative icon; the attach icon became the
	// menu button (attach items) and "camera" follows it.
	if got := childNames(pill); !slices.Equal(got, []string{"emoji-picker", "sticker", "GtkOverlay", "GtkMenuButton", "camera"}) {
		t.Fatalf("pill %v", got)
	}
	if k.attach == nil {
		t.Fatal("attach menu missing")
	}
	box := k.attach.Popover().Child().(*gtk.Box)
	var labels []string
	for b := box.FirstChild(); b != nil; b = gtk.BaseWidget(b).NextSibling() {
		labels = append(labels, gtk.BaseWidget(gtk.BaseWidget(b.(*gtk.Button).Child()).LastChild()).Cast().(*gtk.Label).Text())
	}
	if !slices.Equal(labels, []string{"Photos & videos", "Document"}) {
		t.Fatalf("attach items %v", labels)
	}
	// No chat: items do nothing.
	box.FirstChild().(*gtk.Button).Emit("clicked")
	if len(attached) != 0 {
		t.Fatal("attach item ran without a chat")
	}

	// Chat switches reach every accessory.
	v.Open(chatA)
	v.Open(chatA)
	v.Open(chatB)
	for _, a := range append(made, reply.probeAccessory) {
		if !slices.Equal(a.chats, []string{chatA.ID, chatB.ID}) {
			t.Fatalf("%s SetChat %v", a.root.Text(), a.chats)
		}
	}
	box.FirstChild().(*gtk.Button).Emit("clicked")
	gtk.BaseWidget(box.LastChild()).Cast().(*gtk.Button).Emit("clicked")
	if !slices.Equal(attached, []string{"photos:" + chatB.ID, "doc:" + chatB.ID}) {
		t.Fatalf("attach ran %v", attached)
	}

	// Send options come from the sources; MarkSent tells them.
	h := c.host()
	reply.quoted = "q1"
	if got := h.SendOptions(chatB.ID); got.QuotedID != "q1" {
		t.Fatalf("options %+v", got)
	}
	h.MarkSent(chatB.ID)
	if !slices.Equal(reply.sent, []string{chatB.ID}) || !h.SendOptions(chatB.ID).IsZero() {
		t.Fatal("MarkSent")
	}
	v.Close()
	if last := reply.chats[len(reply.chats)-1]; last != "" {
		t.Fatalf("close: %q", last)
	}
}

func TestComposerSendEnabler(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	preview := map[string]bool{}
	registerSendEnabler(func(chatID string) bool { return preview[chatID] })
	var reqs []SendRequest
	registerSendInterceptor(0, func(h *Host, req SendRequest, done func(bool)) bool {
		if !preview[req.ChatID] {
			return false
		}
		reqs = append(reqs, req)
		preview[req.ChatID] = false
		done(true) // synchronous done (before the hold) also works
		return true
	})
	c := testRowContext()
	q := make(chan func(), 16)
	c.Post = func(f func()) { q <- f }
	v := NewChatView(c)
	v.Open(chatA)
	k := v.input
	if k.send.Sensitive() {
		t.Fatal("send enabled for an empty composer")
	}
	preview[chatA.ID] = true
	c.host().RefreshSendState()
	if !k.send.Sensitive() {
		t.Fatal("enabler ignored")
	}
	k.submit()
	if len(reqs) != 1 || reqs[0].ChatID != chatA.ID || reqs[0].Text != "" {
		t.Fatalf("intercepted %+v", reqs)
	}
	for len(q) > 0 { // the first page and the posted done
		(<-q)()
	}
	if k.held || !k.view.Editable() {
		t.Fatal("hold not released by a done(true) called inside the interceptor")
	}
	c.host().RefreshSendState()
	if k.send.Sensitive() {
		t.Fatal("still enabled after the preview was sent")
	}
	k.buf.SetText("hello")
	if !k.send.Sensitive() {
		t.Fatal("text did not enable send")
	}
	// A panicking enabler disables (and is contained).
	isolateExtensions(t)
	registerSendEnabler(func(string) bool { panic("x") })
	k.buf.SetText("")
	if k.send.Sensitive() {
		t.Fatal("panicking enabler enabled send")
	}
}

// sendRig is a ChatView with a reply-bar accessory, on a backend that
// records sends; Post queues so tests decide when results arrive.
type sendRig struct {
	v     *ChatView
	c     *Context
	reply *replyAccessory
	ab    *actionsBackend
	q     chan func()
}

func newSendRig(t *testing.T) *sendRig {
	t.Helper()
	r := &sendRig{reply: &replyAccessory{probeAccessory: newProbeAccessory("reply")}, ab: &actionsBackend{}, q: make(chan func(), 64)}
	registerComposerAccessory(ComposerAccessorySpec{ID: "reply", Slot: ComposerAbove, New: func(*Host) ComposerAccessory { return r.reply }})
	r.c = testRowContext()
	r.c.Backend = r.ab
	r.c.Post = func(f func()) { r.q <- f }
	r.ab.send = func(chatID, text string) (model.Message, error) {
		return model.Message{ID: "p1", ChatID: chatID, FromMe: true, Text: text, At: extT0}, nil
	}
	r.v = NewChatView(r.c)
	r.v.Open(chatA)
	// The first page arrives through Post from a goroutine: take it now,
	// so the queue holds only what a test's own actions post.
	r.pumpUntil(t, "first page", func() bool { return r.v.ctl.loaded })
	return r
}

// pumpUntil runs posted callbacks until cond holds.
func (r *sendRig) pumpUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for !cond() {
		select {
		case f := <-r.q:
			f()
		case <-deadline:
			t.Fatalf("timed out: %s", what)
		}
	}
}

func TestSendInterceptorAsync(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	var pending []func(bool)
	var got []SendRequest
	registerSendInterceptor(0, func(h *Host, req SendRequest, done func(bool)) bool {
		if h == nil || req.Text == "plain" {
			return false
		}
		got = append(got, req)
		pending = append(pending, done)
		return true
	})
	registerSendInterceptor(1, func(*Host, SendRequest, func(bool)) bool { panic("second interceptor") })
	r := newSendRig(t)
	k := r.v.input
	r.reply.quoted = "q1"
	k.buf.SetText("caption")
	k.submit()
	if len(got) != 1 || got[0].Text != "caption" || got[0].Opts.QuotedID != "q1" || got[0].ChatID != chatA.ID {
		t.Fatalf("request %+v", got)
	}
	if k.text() != "caption" || !k.held || k.send.Sensitive() || k.view.Editable() {
		t.Fatal("composer not held with the caption")
	}
	k.submit() // blocked while held
	if len(got) != 1 {
		t.Fatal("second send while the first is in flight")
	}

	// done(false) from another goroutine: caption and options stay, Send
	// is enabled again.
	go pending[0](false)
	r.pumpUntil(t, "release", func() bool { return !k.held })
	pending[0](true) // idempotent: ignored
	if len(r.q) != 0 {
		t.Fatal("second done call posted")
	}
	if k.text() != "caption" || !k.send.Sensitive() || r.reply.quoted != "q1" || len(r.reply.sent) != 0 {
		t.Fatalf("failure lost state: text %q quoted %q sent %v", k.text(), r.reply.quoted, r.reply.sent)
	}

	// Retry; done(true): text cleared, sources told.
	k.submit()
	pending[1](true)
	r.pumpUntil(t, "success", func() bool { return !k.held })
	if k.text() != "" || !slices.Equal(r.reply.sent, []string{chatA.ID}) || r.reply.quoted != "" {
		t.Fatalf("success: text %q sent %v", k.text(), r.reply.sent)
	}

	// done(true) after a chat switch: the draft kept for chatA goes.
	k.buf.SetText("later")
	k.submit()
	r.v.Open(chatB)
	if k.held {
		t.Fatal("chat B's composer held by chat A's send")
	}
	if r.v.drafts[chatA.ID] != "later" {
		t.Fatalf("draft %q", r.v.drafts[chatA.ID])
	}
	pending[2](true)
	r.pumpUntil(t, "draft dropped", func() bool { return r.v.drafts[chatA.ID] == "" })
}

func TestSendWithOptionsClearsImmediately(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	r := newSendRig(t)
	k := r.v.input
	block := make(chan struct{})
	r.ab.mu.Lock()
	r.ab.withErr = errors.New("offline")
	r.ab.mu.Unlock()
	r.ab.before = func() { <-block }

	// The backend can't finish yet, but the composer is already free.
	r.reply.quoted = "q1"
	k.buf.SetText("reply text")
	k.submit()
	if k.held || !k.view.Editable() || k.text() != "" || r.reply.quoted != "" || !slices.Equal(r.reply.sent, []string{chatA.ID}) {
		close(block)
		t.Fatal("composer did not clear before the send completed")
	}
	k.submit() // empty composer can't send the reply twice
	close(block)
	r.pumpUntil(t, "failure", func() bool { return k.text() == "reply text" })
	if r.reply.quoted != "" || len(r.reply.sent) != 1 || !k.send.Sensitive() {
		t.Fatalf("failure: %q %q %v", k.text(), r.reply.quoted, r.reply.sent)
	}
	r.ab.mu.Lock()
	opts := slices.Clone(r.ab.withOpts)
	r.ab.withErr = nil
	r.ab.mu.Unlock()
	if len(opts) != 1 || opts[0].QuotedID != "q1" {
		t.Fatalf("sent options: %+v", opts)
	}
	r.ab.before = nil

	// A late result must not clear the next draft, even when both the
	// text and the reply target are identical.
	r.reply.quoted = "q1"
	k.submit()
	r.reply.quoted = "q1"
	k.buf.SetText("reply text")
	r.pumpUntil(t, "success", func() bool { return r.v.ctl.has("w1") })
	if k.text() != "reply text" || r.reply.quoted != "q1" || len(r.reply.sent) != 2 {
		t.Fatalf("success: %q %v", k.text(), r.reply.sent)
	}

	// No options: cleared at once, nothing held (M2 path).
	r.reply.quoted = ""
	k.buf.SetText("plain")
	k.submit()
	if k.held || k.text() != "" {
		t.Fatal("plain send held")
	}
}

func TestAttachItemVisibility(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	registerAttachMenuItem(AttachMenuItem{ID: "poll", Label: "Poll", Activate: func(*Host, string) {},
		Visible: func(h *Host, chatID string) bool { return chatID == "g@g.us" }})
	registerAttachMenuItem(AttachMenuItem{ID: "broken", Label: "Broken", Activate: func(*Host, string) { panic("x") },
		Visible: func(*Host, string) bool { panic("y") }})
	v := NewChatView(testRowContext())
	k := v.input
	if k.attach == nil || k.attach.Visible() {
		t.Fatal("attach button shown without a chat")
	}
	v.Open(chatA)
	if k.attach.Visible() {
		t.Fatal("attach button shown with no visible item")
	}
	v.Open(model.Chat{ID: "g@g.us", Kind: model.ChatGroup})
	btn := map[string]*gtk.Button{}
	for _, e := range k.attachItems {
		btn[e.item.ID] = e.button
	}
	if !k.attach.Visible() || !btn["poll"].Visible() || btn["broken"].Visible() {
		t.Fatal("per-item visibility")
	}
	btn["broken"].Emit("clicked") // panicking Activate contained
}
func TestComposerEnterPref(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	c := testRowContext()
	v := NewChatView(c)
	v.Open(chatA)
	if !v.input.enterIsSend() {
		t.Fatal("default")
	}
	s := model.DefaultSettings()
	s.EnterIsSend = false
	c.host().ApplyPrefs(s)
	if v.input.enterIsSend() {
		t.Fatal("pref ignored")
	}
}

func TestHeldSendAwayAndBack(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	var pending []func(bool)
	calls := 0
	registerSendInterceptor(0, func(h *Host, req SendRequest, done func(bool)) bool {
		calls++
		pending = append(pending, done)
		return true
	})
	registerAttachMenuItem(AttachMenuItem{ID: "doc", Label: "Document", Activate: func(*Host, string) {}})
	r := newSendRig(t)
	k := r.v.input
	r.reply.quoted = "q1"
	k.buf.SetText("cap")
	k.submit()
	if !k.held || k.attach.Sensitive() {
		t.Fatal("not held / attach menu enabled during the send")
	}

	// Away: chat B is free; back: chat A is held again with its caption.
	r.v.Open(chatB)
	if k.held || !k.attach.Sensitive() {
		t.Fatal("chat B held")
	}
	r.v.Open(chatA)
	if !k.held || k.text() != "cap" || k.view.Editable() || k.send.Sensitive() || k.attach.Sensitive() {
		t.Fatalf("chat A not held again: held=%v text=%q", k.held, k.text())
	}
	k.submit() // no duplicate send
	if calls != 1 {
		t.Fatalf("interceptor called %d times", calls)
	}
	// The user picks another quote meanwhile: success must not clear it.
	r.reply.quoted = "q2"
	pending[0](true)
	r.pumpUntil(t, "done", func() bool { return !k.held })
	if k.text() != "" {
		t.Fatalf("sent caption left: %q", k.text())
	}
	if len(r.reply.sent) != 0 || r.reply.quoted != "q2" {
		t.Fatalf("newer quote cleared: sent %v quoted %q", r.reply.sent, r.reply.quoted)
	}

	// Success while away: an edited draft stays, an unchanged one goes.
	r.reply.quoted = ""
	k.buf.SetText("second")
	k.submit()
	r.v.Open(chatB)
	r.v.drafts[chatA.ID] = "second, edited" // a draft that no longer is the sent text
	pending[1](true)
	r.pumpUntil(t, "done away", func() bool { return r.v.pending[chatA.ID] == nil })
	if r.v.drafts[chatA.ID] != "second, edited" {
		t.Fatal("edited draft deleted")
	}
	r.v.Open(chatA)
	if k.held || k.text() != "second, edited" {
		t.Fatalf("after return: held=%v text=%q", k.held, k.text())
	}

	// Done after logout changes nothing.
	k.submit()
	r.v.Close()
	pending[2](true)
	for len(r.q) > 0 {
		(<-r.q)()
	}
	if k.held {
		t.Fatal("held after logout")
	}
}

func TestSendStoredFailureClears(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	r := newSendRig(t)
	k := r.v.input
	r.ab.mu.Lock()
	r.ab.withErr = errors.New("not delivered")
	r.ab.storedFail = true
	r.ab.mu.Unlock()
	r.reply.quoted = "q1"
	k.buf.SetText("reply")
	k.submit()
	r.pumpUntil(t, "stored failure", func() bool { return r.v.ctl.has("f1") })
	if k.text() != "" || !slices.Equal(r.reply.sent, []string{chatA.ID}) {
		t.Fatalf("stored failure: text %q sent %v", k.text(), r.reply.sent)
	}
}
