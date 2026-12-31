// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// lookSkipped are the parts of a row that tell how a message is doing or
// show on hover only: not what the message looks like.
var lookSkipped = []string{"media-overlay", "msg-ticks", "bubble-chevron", "chevron-backing", "media-download-corner", "quick-react"}

// rowLook lists what the row shows: every visible widget with its style
// classes, place, text and whether a picture has loaded. Widgets with a
// class of skip are left out.
func rowLook(w *timelineRow, skip ...string) (look string, loaded bool) {
	skip = append(skip, lookSkipped...)
	var out strings.Builder
	loaded = true
	var walk func(x gtk.Widgetter, depth int)
	walk = func(x gtk.Widgetter, depth int) {
		b := gtk.BaseWidget(x)
		classes := slices.DeleteFunc(b.CSSClasses(), func(c string) bool {
			return c == "arriving" || c == "has-menu" || c == "highlight"
		})
		if !b.Visible() || slices.ContainsFunc(skip, func(c string) bool { return slices.Contains(classes, c) }) {
			return
		}
		slices.Sort(classes)
		fmt.Fprintf(&out, "%s%s .%s", strings.Repeat(" ", depth), b.CSSName(), strings.Join(classes, "."))
		if r, ok := b.ComputeBounds(w.row); ok {
			at := func(f float32) int { return int(math.Round(float64(f))) }
			fmt.Fprintf(&out, " %d,%d %d×%d", at(r.X()), at(r.Y()), at(r.Width()), at(r.Height()))
		}
		switch v := b.Cast().(type) {
		case *gtk.Label:
			if v.Object.Native() != w.time.Object.Native() { // the minute may end meanwhile
				fmt.Fprintf(&out, " %q", v.Text())
			}
		case *gtk.Picture:
			loaded = loaded && v.Paintable() != nil
		}
		out.WriteByte('\n')
		for c := b.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			walk(c, depth+1)
		}
	}
	walk(w.row, 0)
	return out.String(), loaded
}

// lookDiff is the first line in which two looks differ.
func lookDiff(a, b string) string {
	x, y := strings.Split(a, "\n"), strings.Split(b, "\n")
	for i := range min(len(x), len(y)) {
		if x[i] != y[i] {
			return fmt.Sprintf("line %d\n- %s\n+ %s", i, x[i], y[i])
		}
	}
	return fmt.Sprintf("%d and %d widgets", len(x), len(y))
}

// lastRow is the newest row of the open chat, nil while it is not on screen.
func lastRow(u *ui) (view.Row, *timelineRow) {
	r := u.chatView.rows[len(u.chatView.rows)-1]
	w := u.chatView.bound[r.Key]
	if w == nil || !w.row.Mapped() {
		return r, nil
	}
	return r, w
}

// eachFrame is a step that calls f right after every painted frame, when
// everything is where the user sees it, until f returns true.
func eachFrame(name string, f func(u *ui) bool) uiStep {
	started, done := false, false
	return uiStep{name, func(u *ui) bool {
		fc := gdk.BaseFrameClock(u.window.FrameClock())
		if !started {
			started = true
			var h coreglib.SignalHandle
			h = fc.ConnectAfterPaint(func() {
				if done = done || f(u); done || testFailure != "" {
					done = true
					fc.HandlerDisconnect(h)
				}
			})
		}
		fc.RequestPhase(gdk.FrameClockPhaseAfterPaint)
		return done
	}}
}

type lookCase struct {
	name      string
	files     []string
	document  bool
	stickers  bool
	voice     bool
	captions  []string
	reply     bool
	noPicture bool // nothing is drawn for the file (an unknown video)
}

// stage puts the case's files in the chat the way the user does.
func (c lookCase) stage(u *ui) {
	h := u.c.host()
	ctl := attachCtlOf(h)
	if c.reply {
		m, ok := h.Message(fake.M4ChatID, fake.M4MsgDoc)
		if !ok || !startReply(h, model.Chat{ID: fake.M4ChatID}, m) {
			failf("%s: no reply", c.name)
		}
	}
	if c.voice {
		it := stagedItem{Name: "Voice message.ogg", Att: model.Attachment{Kind: model.KindAudio, Path: c.files[0], Voice: true, Mime: "audio/ogg"}}
		u.chatView.ctl.queueUploads(ctl, []batchFile{{item: it}}, model.SendOptions{})
		return
	}
	ctl.StageResolvedBatch(fake.M4ChatID, func() []string { return c.files }, c.document)
}

// send sends the batch editor's files; false while it is not open yet.
func (c lookCase) send(u *ui) bool {
	if c.voice {
		return true
	}
	b := attachmentBatchOf(u.c.host()).cur
	if b == nil || len(b.files) != len(c.files) {
		return false
	}
	for i := range b.files {
		if c.stickers {
			b.files[i].item.Att.Kind = model.KindSticker
		}
		if i < len(c.captions) {
			b.selectFile(i)
			b.input.setText(c.captions[i])
		}
	}
	b.sendAll()
	return true
}

// steps sends the case's files and watches their row: from the first
// moment it shows its picture until it is delivered it must not change.
func (c lookCase) steps() []uiStep {
	var first, before string
	var key string
	var row *timelineRow
	seen, after := map[model.MessageStatus]bool{}, 0
	return []uiStep{
		{c.name + ": stage", func(u *ui) bool { c.stage(u); return true }},
		{c.name + ": send", c.send},
		eachFrame(c.name+": watch", func(u *ui) bool {
			r, w := lastRow(u)
			sending := len(u.chatView.ctl.uploads) > 0
			if w == nil || r.Msg == nil || !r.Msg.FromMe {
				if first != "" {
					failf("%s: the row left the screen", c.name)
				}
				return false
			}
			look, loaded := rowLook(w)
			if !loaded && !c.noPicture {
				if first != "" {
					failf("%s: the picture vanished (sending %v, %v)", c.name, sending, r.Msg.Status)
				}
				return false
			}
			if first == "" {
				if look != before { // the row still takes its place
					before = look
					return false
				}
				if !sending {
					failf("%s: sent before it was seen", c.name)
				}
				first, row, key = look, w, r.Key
			}
			seen[r.Msg.Status] = true
			switch {
			case look != first:
				failf("%s changed (sending %v, %v): %s", c.name, sending, r.Msg.Status, lookDiff(first, look))
			case w != row || r.Key != key:
				failf("%s: another row %q, was %q (sending %v)", c.name, r.Key, key, sending)
			case !sending && r.Msg.Status >= model.StatusDelivered:
				after++
			}
			return after > 5
		}),
		{c.name + ": seen on its way", func(*ui) bool {
			if !seen[model.StatusPending] {
				failf("%s: statuses %v", c.name, seen)
			}
			return true
		}},
	}
}

func lookFile(t *testing.T, name string, data []byte) string {
	t.Helper()
	return writeFile(t, t.TempDir(), name, data)
}

// What is on its way to the server looks like the message it becomes: the
// same part, place, size, text and tail, in the same row, all the way.
func TestUploadLooksLikeTheSentMessage(t *testing.T) {
	withCacheDir(t)
	sticker, anim, turned := absTestdata(t, "still.webp"), absTestdata(t, "anim.webp"), absTestdata(t, "exif6.jpg")
	wide, tall := lookFile(t, "wide.png", pngBytes(t, 320, 200)), lookFile(t, "tall.png", pngBytes(t, 100, 260))
	cases := []lookCase{
		{name: "sticker", files: []string{sticker}, stickers: true},
		{name: "second sticker", files: []string{sticker}, stickers: true}, // inside a run of ours
		{name: "animated sticker", files: []string{anim}, stickers: true},
		{name: "photo", files: []string{wide}},
		{name: "photo with a caption", files: []string{tall}, captions: []string{"*bold* and https://example.com"}},
		{name: "turned photo", files: []string{turned}},
		{name: "photo in a reply", files: []string{wide}, reply: true},
		{name: "sticker in a reply", files: []string{sticker}, stickers: true, reply: true},
		{name: "photos", files: []string{wide, tall, wide}, captions: []string{"", "_one_ caption"}},
		{name: "document", files: []string{lookFile(t, "Q3 report.pdf", []byte("%PDF-1.4\n%%EOF"))}, document: true, captions: []string{"see *this*"}},
		{name: "audio", files: []string{lookFile(t, "song.mp3", append([]byte("ID3\x03\x00\x00\x00\x00\x00\x00"), make([]byte, 900)...))}},
		{name: "voice note", files: []string{lookFile(t, "v.ogg", append([]byte("OggS"), make([]byte, 900)...))}, voice: true, noPicture: true},
		{name: "video", files: []string{lookFile(t, "v.mp4", append([]byte("\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isomiso2"), make([]byte, 900)...))}},
	}
	run := steps(stepLoaded, stepOpen(fake.M4ChatID), stepSizeSettled())
	for _, c := range cases {
		run = append(run, c.steps()...)
	}
	runUISteps(t, m4Fake(t, lookStep), Options{SelectChat: fake.M4ChatID}, run...)
}

// stepSizeSettled waits until the window has the size the compositor gives
// it, which comes a moment after the first frames.
func stepSizeSettled() uiStep {
	w, same := 0, time.Time{}
	return uiStep{"the window has its size", func(u *ui) bool {
		if n := u.chatView.list.Width(); n != w || n == 0 {
			w, same = n, time.Now()
		}
		return time.Since(same) > 400*time.Millisecond
	}}
}

// lookStep lets a row settle before its file is sent, and the file be sent
// before a ring shows.
const lookStep = 140 * time.Millisecond

// An animated GIF is sent as a video that is made while its bubble shows.
func TestUploadLooksLikeTheSentGIF(t *testing.T) {
	needFFmpeg(t)
	withCacheDir(t)
	c := lookCase{name: "GIF", files: []string{lookFile(t, "anim.gif", attachGIF(t, 321, 241, 10, 10, 10))}}
	runUISteps(t, m4Fake(t, lookStep), Options{SelectChat: fake.M4ChatID},
		steps(stepLoaded, stepOpen(fake.M4ChatID), stepSizeSettled(), c.steps(), uiStep{"no temp file", func(*ui) bool { return len(gifOutbox(t)) == 0 }})...)
}

// A text message in a chat too narrow for it wraps the same way before and
// after it is sent: the reaction button beside it appears only then.
func TestTextKeepsItsShapeWhenSent(t *testing.T) {
	var first string
	var row *timelineRow
	runUISteps(t, m4Fake(t, 80*time.Millisecond), Options{SelectChat: fake.M4ChatID, Width: 640, Height: 600},
		steps(stepLoaded, stepOpen(fake.M4ChatID), stepSizeSettled(),
			uiStep{"send", func(u *ui) bool {
				return u.chatView.ctl.sendWith(strings.Repeat("a rather long line of words ", 12), model.SendOptions{}, func(bool) {})
			}},
			eachFrame("watch", func(u *ui) bool {
				r, w := lastRow(u)
				if w == nil || r.Msg == nil || !strings.HasPrefix(r.Msg.Text, "a rather") {
					return false
				}
				look, _ := rowLook(w)
				if first == "" || row == nil {
					if look != first {
						first = look
						return false
					}
					if r.Msg.Status != model.StatusPending {
						failf("sent before it was seen")
					}
					row = w
				}
				if look != first {
					failf("status %v: %s", r.Msg.Status, lookDiff(first, look))
				}
				if r.Msg.Status < model.StatusDelivered {
					return false
				}
				quick := quickOf(t, u.chatView, r.Key)
				return quick.ok && quick.btn.Sensitive() && quick.btn.Opacity() == 1
			}),
		)...)
}

// The ring of a slow upload takes the place of the button there and moves
// nothing. A sticker has none.
func TestSlowUploadOnlyShowsARing(t *testing.T) {
	withCacheDir(t)
	song := append([]byte("ID3\x03\x00\x00\x00\x00\x00\x00"), make([]byte, 900)...)
	for _, c := range []lookCase{
		{name: "photo", files: []string{lookFile(t, "wide.png", pngBytes(t, 320, 200))}},
		{name: "video", files: []string{lookFile(t, "v.mp4", append([]byte("\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isomiso2"), make([]byte, 900)...))}},
		{name: "document", files: []string{lookFile(t, "a.pdf", []byte("%PDF-1.4\n%%EOF"))}, document: true},
		{name: "audio", files: []string{lookFile(t, "song.mp3", song)}},
		{name: "voice note", files: []string{lookFile(t, "v.ogg", append([]byte("OggS"), make([]byte, 900)...))}, voice: true},
		{name: "sticker", files: []string{absTestdata(t, "still.webp")}, stickers: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			first, rings := "", 0
			runUISteps(t, m4Fake(t, 400*time.Millisecond), Options{SelectChat: fake.M4ChatID},
				steps(stepLoaded, stepOpen(fake.M4ChatID), stepSizeSettled(),
					uiStep{"stage", func(u *ui) bool { c.stage(u); return true }}, uiStep{"send", c.send},
					eachFrame("watch", func(u *ui) bool {
						r, w := lastRow(u)
						if w == nil || r.Msg == nil || !r.Msg.FromMe {
							return false
						}
						look, loaded := rowLook(w, "doc-button", "audio-play", "video-play")
						ring := false
						if j := u.chatView.ctl.upload(r.Msg.ID); j != nil {
							for o := range j.bound {
								ring = ring || o.busy.Mapped()
							}
						}
						switch {
						case first == "":
							if loaded || c.voice {
								first = look
							}
							return false
						case ring && rings == 0:
							for _, class := range []string{"doc-button", "video-play"} {
								if x := findClass(w.row, class); x != nil && gtk.BaseWidget(x).Mapped() {
									failf("%s: the ring covers a button", c.name)
								}
							}
							fallthrough
						case ring:
							rings++
						}
						if look != first && rings > 0 {
							failf("%s with a ring %v: %s", c.name, ring, lookDiff(first, look))
						}
						first = look
						return !ring && r.Msg.Status >= model.StatusDelivered
					}),
				)...)
			if (rings > 0) == c.stickers {
				t.Errorf("%d frames with a ring", rings)
			}
		})
	}
}

// A file that was not sent keeps its message, with a button to send it
// again and one to discard it. Nothing else works on it yet.
func TestFailedUploadButtons(t *testing.T) {
	e := newAttachEnv(t, true, registerQuoteExtensions, registerImagePart)
	e.v.Open(chatA)
	pumpUntil(t, "loaded", e.v.Loaded)
	e.b.err = os.ErrInvalid
	path := writeFile(t, t.TempDir(), "failed.png", pngBytes(t, 120, 120))
	k := e.v.ctl
	k.queueUploads(e.ctl(), []batchFile{{item: imageItem(path, false)}}, model.SendOptions{})
	j := k.uploads[0]
	var o *mediaOverlay
	pumpUntil(t, "failed", func() bool {
		for o = range j.bound {
			return o.retry.Mapped() && o.discard != nil && o.discard.Mapped()
		}
		return false
	})
	w := e.v.bound["m_"+j.msg.ID]
	if w == nil || w.msg == nil {
		t.Fatal("no row")
	}
	if _, ok := w.actionCtx(); ok {
		t.Error("it has a menu")
	}
	if actionVisible(MessageAction{}, MessageActionCtx{Host: e.h, Chat: chatA, Msg: j.msg}) || canReactIn(e.h, chatA, j.msg) {
		t.Error("it can be acted on")
	}
	opened := false
	hook := func(*Host, model.Chat, model.Message) { opened = true }
	if !runMediaHook(hook, "test", e.h, chatA, j.msg) || opened {
		t.Error("it was opened")
	}
	sent := j.msg
	sent.ID = "other"
	if !runMediaHook(hook, "test", e.h, chatA, sent) || !opened {
		t.Error("a stored message was not opened")
	}
	openDocumentThen(e.h, chatA, j.msg, func(error) { t.Error("opened as a document") })

	o.retry.Activate()
	pumpUntil(t, "failed again", func() bool { return len(e.b.all()) == 2 && j.msg.Status == model.StatusFailed && o.discard.Mapped() })
	o.discard.Activate()
	pumpUntil(t, "discarded", func() bool { return len(k.uploads) == 0 && e.v.bound["m_"+j.msg.ID] == nil })
	if len(j.bound) != 0 || o.job != nil {
		t.Error("the widgets still follow it")
	}
	// The same widget serves downloads again.
	o.Set(view.OverlayRetry, 0)
	if o.discard.Visible() {
		t.Error("a failed download can be discarded")
	}
}

// A recording listened to while it is sent can be paused: the ring waits.
func TestUploadedAudioKeepsItsPauseButton(t *testing.T) {
	path := writeWAV(t, mediaTempDir(t), "note.wav", 20*time.Second)
	e := newAttachEnv(t, true, registerAudioPart, registerPlayerStartup)
	requireMediaBackend(t, path)
	resetActive(t)
	e.v.Open(chatA)
	pumpUntil(t, "loaded", e.v.Loaded)
	gate := make(chan struct{})
	e.b.gate = gate
	k := e.v.ctl
	k.queueUploads(e.ctl(), []batchFile{{item: stagedItem{Att: model.Attachment{Kind: model.KindAudio, Voice: true, Path: path, Mime: "audio/wav"}}}}, model.SendOptions{})
	j := k.uploads[0]
	var a *audioPart
	pumpUntil(t, "the player", func() bool {
		for a = range playerPartsFor(e.h).audio {
			return a.play.Mapped()
		}
		return false
	})
	a.toggle()
	pumpWithin(t, "playing", 5*time.Second, func() bool { return a.stream != nil && a.stream.Playing() })
	pumpUntil(t, "ring due", func() bool { return j.slow })
	pumpFor(50 * time.Millisecond)
	if a.ov.busy.Mapped() || !a.play.Sensitive() || a.play.Opacity() != 1 {
		t.Fatal("the pause button is covered")
	}
	a.toggle()
	pumpWithin(t, "ring", 5*time.Second, func() bool { return a.ov.busy.Mapped() && !a.play.Sensitive() })
	a.stream.Play()
	pumpWithin(t, "playing again", 5*time.Second, func() bool { return a.stream.Playing() && !a.ov.busy.Mapped() })
	e.b.recSender.mu.Lock()
	e.b.err = model.ErrOffline
	e.b.recSender.mu.Unlock()
	j.attempt.Fail(model.ErrOffline)
	pumpWithin(t, "stopped by the failure", 5*time.Second, func() bool { return a.ov.retry.Mapped() && !a.stream.Playing() })
	close(gate)
	j.stop()
	pumpUntil(t, "discarded", func() bool { return len(k.uploads) == 0 })
}
