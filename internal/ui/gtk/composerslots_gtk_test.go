// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"slices"
	"testing"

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
	var intercepted []string
	registerSendInterceptor(0, func(chatID, text string) bool {
		if !preview[chatID] {
			return false
		}
		intercepted = append(intercepted, chatID+":"+text)
		preview[chatID] = false
		return true
	})
	c := testRowContext()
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
	if !slices.Equal(intercepted, []string{chatA.ID + ":"}) {
		t.Fatalf("intercepted %v", intercepted)
	}
	c.host().RefreshSendState()
	if k.send.Sensitive() {
		t.Fatal("still enabled after the preview was sent")
	}
	// Text without a preview takes the default path.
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
