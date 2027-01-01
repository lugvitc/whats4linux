// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"bytes"
	"context"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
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

var (
	avatarRed   = color.NRGBA{R: 255, G: 0, B: 0, A: 255}
	avatarBlue  = color.NRGBA{R: 0, G: 0, B: 255, A: 255}
	avatarGreen = color.NRGBA{R: 0, G: 255, B: 0, A: 255}
)

const (
	refreshAda = "15550100001@s.whatsapp.net"
	refreshBen = "15550100002@s.whatsapp.net"
	refreshLID = "99900011122@lid"
)

// refreshView is an open group whose pictures come from b, without the list
// view: rows are added by hand.
func refreshView(t *testing.T, b model.Backend) *ChatView {
	t.Helper()
	c := mediaContext(b)
	chat := model.Chat{ID: "grp@g.us", Kind: model.ChatGroup, Name: "Group"}
	v := &ChatView{c: c, ctl: &chatController{c: c, chat: chat, isOpen: true},
		items: map[uintptr]*timelineRow{}, bound: map[string]*timelineRow{}}
	v.avatar = NewAvatar(c, "", "", 40)
	v.buildTypingBubble()
	c.h = &Host{c: c, chat: v}
	return v
}

// refreshRow is a new row of v showing m.
func refreshRow(v *ChatView, m model.Message) *timelineRow {
	w := newTimelineRow(v.c)
	w.names = v.ctl.nameOf
	w.chat = func() model.Chat { return v.ctl.chat }
	w.bind(msgRow(m), true)
	v.items[uintptr(len(v.items)+1)] = w
	v.bound[w.key] = w
	return w
}

// refreshName makes jid known as name, as after a background lookup.
func refreshName(v *ChatView, jid, name string) {
	names := map[string]string{jid: name}
	for k, n := range v.ctl.contactNames {
		if k != jid {
			names[k] = n
		}
	}
	v.ctl.contactNames = names
	v.ctl.namesGen++
}

func refreshText(id, sender string) model.Message {
	return model.Message{ID: id, ChatID: "grp@g.us", SenderID: sender, Kind: model.KindText, Text: "hi", At: extT0}
}

func refreshVoice(id, sender, path string, d time.Duration) model.Message {
	m := audioMsg(id, path, true, d, model.MediaReady)
	m.ChatID, m.SenderID, m.At = "grp@g.us", sender, extT0
	return m
}

func refreshAudioPart(w *timelineRow) *audioPart {
	a, _ := w.parts.slots[SlotContent].parts["media.audio"].(*audioPart)
	return a
}

// TestPictureChangeReachesMessages: a picture that arrives, changes or goes
// while its owner's messages are on screen does so there, with one lookup for
// each avatar and none for other people. The old one stays until then.
func TestPictureChangeReachesMessages(t *testing.T) {
	testUI(t)
	registerPlayerForTest(t)
	registerPollExtensions()
	dir := t.TempDir()
	red, blue := writeColorPNG(t, dir, "red.png", 8, 8, avatarRed), writeColorPNG(t, dir, "blue.png", 8, 8, avatarBlue)
	for _, jid := range []string{refreshAda, refreshLID} { // of a LID the phone number is not known
		b := &senderAvatarBackend{}
		v := refreshView(t, b)
		text := refreshRow(v, refreshText("t", jid))
		voice := refreshRow(v, refreshVoice("v", jid, "/a.wav", time.Second))
		poll := refreshRow(v, pollTestMsg("p", 1, pollTestVote(jid, false, "Goa")))
		other := refreshRow(v, refreshText("o", refreshBen))
		v.ctl.chat.IsDefaultSub = true
		announcement := refreshRow(v, refreshText("a", jid))
		v.setTypingAvatars([]string{jid, refreshBen})
		shown := map[string]*Avatar{"text": text.avatar.Avatar, "voice note": refreshAudioPart(voice).avatar.Avatar,
			"poll": pollTestPart(poll).rows[0].avs[0].Avatar, "announcement": announcement.annAvatar.Avatar, "typing": v.typingAvatars[0]}
		lookups, others := len(shown), 2
		pumpUntil(t, "first lookups", func() bool { return b.count(jid) == lookups && b.count(refreshBen) == others })
		pumpFor(20 * time.Millisecond)

		before := ""
		for _, step := range []struct{ path, want string }{{red, "red"}, {blue, "blue"}, {"", ""}} {
			b.setPath(jid, step.path)
			v.pictureChanged(jid)
			for where, a := range shown {
				if got := refreshColor(a); got != before {
					t.Errorf("%s, %s: shows %q before the new picture is there, want %q", jid, where, got, before)
				}
			}
			for where, a := range shown {
				pumpUntil(t, jid+", "+where+": picture "+step.want, func() bool { return refreshColor(a) == step.want })
			}
			before = step.want
			if lookups += len(shown); b.count(jid) != lookups {
				t.Errorf("%s: %d lookups, want %d", jid, b.count(jid), lookups)
			}
		}
		if b.count(refreshBen) != others || other.avatar.image != nil {
			t.Error("another person's picture was looked up again")
		}
	}
}

// TestPictureOfRecycledRow: a row that is not on screen when a picture
// changes shows the new one when it is next used, and a row never shows the
// picture of the message it held before, not even until its own arrives.
func TestPictureOfRecycledRow(t *testing.T) {
	testUI(t)
	registerPlayerForTest(t)
	dir := t.TempDir()
	b := &senderAvatarBackend{}
	b.setPath(refreshAda, writeColorPNG(t, dir, "red.png", 8, 8, avatarRed))
	b.setPath(refreshBen, writeColorPNG(t, dir, "green.png", 8, 8, avatarGreen))
	v := refreshView(t, b)
	has := func(a *senderAvatar, want string) func() bool {
		return func() bool { return refreshColor(a.Avatar) == want }
	}
	for _, kind := range []struct {
		name string
		msg  func(id, sender string) model.Message
		av   func(w *timelineRow) *senderAvatar
	}{
		{"text", refreshText, func(w *timelineRow) *senderAvatar { return w.avatar }},
		{"voice note", func(id, sender string) model.Message { return refreshVoice(id, sender, "/"+id+".wav", time.Second) },
			func(w *timelineRow) *senderAvatar { return refreshAudioPart(w).avatar }},
	} {
		b.setPath(refreshAda, writeColorPNG(t, dir, kind.name+"-red.png", 8, 8, avatarRed))
		w := refreshRow(v, kind.msg("m1", refreshAda))
		pumpUntil(t, kind.name+": first picture", has(kind.av(w), "red"))

		// Scrolled off, the picture changes, scrolled back.
		w.release()
		b.setPath(refreshAda, writeColorPNG(t, dir, kind.name+"-blue.png", 8, 8, avatarBlue))
		v.pictureChanged(refreshAda)
		w.bind(msgRow(kind.msg("m1", refreshAda)), true)
		pumpUntil(t, kind.name+": changed picture", has(kind.av(w), "blue"))

		// Recycled for another sender: nothing of the first one is left, and a
		// late answer for the first does not show.
		entered, release := b.gateNext(refreshAda)
		v.pictureChanged(refreshAda)
		<-entered
		w.release()
		w.bind(msgRow(kind.msg("m2", refreshBen)), true)
		if c := refreshColor(kind.av(w).Avatar); c != "" {
			t.Errorf("%s: recycled row shows a %s picture before its own", kind.name, c)
		}
		pumpUntil(t, kind.name+": own picture", has(kind.av(w), "green"))
		release()
		for end := time.Now().Add(50 * time.Millisecond); time.Now().Before(end); {
			pumpFor(time.Millisecond)
			if c := refreshColor(kind.av(w).Avatar); c != "green" {
				t.Fatalf("%s: a late picture of the sender before shows: %q", kind.name, c)
			}
		}
	}
}

// refreshColor names the colour of a's picture ("" without one).
func refreshColor(a *Avatar) string {
	c, ok := avatarColor(a)
	switch {
	case !ok:
		return ""
	case colorNear(c, avatarRed):
		return "red"
	case colorNear(c, avatarBlue):
		return "blue"
	case colorNear(c, avatarGreen):
		return "green"
	}
	return sbHex(c)
}

// TestVoiceNotePlaysOnWhileSenderChanges: a voice note that plays (faster
// than normal) or is paused half way is left alone when its sender's name or
// picture arrives: the same stream, position and speed.
func TestVoiceNotePlaysOnWhileSenderChanges(t *testing.T) {
	testUI(t)
	registerPlayerForTest(t)
	resetActive(t)
	dir := mediaTempDir(t)
	path := writeWAV(t, dir, "note.wav", 30*time.Second)
	requireMediaBackend(t, path)
	b := &senderAvatarBackend{}
	v := refreshView(t, b)
	m := refreshVoice("v", refreshAda, path, 30*time.Second)
	w := refreshRow(v, m)
	a := refreshAudioPart(w)
	defer w.release()

	open := liveStreams.Load()
	a.toggle()
	pumpWithin(t, "voice note playing", 5*time.Second, func() bool { return a.stream != nil && a.stream.Playing() && a.stream.Prepared() })
	s := a.stream
	a.cycleRate()
	a.cycleRate()
	stops := 0
	s.sigs = append(s.sigs, s.mf.NotifyProperty("playing", func() { stops++ }))
	arrive := func(name string) {
		refreshName(v, refreshAda, name)
		w.bind(msgRow(m), true)
		b.setPath(refreshAda, writeColorPNG(t, dir, name+".png", 8, 8, avatarRed))
		v.pictureChanged(refreshAda)
		pumpFor(150 * time.Millisecond)
	}
	check := func(when string, playing bool) {
		t.Helper()
		if a.stream != s || s.released || liveStreams.Load() != open+1 || a.keep.has {
			t.Fatalf("%s: another stream: same %v released %v open %d parked %v", when, a.stream == s, s.released, liveStreams.Load()-open, a.keep.has)
		}
		if s.Playing() != playing || stops != 0 {
			t.Errorf("%s: playing %v, started or stopped %d times", when, s.Playing(), stops)
		}
		if r := mediaFileRate(s.mf); r != 2 || a.speed.Label() != "2×" {
			t.Errorf("%s: speed %g, button %q; want 2", when, r, a.speed.Label())
		}
	}
	before, _ := s.Position()
	arrive("Ada")
	check("name and picture while playing", true)
	if pos, _ := s.Position(); pos < before || pos > before+5*time.Second {
		t.Errorf("position jumped from %v to %v", before, pos)
	}
	if got := a.avatar.root.TooltipText(); got != "Ada" {
		t.Errorf("sender is %q, want Ada", got)
	}

	a.toggle()
	pumpWithin(t, "paused", 5*time.Second, func() bool { return !s.Playing() })
	a.seekTo(0.5)
	pumpWithin(t, "half way", 5*time.Second, func() bool { pos, _ := s.Position(); return pos > 14*time.Second && !s.Seeking() })
	stops = 0
	before, _ = s.Position()
	arrive("Ada Lovelace")
	check("name and picture while paused", false)
	if pos, _ := s.Position(); pos != before {
		t.Errorf("paused position moved from %v to %v", before, pos)
	}
	a.toggle()
	pumpWithin(t, "playing again", 5*time.Second, s.Playing)
	stops = 0
	check("played again", true)
}

// TestVoiceNoteSeekKeptWhileNameArrives: the name of the sender does not end
// a drag of the seek bar and does not lose a position chosen before the file
// was ready.
func TestVoiceNoteSeekKeptWhileNameArrives(t *testing.T) {
	testUI(t)
	registerPlayerForTest(t)
	resetActive(t)
	stubStreams(t, nil)
	v := refreshView(t, &senderAvatarBackend{})
	m := refreshVoice("v", refreshAda, "/a.wav", 10*time.Second)
	w := refreshRow(v, m)
	a := refreshAudioPart(w)
	defer w.release()

	a.seekTo(0.25) // not prepared: waits
	refreshName(v, refreshAda, "Ada")
	w.bind(msgRow(m), true)
	if a.pending != 0.25 {
		t.Errorf("position to start from is %v, want 0.25", a.pending)
	}
	a.dragStart()
	a.changeValue(0.7)
	refreshName(v, refreshAda, "Ada L.")
	w.bind(msgRow(m), true)
	a.dragEnd()
	if a.pending != 0.7 {
		t.Errorf("released at 0.7, seeks to %v", a.pending)
	}
}

// TestPicturesStayWhileMessageChanges: a receipt for a voice note, a vote or
// a name that arrives does not take the pictures away until they are loaded
// once more.
func TestPicturesStayWhileMessageChanges(t *testing.T) {
	testUI(t)
	registerPlayerForTest(t)
	registerPollExtensions()
	red := writeColorPNG(t, t.TempDir(), "red.png", 8, 8, avatarRed)
	b := &senderAvatarBackend{}
	b.setPath(refreshAda, red)
	v := refreshView(t, b)
	v.ctl.contactNames = map[string]string{refreshAda: "Ada", refreshBen: "Ben"}

	voice := refreshVoice("v", refreshAda, "/a.wav", time.Second)
	poll := pollTestMsg("p", 1, pollTestVote(refreshAda, false, "Goa"))
	vw, pw := refreshRow(v, voice), refreshRow(v, poll)
	voiceAv, pollAv := refreshAudioPart(vw).avatar, pollTestPart(pw).rows[0].avs[0]
	pumpUntil(t, "pictures", func() bool { return voiceAv.image != nil && pollAv.image != nil })
	lookups := b.count(refreshAda)

	refreshName(v, refreshAda, "Ada L.")
	vw.bind(msgRow(voice), true)
	pw.bind(msgRow(poll), true)
	if voiceAv.image == nil || pollAv.image == nil {
		t.Errorf("a name took the picture away: voice note %v, poll %v", voiceAv.image == nil, pollAv.image == nil)
	}
	voice.Status = model.StatusPlayed
	vw.bind(msgRow(voice), true)
	poll = pollTestMsg("p", 1, pollTestVote(refreshAda, false, "Goa"), pollTestVote(refreshBen, false, "Goa"))
	pw.bind(msgRow(poll), true)
	if voiceAv.image == nil || pollAv.image == nil {
		t.Errorf("a receipt or vote took the picture away: voice note %v, poll %v", voiceAv.image == nil, pollAv.image == nil)
	}
	pumpFor(30 * time.Millisecond)
	if n := b.count(refreshAda) - lookups; n != 0 {
		t.Errorf("%d more lookups of a picture that did not change", n)
	}
}

// TestPollKeepsStateWhileNameArrives: a name that arrives while a vote is on
// its way changes neither the choice, the disabled options nor the keyboard
// focus, and the vote's answer still reaches the card.
func TestPollKeepsStateWhileNameArrives(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	registerPollExtensions()
	b := &pollRecorder{answer: make(chan error, 1)}
	v := refreshView(t, b)
	m := pollTestMsg("p", 1, pollTestVote(refreshAda, false, "Goa"))
	w := refreshRow(v, m)
	win := showInWindow(t, w.root)
	p := pollTestPart(w)
	p.viewBtn.GrabFocus()
	p.click(1)
	if p.rows[1].btn.Sensitive() || !p.rows[1].check.Visible() {
		t.Fatal("vote not on its way")
	}
	refreshName(v, refreshAda, "Ada")
	w.bind(msgRow(m), true)
	if p.rows[1].btn.Sensitive() || !p.rows[1].check.Visible() || p.rows[0].check.Visible() {
		t.Error("the name changed the vote on its way")
	}
	if f := win.Focus(); f == nil || !widgetIs(gtk.BaseWidget(f), gtk.BaseWidget(p.viewBtn)) {
		t.Error("the name took the keyboard focus")
	}
	if got := p.rows[0].avs[0].root.TooltipText(); got != "Ada" {
		t.Errorf("voter is %q, want Ada", got)
	}
	b.answer <- nil
	pumpUntil(t, "vote accepted", func() bool { return p.rows[1].btn.Sensitive() })
	if !p.rows[1].check.Visible() {
		t.Error("accepted vote not shown")
	}
}

func hexNRGBA(hex string) color.NRGBA {
	r, g, b := hexRGB(hex)
	return color.NRGBA{uint8(r*255 + 0.5), uint8(g*255 + 0.5), uint8(b*255 + 0.5), 255}
}

// avatarPainted is a's picture as on screen (a must be in a window).
func avatarPainted(t *testing.T, a *Avatar, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "avatar.png")
	pumpUntil(t, "a painted avatar", func() bool { return saveWidgetPNG(a.box, a.size, a.size, path) == nil })
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// TestSenderAvatarWithoutPicture: a sender with a name looks as in the chat
// list; one known by number only, or whose name has nothing to show, gets the
// silhouette until the name arrives.
func TestSenderAvatarWithoutPicture(t *testing.T) {
	testUI(t)
	dir := t.TempDir()
	c := mediaContext(&stubBackend{})
	s, silhouette, list := newSenderAvatar(c), newSenderAvatar(c), NewAvatar(c, refreshAda, "", senderAvatarSize)
	box := gtk.NewBox(gtk.OrientationHorizontal, 0)
	box.Append(s.root)
	box.Append(silhouette.root)
	box.Append(list.Root)
	showInWindow(t, box)
	painted := func(a *Avatar) string { return avatarPainted(t, a, dir) }
	same := func(what string, a *Avatar) {
		t.Helper()
		pumpUntil(t, what, func() bool { return painted(s.Avatar) == painted(a) })
	}
	silhouette.set(refreshBen, "")
	for _, name := range []string{"", "+1 555 010 0001", "15550100001", "(555) 010-0001", " ", "\u200e", "...", "\xff"} {
		s.set(refreshAda, "Ada")
		pumpUntil(t, "initials", func() bool { return painted(s.Avatar) != painted(silhouette.Avatar) })
		s.set(refreshAda, name)
		same("silhouette for "+strconv.Quote(name), silhouette.Avatar)
	}
	for _, name := range []string{"Ada", "ada lovelace", "王小明", "محمد علي", "🙂", "E\u0301lan", "Team 7"} {
		s.set(refreshAda, name)
		list.Update(refreshAda, name)
		pumpUntil(t, "initials of "+name, func() bool { return painted(s.Avatar) != painted(silhouette.Avatar) })
		same("the look of the chat list for "+name, list)
	}
}

// TestOwnAvatarIsSilhouette: our own voice notes and votes never show our
// initials, whatever name we have, and are labelled "You".
func TestOwnAvatarIsSilhouette(t *testing.T) {
	testUI(t)
	registerPlayerForTest(t)
	registerPollExtensions()
	v := refreshView(t, &senderAvatarBackend{})
	v.ctl.contactNames = map[string]string{refreshAda: "Ada"}
	m := refreshVoice("v", refreshAda, "/a.wav", time.Second)
	m.FromMe = true
	voice := refreshAudioPart(refreshRow(v, m)).avatar
	if c := contrastRatio(hexNRGBA(silhouetteCircleOwn), hexNRGBA("#1b8755")); voice.silhouette != silhouetteCircleOwn || c < 3 {
		t.Errorf("own voice note: figure on %s, %.2f:1", voice.silhouette, c)
	}
	vote := pollTestPart(refreshRow(v, pollTestMsg("p", 1, pollTestVote(refreshAda, true, "Goa")))).rows[0].avs[0]
	for where, a := range map[string]*senderAvatar{"voice note": voice, "vote": vote} {
		if a.id != refreshAda || a.name != "" || a.silhouette == "" || a.root.TooltipText() != "You" {
			t.Errorf("%s: id %q, name %q, label %q", where, a.id, a.name, a.root.TooltipText())
		}
	}
}
