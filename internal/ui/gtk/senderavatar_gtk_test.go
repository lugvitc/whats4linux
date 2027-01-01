// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"bytes"
	"context"
	"image/color"
	"image/png"
	"io/fs"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// senderAvatarBackend serves AvatarPath per JID and records calls. It can
// hold the next lookup for one JID until the test releases it.
type senderAvatarBackend struct {
	stubBackend

	mu     sync.Mutex
	paths  map[string]string
	calls  map[string]int
	gated  string
	stated chan struct{}
	opened chan struct{}
}

func (b *senderAvatarBackend) AvatarPath(_ context.Context, jid string) (string, error) {
	b.mu.Lock()
	if b.calls == nil {
		b.calls = map[string]int{}
	}
	b.calls[jid]++
	gate := b.gated == jid
	var stated, opened chan struct{}
	if gate {
		stated, opened = b.stated, b.opened
		b.gated = ""
	}
	path := b.paths[jid]
	b.mu.Unlock()
	if gate {
		close(stated)
		<-opened
	}
	return path, nil
}

func (b *senderAvatarBackend) setPath(jid, path string) {
	b.mu.Lock()
	if b.paths == nil {
		b.paths = map[string]string{}
	}
	b.paths[jid] = path
	b.mu.Unlock()
}

func (b *senderAvatarBackend) count(jid string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.calls[jid]
}

func (b *senderAvatarBackend) totalCalls() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for _, c := range b.calls {
		n += c
	}
	return n
}

// gateNext holds the next AvatarPath call for jid until release runs.
func (b *senderAvatarBackend) gateNext(jid string) (entered <-chan struct{}, release func()) {
	b.mu.Lock()
	b.gated = jid
	b.stated, b.opened = make(chan struct{}), make(chan struct{})
	stated, opened := b.stated, b.opened
	b.mu.Unlock()
	var once sync.Once
	return stated, func() { once.Do(func() { close(opened) }) }
}

type avatarTestEnv struct {
	t *testing.T
	c *Context
	v *ChatView
	q postQueue
}

func newAvatarTestEnv(t *testing.T, b model.Backend, chat model.Chat, names map[string]string) *avatarTestEnv {
	t.Helper()
	q := make(postQueue, 256)
	c := &Context{
		Ctx:     context.Background(),
		Backend: b,
		Now:     func() time.Time { return extT0 },
		Dark:    func() bool { return false },
		Post:    q.post,
	}
	v := &ChatView{
		c:     c,
		ctl:   &chatController{c: c, chat: chat, isOpen: true, contactNames: names},
		items: map[uintptr]*timelineRow{},
		bound: map[string]*timelineRow{},
	}
	c.h = &Host{c: c, chat: v}
	return &avatarTestEnv{t: t, c: c, v: v, q: q}
}

func (e *avatarTestEnv) rowFor(chat model.Chat) *timelineRow {
	w := newTimelineRow(e.c)
	w.chat = func() model.Chat { return chat }
	w.names = e.v.ctl.nameOf
	return w
}

func (e *avatarTestEnv) row() *timelineRow { return e.rowFor(e.v.ctl.chat) }

func (e *avatarTestEnv) runPosts(n int) {
	e.t.Helper()
	for range n {
		e.q.runOne(e.t)
	}
}

func (e *avatarTestEnv) runUntil(what string, cond func() bool) {
	e.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			e.t.Fatalf("timed out waiting for %s", what)
		}
		select {
		case f := <-e.q:
			f()
		case <-time.After(5 * time.Millisecond):
		}
	}
}

// avatarColor reads the center pixel of a's shown picture.
func avatarColor(a *Avatar) (color.NRGBA, bool) {
	if a == nil || a.image == nil {
		return color.NRGBA{}, false
	}
	p := a.image.Paintable()
	if p == nil {
		return color.NRGBA{}, false
	}
	tex, ok := p.Cast().(gdk.Texturer)
	if !ok || tex == nil {
		return color.NRGBA{}, false
	}
	img, err := png.Decode(bytes.NewReader(gdk.BaseTexture(tex).SaveToPNGBytes().Data()))
	if err != nil {
		return color.NRGBA{}, false
	}
	r, g, b, al := img.At(img.Bounds().Dx()/2, img.Bounds().Dy()/2).RGBA()
	return color.NRGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), uint8(al >> 8)}, true
}

func colorNear(a, b color.NRGBA) bool {
	diff := func(x, y uint8) bool {
		if x > y {
			x, y = y, x
		}
		return y-x <= 6
	}
	return diff(a.R, b.R) && diff(a.G, b.G) && diff(a.B, b.B) && diff(a.A, b.A)
}

func expectAvatarColor(t *testing.T, what string, a *Avatar, want color.NRGBA) {
	t.Helper()
	got, ok := avatarColor(a)
	if !ok {
		t.Fatalf("%s: no picture shown", what)
	}
	if !colorNear(got, want) {
		t.Fatalf("%s: picture color %v, want %v", what, got, want)
	}
}

func (e *avatarTestEnv) expectAvatarColor(what string, a *Avatar, want color.NRGBA) {
	e.t.Helper()
	e.runUntil(what, func() bool {
		got, ok := avatarColor(a)
		return ok && colorNear(got, want)
	})
}

var (
	avatarRed   = color.NRGBA{R: 255, G: 0, B: 0, A: 255}
	avatarBlue  = color.NRGBA{R: 0, G: 0, B: 255, A: 255}
	avatarGreen = color.NRGBA{R: 0, G: 255, B: 0, A: 255}
)

// TestSenderAvatarStyleAndAccessibility covers the WhatsApp avatar style:
// the green palette classes and constants, CSS foreground colors, no
// silhouette icon, tooltips and accessible labels, and the classic per-ID
// avatar staying unchanged for the rest of the UI.
func TestSenderAvatarStyleAndAccessibility(t *testing.T) {
	testUI(t)
	b := &senderAvatarBackend{}
	chat := model.Chat{ID: "grp@g.us", Kind: model.ChatGroup, Name: "Group"}
	names := map[string]string{
		"alice@s.whatsapp.net": "Alice",
		"bob@s.whatsapp.net":   "Bob",
	}
	env := newAvatarTestEnv(t, b, chat, names)

	if waAvatarBgLight != "#d9fdd3" || waAvatarBgDark != "#103629" {
		t.Fatalf("palette %q/%q", waAvatarBgLight, waAvatarBgDark)
	}

	base := cssText(t, "base.css")
	for selector, color := range map[string]string{
		".avatar-wa":       "#087843",
		".dark .avatar-wa": "#25d366",
	} {
		body := cssRuleBody(t, base, selector)
		if !strings.Contains(strings.ToLower(body), "color: "+color) {
			t.Errorf("%s: %q does not set color: %s", selector, body, color)
		}
	}
	files, err := fs.Glob(cssFS, "css/*.css")
	if err != nil || len(files) == 0 {
		t.Fatalf("css files %v %v", files, err)
	}
	comments := regexp.MustCompile(`(?s)/\*.*?\*/`)
	for _, f := range files {
		data, err := cssFS.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "sender-avatar-icon") {
			t.Errorf("%s still styles the removed silhouette", f)
		}
	}
	if body := cssRuleBody(t, cssText(t, "chat.css"), ".sender-avatar"); strings.Contains(strings.ToLower(body), "background") {
		t.Errorf(".sender-avatar paints a background over the avatar: %q", body)
	}
	pollCSS := comments.ReplaceAllString(cssText(t, "poll.css"), "")
	voterRules := regexp.MustCompile(`(?s)\.poll-voter-avatar[^{]*\{([^}]*)\}`)
	for _, m := range voterRules.FindAllStringSubmatch(pollCSS, -1) {
		if strings.Contains(strings.ToLower(m[1]), "background") {
			t.Errorf(".poll-voter-avatar paints a background over the avatar: %q", m[1])
		}
	}

	s := newSenderAvatar(env.c)
	if s.style != avatarWhatsApp || s.root != s.box ||
		!s.box.HasCSSClass("avatar") || !s.box.HasCSSClass("avatar-wa") || !s.box.HasCSSClass("sender-avatar") {
		t.Fatalf("sender avatar style=%v classes missing", s.style)
	}
	sized := newSizedSenderAvatar(env.c, 16, 16)
	if sized.style != avatarWhatsApp || sized.size != 16 || !sized.box.HasCSSClass("sender-avatar") || !sized.box.HasCSSClass("avatar-wa") {
		t.Fatalf("sized sender avatar style=%v size=%d", sized.style, sized.size)
	}
	classic := NewAvatar(env.c, "alice@s.whatsapp.net", "Alice", 40)
	if classic.style != avatarPerID || classic.box.HasCSSClass("avatar-wa") || !classic.box.HasCSSClass("avatar") {
		t.Fatalf("classic avatar style=%v", classic.style)
	}
	wa := newWhatsAppAvatar(env.c, "alice@s.whatsapp.net", "Alice", 28)
	if wa.style != avatarWhatsApp || !wa.box.HasCSSClass("avatar-wa") {
		t.Fatalf("WhatsApp avatar style=%v", wa.style)
	}

	alice := "alice@s.whatsapp.net"
	s.set(alice, "Alice")
	s.setLabel("Alice")
	if s.id != alice || s.name != "Alice" {
		t.Fatalf("sender avatar %q/%q", s.id, s.name)
	}
	if s.root.TooltipText() != "Alice" || !gtk.TestAccessibleHasProperty(s.root, gtk.AccessiblePropertyLabel) {
		t.Fatalf("sender avatar label tooltip=%q accessible=%v", s.root.TooltipText(), gtk.TestAccessibleHasProperty(s.root, gtk.AccessiblePropertyLabel))
	}

	v := env.v
	v.buildTypingBubble()
	for i, a := range v.typingAvatars {
		if a == nil || a.style != avatarWhatsApp || !a.box.HasCSSClass("avatar-wa") {
			t.Fatalf("typing avatar %d style=%v", i, a)
		}
	}
	v.setTypingAvatars([]string{alice, "bob@s.whatsapp.net"})
	for i, want := range []struct{ id, name string }{
		{alice, "Alice"},
		{"bob@s.whatsapp.net", "Bob"},
	} {
		a := v.typingAvatars[i]
		if a.id != want.id || a.name != want.name || a.box.TooltipText() != want.name ||
			!gtk.TestAccessibleHasProperty(a.box, gtk.AccessiblePropertyLabel) || !a.box.Visible() {
			t.Errorf("typing avatar %d: id=%q name=%q tip=%q accessible=%v visible=%v",
				i, a.id, a.name, a.box.TooltipText(), gtk.TestAccessibleHasProperty(a.box, gtk.AccessiblePropertyLabel), a.box.Visible())
		}
	}
}

// TestSenderAvatarPictureLifecycle covers loading and refreshing a sender
// avatar's picture: keeping it on same-contact rebinds, replacing it in
// place on Reload, falling back to initials when removed, clearing on
// invalidate, and discarding a load that finished after retargeting.
func TestSenderAvatarPictureLifecycle(t *testing.T) {
	testUI(t)
	dir := t.TempDir()
	red := writeColorPNG(t, dir, "red.png", 8, 8, avatarRed)
	blue := writeColorPNG(t, dir, "blue.png", 8, 8, avatarBlue)
	green := writeColorPNG(t, dir, "green.png", 8, 8, avatarGreen)
	const alice = "alice@s.whatsapp.net"

	b := &senderAvatarBackend{}
	chat := model.Chat{ID: "grp@g.us", Kind: model.ChatGroup, Name: "Group"}
	env := newAvatarTestEnv(t, b, chat, map[string]string{alice: "Alice"})

	s := newSenderAvatar(env.c)
	if s.id != "" || s.image != nil || !s.initials.Visible() || b.totalCalls() != 0 {
		t.Fatalf("new avatar id=%q image=%v initials=%v calls=%d", s.id, s.image, s.initials.Visible(), b.totalCalls())
	}

	b.setPath(alice, red)
	s.set(alice, "Alice")
	s.setLabel("Alice")
	gen0 := s.gen
	env.expectAvatarColor("initial sender picture", s.Avatar, avatarRed)
	if s.id != alice || s.name != "Alice" || s.initials.Visible() || b.count(alice) != 1 {
		t.Fatalf("loaded sender avatar id=%q name=%q initials=%v calls=%d", s.id, s.name, s.initials.Visible(), b.count(alice))
	}
	shown := s.image

	// Same JID and name: no reload and no gen bump.
	s.set(alice, "Alice")
	if s.gen != gen0 || b.count(alice) != 1 || s.image != shown {
		t.Fatalf("same rebind reloaded: gen %d->%d calls=%d sameImage=%v", gen0, s.gen, b.count(alice), s.image == shown)
	}
	// Same JID, new name: redraws initials only, keeping the picture.
	s.set(alice, "Alice B")
	if s.gen != gen0 || s.name != "Alice B" || b.count(alice) != 1 || s.image != shown {
		t.Fatalf("name change reloaded: gen %d->%d name=%q calls=%d", gen0, s.gen, s.name, b.count(alice))
	}
	s.setLabel("Alice B")

	// Reload keeps the old picture until the new one is decoded, then swaps
	// the texture in the same image widget.
	b.setPath(alice, blue)
	prevGen := s.gen
	s.Reload()
	if s.gen != prevGen+1 || s.image != shown || s.initials.Visible() {
		t.Fatalf("reload flashed or did not bump gen: gen %d->%d sameImage=%v initials=%v",
			prevGen, s.gen, s.image == shown, s.initials.Visible())
	}
	env.expectAvatarColor("reloaded sender picture", s.Avatar, avatarBlue)
	if s.image != shown || s.initials.Visible() || b.count(alice) != 2 {
		t.Fatalf("reload replaced widget or flashed: sameImage=%v initials=%v calls=%d", s.image == shown, s.initials.Visible(), b.count(alice))
	}

	// Removed picture: the old one stays until the lookup says it is gone,
	// then the initials come back.
	b.setPath(alice, "")
	prevGen = s.gen
	s.Reload()
	if s.gen != prevGen+1 || s.image != shown {
		t.Fatalf("removed-picture reload changed image before outcome: gen %d->%d sameImage=%v", prevGen, s.gen, s.image == shown)
	}
	env.runUntil("removed sender picture falls back to initials", func() bool { return s.image == nil })
	if !s.initials.Visible() || s.id != alice || s.name != "Alice B" || b.count(alice) != 3 {
		t.Fatalf("after removal id=%q name=%q initials=%v calls=%d", s.id, s.name, s.initials.Visible(), b.count(alice))
	}

	// Invalidate forgets the contact, picture and label; a later bind of the
	// same JID loads the current picture again instead of skipping it.
	b.setPath(alice, green)
	prevGen = s.gen
	s.invalidate()
	if s.gen != prevGen+1 || s.id != "" || s.name != "" || s.px != 0 || s.image != nil ||
		!s.initials.Visible() || s.root.TooltipText() != "" {
		t.Fatalf("invalidated avatar gen %d->%d id=%q name=%q px=%d image=%v initials=%v tip=%q",
			prevGen, s.gen, s.id, s.name, s.px, s.image, s.initials.Visible(), s.root.TooltipText())
	}
	s.set(alice, "Alice")
	if s.gen != prevGen+2 || s.id != alice || s.name != "Alice" {
		t.Fatalf("bind after invalidate gen %d->%d id=%q name=%q", prevGen, s.gen, s.id, s.name)
	}
	env.expectAvatarColor("picture reloaded after invalidate", s.Avatar, avatarGreen)
	if b.count(alice) != 4 {
		t.Fatalf("calls after invalidate = %d, want 4", b.count(alice))
	}

	// A load that completes after the avatar was retargeted is discarded.
	b2 := &senderAvatarBackend{}
	env2 := newAvatarTestEnv(t, b2, chat, map[string]string{alice: "Alice", "bob@s.whatsapp.net": "Bob"})
	b2.setPath(alice, red)
	s2 := newSenderAvatar(env2.c)
	entered, release := b2.gateNext(alice)
	defer release()
	s2.set(alice, "Alice")
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("alice avatar load did not start")
	}
	s2.set("bob@s.whatsapp.net", "Bob")
	release()
	env2.q.runOne(t) // the stale alice texture callback
	if s2.id != "bob@s.whatsapp.net" || s2.name != "Bob" || s2.image != nil || !s2.initials.Visible() {
		t.Fatalf("stale alice load applied: id=%q name=%q image=%v initials=%v",
			s2.id, s2.name, s2.image, s2.initials.Visible())
	}
}

// TestChatViewPictureChangedFansOutSenderAvatars covers EventPictureUpdate
// fan-out: the open header, typing avatars, visible and hidden group sender
// avatars, recycled announcement headers, pooled rows (deduplicated), and
// not released rows or other contacts; released rows clear their avatar and
// load the current picture on rebind.
func TestChatViewPictureChangedFansOutSenderAvatars(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	dir := t.TempDir()
	red := writeColorPNG(t, dir, "red.png", 8, 8, avatarRed)
	blue := writeColorPNG(t, dir, "blue.png", 8, 8, avatarBlue)
	const alice = "alice@s.whatsapp.net"
	const bob = "bob@s.whatsapp.net"

	b := &senderAvatarBackend{}
	chat := model.Chat{ID: "grp@g.us", Kind: model.ChatGroup, Name: "Group"}
	env := newAvatarTestEnv(t, b, chat, map[string]string{alice: "Alice", bob: "Bob"})
	v := env.v
	v.avatar = NewAvatar(env.c, chat.ID, chat.Name, 40)
	v.buildTypingBubble()
	v.setTypingAvatars([]string{alice, bob})

	text := func(id, sender, name string) model.Message {
		return model.Message{ID: id, ChatID: chat.ID, SenderID: sender, SenderName: name, Kind: model.KindText, Text: "hi", At: extT0}
	}

	gutter := env.row()
	gutter.bind(msgRow(text("g1", alice, "Alice")), true)
	if gutter.avatar == nil || gutter.avatar.id != alice || gutter.avatar.name != "Alice" || !gutter.avatar.root.Visible() {
		t.Fatalf("gutter avatar %+v", gutter.avatar)
	}
	if !gutter.avatar.box.HasCSSClass("sender-avatar") || !gutter.avatar.box.HasCSSClass("avatar-wa") ||
		gutter.avatar.style != avatarWhatsApp || gutter.avatar.root.TooltipText() != "Alice" ||
		!gtk.TestAccessibleHasProperty(gutter.avatar.root, gtk.AccessiblePropertyLabel) {
		t.Fatalf("gutter avatar style/label: classes=%v style=%v tip=%q accessible=%v",
			gutter.avatar.box.HasCSSClass("sender-avatar"), gutter.avatar.style, gutter.avatar.root.TooltipText(),
			gtk.TestAccessibleHasProperty(gutter.avatar.root, gtk.AccessiblePropertyLabel))
	}

	recycled := env.row()
	recycled.bind(msgRow(text("r1", alice, "Alice")), true)
	if recycled.avatar == nil || recycled.avatar.id != alice {
		t.Fatal("recycled row has no alice avatar")
	}
	r2 := msgRow(text("r2", alice, "Alice"))
	r2.FirstInGroup = false
	recycled.bind(r2, true)
	if recycled.avatar.id != alice || recycled.avatar.root.Visible() {
		t.Fatal("recycled row should hide but retain alice's avatar")
	}

	ann := model.Chat{ID: "ann@g.us", Kind: model.ChatGroup, IsDefaultSub: true, ParentJID: "par@g.us", Name: "Announcements"}
	annRow := env.rowFor(ann)
	annMsg := text("a1", alice, "Alice")
	annMsg.ChatID = ann.ID
	annRow.bind(msgRow(annMsg), true)
	if annRow.annAvatar == nil || annRow.annAvatar.id != alice || annRow.annAvatar.name != "Alice" || !annRow.annHeader.Visible() {
		t.Fatal("announcement header has no alice avatar")
	}
	annOwn := model.Message{ID: "a2", ChatID: ann.ID, Kind: model.KindText, Text: "mine", FromMe: true, At: extT0}
	annRow.bind(msgRow(annOwn), true)
	if annRow.annHeader.Visible() || annRow.annAvatar.id != alice {
		t.Fatal("hidden announcement header should retain alice's avatar")
	}

	pooled := env.row()
	pooled.bind(msgRow(text("p1", alice, "Alice")), true)
	dup := env.row()
	dup.bind(msgRow(text("d1", alice, "Alice")), true)

	released := env.row()
	released.bind(msgRow(text("x1", alice, "Alice")), true)
	released.release()
	if released.avatar == nil || released.avatar.id != "" || released.avatar.root.TooltipText() != "" || released.avatar.image != nil {
		t.Fatal("released row retained avatar state")
	}

	bobRow := env.row()
	bobRow.bind(msgRow(text("b1", bob, "Bob")), true)
	if bobRow.avatar == nil || bobRow.avatar.id != bob {
		t.Fatal("bob row has no bob avatar")
	}

	v.bound["gutter"] = gutter
	v.bound["recycled"] = recycled
	v.bound["ann"] = annRow
	v.bound["dup"] = dup
	v.bound["released"] = released
	v.bound["bob"] = bobRow
	v.items[uintptr(1)] = pooled
	v.items[uintptr(2)] = dup
	v.items[uintptr(3)] = released

	// Let the initial (empty-path) loads run so the next paths only affect
	// the picture-update reloads.
	env.runUntil("initial avatar lookups", func() bool {
		return b.count(alice) == 7 && b.count(bob) == 2 && b.count(chat.ID) == 1
	})
	gens := []*Avatar{
		v.avatar,
		v.typingAvatars[0], v.typingAvatars[1],
		gutter.avatar.Avatar, recycled.avatar.Avatar, annRow.annAvatar.Avatar,
		pooled.avatar.Avatar, dup.avatar.Avatar, released.avatar.Avatar, bobRow.avatar.Avatar,
	}
	before := make([]int, len(gens))
	for i, a := range gens {
		before[i] = a.gen
	}

	b.setPath(alice, red)
	v.pictureChanged(alice)

	wantDelta := map[string]int{
		"header":       0,
		"typingAlice":  1,
		"typingBob":    0,
		"gutter":       1,
		"recycled":     1,
		"announcement": 1,
		"pooled":       1,
		"dup":          1,
		"released":     0,
		"bob":          0,
	}
	names := []string{"header", "typingAlice", "typingBob", "gutter", "recycled", "announcement", "pooled", "dup", "released", "bob"}
	for i, name := range names {
		if got := gens[i].gen - before[i]; got != wantDelta[name] {
			t.Errorf("%s reload delta = %d, want %d", name, got, wantDelta[name])
		}
	}
	if b.count(bob) != 2 || b.count(chat.ID) != 1 {
		t.Errorf("unrelated lookups: bob=%d header=%d", b.count(bob), b.count(chat.ID))
	}

	// The six alice reloads (typing + five rows) post one picture each.
	env.runPosts(6)
	for _, tc := range []struct {
		name string
		a    *Avatar
	}{
		{"typing", v.typingAvatars[0]},
		{"gutter", gutter.avatar.Avatar},
		{"recycled", recycled.avatar.Avatar},
		{"announcement", annRow.annAvatar.Avatar},
		{"pooled", pooled.avatar.Avatar},
		{"dup", dup.avatar.Avatar},
	} {
		expectAvatarColor(t, tc.name, tc.a, avatarRed)
	}

	// Rebinding a released row reloads the current picture instead of
	// keeping stale state.
	b.setPath(alice, blue)
	released.bind(msgRow(text("x2", alice, "Alice")), true)
	if released.avatar.id != alice || released.avatar.name != "Alice" || released.avatar.root.TooltipText() != "Alice" || !released.avatar.root.Visible() {
		t.Fatalf("rebound released row id=%q name=%q tip=%q visible=%v",
			released.avatar.id, released.avatar.name, released.avatar.root.TooltipText(), released.avatar.root.Visible())
	}
	env.runPosts(1)
	expectAvatarColor(t, "rebound released row", released.avatar.Avatar, avatarBlue)

	// Releasing rows clears the sender and announcement avatars.
	gutter.release()
	if gutter.avatar.id != "" || gutter.avatar.name != "" || gutter.avatar.image != nil ||
		!gutter.avatar.initials.Visible() || gutter.avatar.root.TooltipText() != "" {
		t.Fatal("gutter release kept sender avatar state")
	}
	annRow.release()
	if annRow.annAvatar.id != "" || annRow.annAvatar.name != "" || annRow.annAvatar.image != nil ||
		!annRow.annAvatar.initials.Visible() || annRow.annAvatar.root.TooltipText() != "" {
		t.Fatal("announcement release kept sender avatar state")
	}
}

// TestPollVoterAvatars covers poll voter avatars: WhatsApp styling, names,
// labels, picture-update reload, clearing on unbind, and reloading on a
// later bind.
func TestPollVoterAvatars(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	registerPollExtensions()
	dir := t.TempDir()
	red := writeColorPNG(t, dir, "red.png", 8, 8, avatarRed)
	blue := writeColorPNG(t, dir, "blue.png", 8, 8, avatarBlue)
	const alice = "alice@s.whatsapp.net"
	const bob = "bob@s.whatsapp.net"

	b := &senderAvatarBackend{}
	chat := model.Chat{ID: "grp@g.us", Kind: model.ChatGroup, Name: "Group"}
	env := newAvatarTestEnv(t, b, chat, map[string]string{alice: "Alice", bob: "Bob"})
	row := env.row()
	env.v.bound["p1"] = row

	m := pollTestMsg("p1", 1,
		pollTestVote(alice, false, "Goa"),
		pollTestVote(bob, false, "Goa"),
	)
	row.bind(msgRow(m), true)
	p := pollTestPart(row)
	if p == nil || len(p.rows) == 0 || len(p.rows[0].avs) != 2 {
		t.Fatalf("poll voter avatars not created: %+v", p)
	}
	av := p.rows[0].avs
	for i, want := range []struct{ id, name string }{{alice, "Alice"}, {bob, "Bob"}} {
		a := av[i]
		if a.id != want.id || a.name != want.name || a.style != avatarWhatsApp ||
			!a.box.HasCSSClass("sender-avatar") || !a.box.HasCSSClass("avatar-wa") || !a.box.HasCSSClass("poll-voter-avatar") ||
			a.root.TooltipText() != want.name || !gtk.TestAccessibleHasProperty(a.root, gtk.AccessiblePropertyLabel) {
			t.Errorf("voter %d: id=%q name=%q style=%v classes=%v/%v/%v tip=%q accessible=%v",
				i, a.id, a.name, a.style, a.box.HasCSSClass("sender-avatar"), a.box.HasCSSClass("avatar-wa"),
				a.box.HasCSSClass("poll-voter-avatar"), a.root.TooltipText(),
				gtk.TestAccessibleHasProperty(a.root, gtk.AccessiblePropertyLabel))
		}
	}
	env.runUntil("initial voter lookups", func() bool { return b.count(alice) == 1 && b.count(bob) == 1 })
	ga, gb := av[0].gen, av[1].gen

	b.setPath(alice, red)
	env.v.pictureChanged(alice)
	if av[0].gen != ga+1 || av[1].gen != gb {
		t.Fatalf("alice fan-out gens %d->%d bob %d->%d", ga, av[0].gen, gb, av[1].gen)
	}
	env.runPosts(1)
	expectAvatarColor(t, "alice voter avatar", av[0].Avatar, avatarRed)
	if av[1].image != nil || !av[1].initials.Visible() {
		t.Fatal("bob voter avatar changed on alice's picture update")
	}

	b.setPath(bob, blue)
	env.v.pictureChanged(bob)
	if av[0].gen != ga+1 || av[1].gen != gb+1 {
		t.Fatalf("bob fan-out gens alice %d bob %d->%d", av[0].gen, gb, av[1].gen)
	}
	env.runPosts(1)
	expectAvatarColor(t, "bob voter avatar", av[1].Avatar, avatarBlue)

	row.release()
	for i, a := range av {
		if a.id != "" || a.name != "" || a.image != nil || !a.initials.Visible() || a.root.TooltipText() != "" {
			t.Errorf("voter %d after unbind: id=%q name=%q image=%v initials=%v tip=%q",
				i, a.id, a.name, a.image, a.initials.Visible(), a.root.TooltipText())
		}
	}

	// A later bind loads both pictures again.
	row.bind(msgRow(m), true)
	p2 := pollTestPart(row)
	if p2 == nil || len(p2.rows[0].avs) != 2 {
		t.Fatal("poll voter avatars missing after rebind")
	}
	av = p2.rows[0].avs
	if av[0].id != alice || av[0].root.TooltipText() != "Alice" || av[1].id != bob || av[1].root.TooltipText() != "Bob" {
		t.Fatalf("voter avatars after rebind %q/%q %q/%q", av[0].id, av[0].root.TooltipText(), av[1].id, av[1].root.TooltipText())
	}
	env.runPosts(2)
	expectAvatarColor(t, "alice voter avatar after rebind", av[0].Avatar, avatarRed)
	expectAvatarColor(t, "bob voter avatar after rebind", av[1].Avatar, avatarBlue)
}

// TestVoiceSenderAvatar covers voice-note sender avatars: WhatsApp styling
// and labels, initial picture load, picture-update reload for the matching
// sender only, clearing on unbind, and reloading on rebind.
func TestVoiceSenderAvatar(t *testing.T) {
	testUI(t)
	registerPlayerForTest(t)
	stubStreams(t, nil)
	dir := t.TempDir()
	red := writeColorPNG(t, dir, "red.png", 8, 8, avatarRed)
	blue := writeColorPNG(t, dir, "blue.png", 8, 8, avatarBlue)
	green := writeColorPNG(t, dir, "green.png", 8, 8, avatarGreen)
	const alice = "alice@s.whatsapp.net"
	const bob = "bob@s.whatsapp.net"

	b := &senderAvatarBackend{}
	chat := model.Chat{ID: alice, Kind: model.ChatDirect, Name: "Alice"}
	env := newAvatarTestEnv(t, b, chat, map[string]string{alice: "Alice", bob: "Bob"})
	row := env.row()
	defer row.release()

	m := audioMsg("v1", "/a.wav", true, 4*time.Second, model.MediaReady)
	m.ChatID, m.SenderID, m.FromMe, m.At = chat.ID, "", false, extT0

	b.setPath(alice, red)
	row.bind(msgRow(m), false)
	a, ok := row.parts.slots[SlotContent].parts["media.audio"].(*audioPart)
	if !ok || a == nil {
		t.Fatal("audio part not created")
	}
	if a.avatar == nil || a.avatar.id != alice || a.avatar.name != "Alice" ||
		a.avatar.style != avatarWhatsApp || !a.avatar.box.HasCSSClass("sender-avatar") || !a.avatar.box.HasCSSClass("avatar-wa") ||
		a.avatar.root.TooltipText() != "Alice" || !gtk.TestAccessibleHasProperty(a.avatar.root, gtk.AccessiblePropertyLabel) {
		t.Fatalf("voice avatar id=%q name=%q style=%v tip=%q accessible=%v",
			a.avatar.id, a.avatar.name, a.avatar.style, a.avatar.root.TooltipText(),
			gtk.TestAccessibleHasProperty(a.avatar.root, gtk.AccessiblePropertyLabel))
	}
	env.expectAvatarColor("voice sender picture", a.avatar.Avatar, avatarRed)
	if !a.portrait.Visible() || b.count(alice) != 1 {
		t.Fatalf("voice portrait visible=%v calls=%d", a.portrait.Visible(), b.count(alice))
	}
	gen0 := a.avatar.gen
	shown := a.avatar.image

	b.setPath(alice, blue)
	row.reloadAvatar(alice)
	if a.avatar.gen != gen0+1 || a.avatar.image != shown || a.avatar.initials.Visible() {
		t.Fatalf("voice reload gen %d->%d sameImage=%v initials=%v",
			gen0, a.avatar.gen, a.avatar.image == shown, a.avatar.initials.Visible())
	}
	env.expectAvatarColor("reloaded voice sender picture", a.avatar.Avatar, avatarBlue)
	if b.count(alice) != 2 {
		t.Fatalf("voice reload calls = %d, want 2", b.count(alice))
	}

	gen1 := a.avatar.gen
	row.reloadAvatar(bob)
	if a.avatar.gen != gen1 || b.count(bob) != 0 {
		t.Fatalf("unrelated voice reload: gen %d->%d bobCalls=%d", gen1, a.avatar.gen, b.count(bob))
	}
	expectAvatarColor(t, "voice picture after unrelated reload", a.avatar.Avatar, avatarBlue)

	row.release()
	if a.avatar.id != "" || a.avatar.name != "" || a.avatar.image != nil || !a.avatar.initials.Visible() ||
		a.avatar.root.TooltipText() != "" {
		t.Fatalf("voice unbind kept avatar state: id=%q name=%q image=%v initials=%v tip=%q",
			a.avatar.id, a.avatar.name, a.avatar.image, a.avatar.initials.Visible(), a.avatar.root.TooltipText())
	}

	b.setPath(alice, green)
	row.bind(msgRow(m), false)
	if a.avatar.id != alice || a.avatar.name != "Alice" || a.avatar.root.TooltipText() != "Alice" {
		t.Fatalf("voice rebind avatar id=%q name=%q tip=%q", a.avatar.id, a.avatar.name, a.avatar.root.TooltipText())
	}
	env.expectAvatarColor("voice picture after rebind", a.avatar.Avatar, avatarGreen)
	if b.count(alice) != 3 {
		t.Fatalf("voice rebind calls = %d, want 3", b.count(alice))
	}
}

// TestSenderAvatarNameUpdateAfterAsyncResolve covers async sender-name
// resolution for voice-note and poll voter avatars. When Host.Name does
// not yet know a JID at bind time (the avatar shows fallback initials,
// tooltip and accessible label), the name should update after the
// background lookup completes and bumps the names generation.
func TestSenderAvatarNameUpdateAfterAsyncResolve(t *testing.T) {
	testUI(t)
	// registerPlayerForTest calls isolateExtensions internally, and
	// registerPollExtensions must follow it.
	registerPlayerForTest(t)
	registerPollExtensions()
	stubStreams(t, nil)

	const unknownJID = "unknown@s.whatsapp.net"
	chat := model.Chat{ID: "grp@g.us", Kind: model.ChatGroup, Name: "Group"}
	// Start with no contact name — the JID is unknown at bind time.
	env := newAvatarTestEnv(t, &senderAvatarBackend{}, chat, nil)
	row := env.row()
	defer row.release()

	// ----- Voice note: unknown sender name, avatar shows fallback -----
	vm := audioMsg("v-unknown", "/a.wav", true, 4*time.Second, model.MediaReady)
	vm.ChatID = chat.ID
	vm.SenderID = unknownJID
	vm.SenderName = "" // no cached sender name either
	vm.FromMe = false

	row.bind(msgRow(vm), true)
	a, ok := row.parts.slots[SlotContent].parts["media.audio"].(*audioPart)
	if !ok || a == nil {
		t.Fatal("audio part not created")
	}

	// Without a known name, the avatar shows fallback initials and the
	// "~ Unknown" label (senderName("")).
	if a.avatar.name != "" {
		t.Fatalf("voice avatar name should be empty before resolve, got %q", a.avatar.name)
	}
	fallbackLabel := a.avatar.root.TooltipText()
	wantFallback := "~ Unknown"
	if fallbackLabel != wantFallback {
		t.Fatalf("voice avatar fallback label before resolve: got %q, want %q", fallbackLabel, wantFallback)
	}
	if !gtk.TestAccessibleHasProperty(a.avatar.root, gtk.AccessiblePropertyLabel) {
		t.Fatal("voice avatar should have an accessible label before resolve")
	}

	// ----- Poll: unknown voter name, avatar shows JID fallback -----
	pm := pollTestMsg("poll-unknown", 1, pollTestVote(unknownJID, false, "Goa"))
	row.bind(msgRow(pm), true)
	p := pollTestPart(row)
	if p == nil || len(p.rows) == 0 || len(p.rows[0].avs) == 0 {
		t.Fatal("poll voter avatar not created")
	}
	pollAv := p.rows[0].avs[0]
	wantPollFallback := "unknown"
	if pollAv.name != wantPollFallback {
		t.Fatalf("poll voter name before resolve: got %q, want %q (JID fallback)", pollAv.name, wantPollFallback)
	}
	fallbackPollLabel := pollAv.root.TooltipText()
	if fallbackPollLabel != wantPollFallback {
		t.Fatalf("poll voter tooltip before resolve: got %q, want %q", fallbackPollLabel, wantPollFallback)
	}
	if !gtk.TestAccessibleHasProperty(pollAv.root, gtk.AccessiblePropertyLabel) {
		t.Fatal("poll voter avatar should have an accessible label before resolve")
	}

	// ----- Async resolve completes: name arrives -----
	resolvedName := "Alice Johnson"
	env.v.ctl.contactNames = map[string]string{unknownJID: resolvedName}
	env.v.ctl.namesGen++
	// Re-bind the voice row — the new namesGen makes sameBinding detect a
	// change and rebindNames calls Bind on parts with UsesNames.
	row.bind(msgRow(vm), true)

	// Voice avatar should now show the resolved name.
	if a.avatar.name != resolvedName {
		t.Fatalf("voice avatar name after resolve: got %q, want %q", a.avatar.name, resolvedName)
	}
	if a.avatar.root.TooltipText() != resolvedName {
		t.Fatalf("voice avatar tooltip after resolve: got %q, want %q", a.avatar.root.TooltipText(), resolvedName)
	}
	if !gtk.TestAccessibleHasProperty(a.avatar.root, gtk.AccessiblePropertyLabel) {
		t.Fatal("voice avatar should have accessible label after resolve")
	}

	// Re-bind the poll row.
	row.bind(msgRow(pm), true)
	pollAv2 := p.rows[0].avs[0]
	if pollAv2.name != resolvedName {
		t.Fatalf("poll voter name after resolve: got %q, want %q", pollAv2.name, resolvedName)
	}
	if pollAv2.root.TooltipText() != resolvedName {
		t.Fatalf("poll voter tooltip after resolve: got %q, want %q", pollAv2.root.TooltipText(), resolvedName)
	}
	if !gtk.TestAccessibleHasProperty(pollAv2.root, gtk.AccessiblePropertyLabel) {
		t.Fatal("poll voter should have accessible label after resolve")
	}
}
