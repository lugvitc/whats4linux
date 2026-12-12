package gtkui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// recSender is a recording model.MediaService for the attachment tests.
type recSender struct {
	mu    sync.Mutex
	sends []recSend
	gate  chan struct{} // non-nil: SendMedia waits for it
	err   error
	msgID string
}

type recSend struct {
	chatID string
	att    model.Attachment
	opts   model.SendOptions
}

func (r *recSender) FetchMedia(context.Context, string, string) (model.Media, error) {
	return model.Media{}, model.ErrNotFound
}
func (r *recSender) MediaThumbnail(context.Context, string, string) (string, error) { return "", nil }
func (r *recSender) SaveMediaAs(context.Context, string, string, string) error      { return nil }
func (r *recSender) MediaFileName(context.Context, string, string) (string, error) {
	return "", nil
}
func (r *recSender) SendMedia(ctx context.Context, chatID string, att model.Attachment, opts model.SendOptions) (model.Message, error) {
	r.mu.Lock()
	r.sends = append(r.sends, recSend{chatID, att, opts})
	gate, err, id := r.gate, r.err, r.msgID
	r.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return model.Message{}, ctx.Err()
		}
	}
	if err != nil {
		return model.Message{ID: id}, err
	}
	return model.Message{ID: "sent", ChatID: chatID}, nil
}

func (r *recSender) all() []recSend {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.sends)
}

// attachHarness drives an attachCtl with posted callbacks run on the test
// goroutine.
type attachHarness struct {
	ctl     *attachCtl
	svc     *recSender
	q       chan func()
	toasts  []string
	removed []string
	renders int
	texts   []string
	textOK  bool
	ctx     context.Context
	cancel  context.CancelFunc
}

func newAttachHarness(t *testing.T, withService bool) *attachHarness {
	t.Helper()
	a := &attachHarness{svc: &recSender{}, q: make(chan func(), 64), textOK: true}
	a.ctx, a.cancel = context.WithCancel(context.Background())
	t.Cleanup(a.cancel)
	deps := attachDeps{
		service: func() model.MediaService {
			if !withService {
				return nil
			}
			return a.svc
		},
		ctx:     func() context.Context { return a.ctx },
		post:    func(f func()) { a.q <- f },
		toast:   func(s string) { a.toasts = append(a.toasts, s) },
		refresh: func() {},
		remove:  func(p string) { a.removed = append(a.removed, p) },
		sendText: func(chatID, text string, done func(bool)) {
			a.texts = append(a.texts, chatID+":"+text)
			done(a.textOK)
		},
		run: func(f func()) { go f() },
	}
	a.ctl = newAttachCtl(&Host{}, deps)
	a.ctl.onChange = func() { a.renders++ }
	t.Cleanup(func() { // leave nothing pending for attachPendingAny
		a.ctl.Reset()
		a.ctl.SetChat("")
	})
	return a
}

// runOne runs the next posted callback (5 s at most).
func (a *attachHarness) runOne(t *testing.T) {
	t.Helper()
	select {
	case f := <-a.q:
		f()
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for a posted callback")
	}
}

func imageItem(path string, temp bool) stagedItem {
	return stagedItem{Att: model.Attachment{Kind: model.KindImage, Path: path, Mime: "image/png"}, Temp: temp, Name: filepath.Base(path), Size: 10}
}

// doneRec records an interceptor's done calls.
type doneRec struct {
	mu    sync.Mutex
	calls []bool
}

func (d *doneRec) done(ok bool) { d.mu.Lock(); d.calls = append(d.calls, ok); d.mu.Unlock() }
func (d *doneRec) got() []bool  { d.mu.Lock(); defer d.mu.Unlock(); return slices.Clone(d.calls) }

const chatX, chatY = "x@s.whatsapp.net", "y@g.us"

func TestInterceptSendPassesCaptionAndOptions(t *testing.T) {
	a := newAttachHarness(t, true)
	a.ctl.SetChat(chatX)
	if !a.ctl.Stage(chatX, imageItem("/o/paste-1.png", true)) {
		t.Fatal("not staged")
	}
	markup := "hi @919800000001 *bold*"
	opts := model.SendOptions{QuotedID: "q1"}
	var d doneRec
	if !a.ctl.InterceptSend(chatX, markup, opts, d.done) {
		t.Fatal("not intercepted")
	}
	if _, sending, _, _ := a.ctl.Staged(chatX); !sending || a.ctl.PendingSend(chatX) || a.ctl.CanStage(chatX) {
		t.Fatal("not sending")
	}
	if a.ctl.InterceptSend(chatX, markup, opts, d.done) {
		t.Fatal("a second send of the same item")
	}
	a.runOne(t)
	sends := a.svc.all()
	if len(sends) != 1 || sends[0].chatID != chatX || sends[0].att.Caption != markup || sends[0].opts != opts ||
		sends[0].att.Path != "/o/paste-1.png" || sends[0].att.Kind != model.KindImage {
		t.Fatalf("sent %+v", sends)
	}
	if got := d.got(); !slices.Equal(got, []bool{true}) {
		t.Fatalf("done %v", got)
	}
	if _, _, _, ok := a.ctl.Staged(chatX); ok {
		t.Fatal("still staged after success")
	}
	if !slices.Equal(a.removed, []string{"/o/paste-1.png"}) {
		t.Fatalf("temp not removed: %v", a.removed)
	}
	// Nothing staged: not handled.
	if a.ctl.InterceptSend(chatX, "text", model.SendOptions{}, d.done) {
		t.Fatal("handled without an attachment")
	}
}

func TestInterceptSendFailureKeepsStaged(t *testing.T) {
	a := newAttachHarness(t, true)
	a.ctl.SetChat(chatX)
	a.ctl.Stage(chatX, imageItem("/o/paste-1.png", true))
	a.svc.err = errors.New("network down")
	var d doneRec
	a.ctl.InterceptSend(chatX, "caption", model.SendOptions{}, d.done)
	a.runOne(t)
	if got := d.got(); !slices.Equal(got, []bool{false}) {
		t.Fatalf("done %v", got)
	}
	it, sending, suggest, ok := a.ctl.Staged(chatX)
	if !ok || sending || suggest || it.Att.Path != "/o/paste-1.png" {
		t.Fatalf("staged %+v %v %v %v", it, sending, suggest, ok)
	}
	if len(a.removed) != 0 || !slices.Equal(a.toasts, []string{"Message not sent"}) {
		t.Fatalf("removed %v toasts %v", a.removed, a.toasts)
	}
	if !a.ctl.PendingSend(chatX) {
		t.Fatal("Send not enabled again")
	}
	// The backend refusing media suggests a document; the switch works.
	a.svc.err = fmt.Errorf("backend: %w: the image is too large to send as a photo (1×1; send it as a document)", model.ErrInvalid)
	a.ctl.InterceptSend(chatX, "caption", model.SendOptions{}, d.done)
	a.runOne(t)
	if _, _, suggest, _ := a.ctl.Staged(chatX); !suggest {
		t.Fatal("no document suggestion")
	}
	if a.toasts[1] != "This file can't be sent as media. Send it as a document." {
		t.Fatalf("toast %q", a.toasts[1])
	}
	a.ctl.SetKind(chatX, model.KindDocument)
	if it, _, suggest, _ := a.ctl.Staged(chatX); suggest || it.Att.Kind != model.KindDocument || it.Att.FileName == "" {
		t.Fatalf("as document %+v %v", it.Att, suggest)
	}
	// Stored as failed (an ID): counts as sent, like text.
	a.svc.err, a.svc.msgID = errors.New("server said no"), "stored"
	a.ctl.InterceptSend(chatX, "", model.SendOptions{}, d.done)
	a.runOne(t)
	if got := d.got(); got[len(got)-1] != true {
		t.Fatalf("stored failure %v", got)
	}
	if _, _, _, ok := a.ctl.Staged(chatX); ok {
		t.Fatal("stored failure stays staged")
	}
	// A cancelled context does not toast.
	a.svc.err, a.svc.msgID = nil, ""
	a.ctl.Stage(chatX, imageItem("/u/a.png", false))
	a.svc.gate = make(chan struct{})
	n := len(a.toasts)
	a.ctl.InterceptSend(chatX, "", model.SendOptions{}, d.done)
	a.cancel()
	a.runOne(t)
	if len(a.toasts) != n {
		t.Fatalf("toast after cancel: %v", a.toasts[n:])
	}
}

func TestPendingSendEnablesEmptyText(t *testing.T) {
	const chatX = "pending-only@s.whatsapp.net" // no other controller shows it
	a := newAttachHarness(t, true)
	if a.ctl.PendingSend(chatX) || attachPendingAny(chatX) {
		t.Fatal("pending with nothing staged")
	}
	a.ctl.SetChat(chatX)
	a.ctl.Stage(chatX, imageItem("/u/a.png", false))
	if !a.ctl.PendingSend(chatX) || !attachPendingAny(chatX) {
		t.Fatal("staged attachment does not enable Send")
	}
	if attachPendingAny(chatY) {
		t.Fatal("other chat enabled")
	}
	// Empty caption is fine.
	var d doneRec
	if !attachIntercept(a.ctl.h, SendRequest{ChatID: chatX, Text: ""}, d.done) {
		t.Fatal("empty text not intercepted")
	}
	if attachPendingAny(chatX) {
		t.Fatal("still enabled while sending")
	}
	a.runOne(t)
	if s := a.svc.all(); len(s) != 1 || s[0].att.Caption != "" {
		t.Fatalf("sent %+v", s)
	}
	if attachIntercept(&Host{}, SendRequest{ChatID: chatX}, d.done) {
		t.Fatal("a Host without a composer intercepted")
	}
	if attachCtlOf(nil) != nil {
		t.Fatal("nil host")
	}
}

func TestNoMediaServiceNoIntercept(t *testing.T) {
	a := newAttachHarness(t, false)
	a.ctl.SetChat(chatX)
	if a.ctl.Stage(chatX, imageItem("/o/paste-1.png", true)) {
		t.Fatal("staged without a media service")
	}
	if !slices.Equal(a.removed, []string{"/o/paste-1.png"}) {
		t.Fatalf("temp not dropped: %v", a.removed)
	}
	if a.ctl.PendingSend(chatX) || a.ctl.CanStage(chatX) {
		t.Fatal("pending without a service")
	}
	// Even with a state left over, nothing is intercepted.
	a.ctl.states[chatX] = &attachState{phase: attachStaged, item: imageItem("/u/a.png", false)}
	var d doneRec
	if a.ctl.InterceptSend(chatX, "x", model.SendOptions{}, d.done) || a.ctl.PendingSend(chatX) {
		t.Fatal("intercepted without a service")
	}
	a.ctl.StagePaths(chatX, []string{"/u/a.png"}, false)
	a.ctl.StagePixels(chatX, 1, 1, 4, make([]byte, 4))
	if len(a.q) != 0 || len(a.toasts) != 0 {
		t.Fatal("staging work without a service")
	}
	// A nil service func is "none" too.
	c := &attachCtl{}
	if c.service() != nil {
		t.Fatal("nil deps service")
	}
}

func TestAttachChatSwitchAndLogout(t *testing.T) {
	a := newAttachHarness(t, true)
	a.ctl.SetChat(chatX)
	a.ctl.Stage(chatX, imageItem("/o/paste-1.png", true))
	// Staging for a chat that is not open drops a temp file.
	if a.ctl.Stage(chatY, imageItem("/o/paste-2.png", true)) {
		t.Fatal("staged into a closed chat")
	}
	a.ctl.SetChat(chatX) // same chat: nothing changes
	a.ctl.SetChat(chatY)
	if _, _, _, ok := a.ctl.Staged(chatX); ok {
		t.Fatal("switching chats kept the staged item")
	}
	if !slices.Equal(a.removed, []string{"/o/paste-2.png", "/o/paste-1.png"}) {
		t.Fatalf("removed %v", a.removed)
	}
	// A send in flight survives the switch and finishes in its chat.
	a.ctl.Stage(chatY, imageItem("/o/paste-3.png", true))
	a.svc.gate = make(chan struct{})
	var d doneRec
	a.ctl.InterceptSend(chatY, "c", model.SendOptions{}, d.done)
	a.ctl.SetChat(chatX)
	if _, sending, _, ok := a.ctl.Staged(chatY); !ok || !sending {
		t.Fatal("sending item dropped on switch")
	}
	a.ctl.SetChat(chatY)
	if a.ctl.Stage(chatY, imageItem("/o/paste-4.png", true)) {
		t.Fatal("staged over a sending item")
	}
	if a.toasts[len(a.toasts)-1] != "Wait until the attachment is sent" || a.removed[len(a.removed)-1] != "/o/paste-4.png" {
		t.Fatalf("toasts %v removed %v", a.toasts, a.removed)
	}
	a.ctl.Remove(chatY) // inert while sending
	if _, _, _, ok := a.ctl.Staged(chatY); !ok {
		t.Fatal("removed while sending")
	}
	// Logout: everything dropped; the late result ends with done(false).
	// The file being uploaded is deleted only once the send has ended.
	a.ctl.Reset()
	if _, _, _, ok := a.ctl.Staged(chatY); ok {
		t.Fatal("reset kept items")
	}
	if slices.Contains(a.removed, "/o/paste-3.png") {
		t.Fatalf("reset deleted the file being uploaded: %v", a.removed)
	}
	close(a.svc.gate)
	a.runOne(t)
	if got := d.got(); !slices.Equal(got, []bool{false}) {
		t.Fatalf("done after reset %v", got)
	}
	n := 0
	for _, p := range a.removed {
		if p == "/o/paste-3.png" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("temp removed %d times after the send ended: %v", n, a.removed)
	}
	// Remove of nothing is a no-op.
	a.ctl.Remove(chatX)
}

func TestAttachCaptionlessFollowUp(t *testing.T) {
	a := newAttachHarness(t, true)
	a.ctl.SetChat(chatX)
	webp := stagedItem{Att: model.Attachment{Kind: model.KindImage, Path: "/u/s.webp", Mime: "image/webp"}, Name: "s.webp"}
	a.ctl.Stage(chatX, webp)
	a.ctl.SetKind(chatX, model.KindSticker)
	var d doneRec
	a.ctl.InterceptSend(chatX, "look", model.SendOptions{QuotedID: "q"}, d.done)
	a.runOne(t)
	s := a.svc.all()
	if len(s) != 1 || s[0].att.Kind != model.KindSticker || s[0].att.Caption != "" || s[0].opts.QuotedID != "q" {
		t.Fatalf("sent %+v", s)
	}
	if !slices.Equal(a.texts, []string{chatX + ":look"}) || !slices.Equal(d.got(), []bool{true}) {
		t.Fatalf("follow-up %v done %v", a.texts, d.got())
	}
	// A failed follow-up keeps the text (done(false)); blank text sends none.
	a.textOK = false
	a.ctl.Stage(chatX, stagedItem{Att: model.Attachment{Kind: model.KindAudio, Path: "/u/a.ogg"}})
	a.ctl.InterceptSend(chatX, "song", model.SendOptions{}, d.done)
	a.runOne(t)
	if got := d.got(); got[len(got)-1] {
		t.Fatal("failed follow-up reported sent")
	}
	a.ctl.Stage(chatX, stagedItem{Att: model.Attachment{Kind: model.KindAudio, Path: "/u/a.ogg"}})
	a.ctl.InterceptSend(chatX, "  ", model.SendOptions{}, d.done)
	a.runOne(t)
	if len(a.texts) != 2 {
		t.Fatalf("blank follow-up sent: %v", a.texts)
	}
}

func TestAttachStagePaths(t *testing.T) {
	a := newAttachHarness(t, true)
	dir := t.TempDir()
	img := writeFile(t, dir, "photo.png", pngBytes(t, 2, 2))
	pdf := writeFile(t, dir, "doc.pdf", []byte("%PDF-1.4\n%x"))
	sub := filepath.Join(dir, "folder")
	os.Mkdir(sub, 0o755)

	a.ctl.StagePaths(chatX, []string{img}, false) // not open: ignored
	if len(a.q) != 0 || len(a.toasts) != 0 {
		t.Fatal("staged into a closed chat")
	}
	a.ctl.SetChat(chatX)
	a.ctl.StagePaths(chatX, []string{img}, false)
	a.runOne(t)
	it, _, _, ok := a.ctl.Staged(chatX)
	if !ok || it.Att.Kind != model.KindImage || it.Att.Mime != "image/png" || it.Name != "photo.png" || it.Temp || it.Att.FileName != "" {
		t.Fatalf("staged %+v", it)
	}
	// As document; several files → the first sendable one + a toast.
	a.ctl.StagePaths(chatX, []string{sub, img, pdf}, true)
	a.runOne(t)
	it, _, _, _ = a.ctl.Staged(chatX)
	if it.Att.Kind != model.KindDocument || it.Att.FileName != "photo.png" || it.Att.Path != img {
		t.Fatalf("document %+v", it.Att)
	}
	if !slices.Equal(a.toasts, []string{"Only one file can be attached at a time"}) {
		t.Fatalf("toasts %v", a.toasts)
	}
	// Errors toast and keep the staged item.
	a.ctl.StagePaths(chatX, []string{sub}, false)
	a.runOne(t)
	a.ctl.StagePaths(chatX, []string{""}, false)
	a.runOne(t)
	if !slices.Equal(a.toasts[1:], []string{"Folders can't be sent", "Only local files can be attached"}) {
		t.Fatalf("toasts %v", a.toasts)
	}
	if it, _, _, _ := a.ctl.Staged(chatX); it.Att.Path != img {
		t.Fatal("error replaced the staged item")
	}
	// A result arriving after a logout is dropped.
	a.ctl.StagePaths(chatX, []string{pdf}, false)
	a.ctl.Reset()
	a.ctl.SetChat(chatX)
	a.runOne(t)
	if _, _, _, ok := a.ctl.Staged(chatX); ok {
		t.Fatal("staged after reset")
	}
	// While sending: refused with a toast.
	a.ctl.Stage(chatX, imageItem(img, false))
	a.svc.gate = make(chan struct{})
	var d doneRec
	a.ctl.InterceptSend(chatX, "", model.SendOptions{}, d.done)
	n := len(a.toasts)
	a.ctl.StagePaths(chatX, []string{pdf}, false)
	if len(a.toasts) != n+1 {
		t.Fatal("no toast while sending")
	}
	close(a.svc.gate)
	a.runOne(t)
}

func TestAttachStagePixels(t *testing.T) {
	withCacheDir(t)
	a := newAttachHarness(t, true)
	a.ctl.SetChat(chatX)
	a.ctl.StagePixels(chatX, 2, 1, 8, []byte{255, 0, 0, 255, 0, 0, 255, 255})
	a.runOne(t)
	it, _, _, ok := a.ctl.Staged(chatX)
	if !ok || !it.Temp || it.Att.Mime != "image/png" || it.Att.Kind != model.KindImage || it.Name != "Pasted image" || it.Size == 0 {
		t.Fatalf("staged %+v", it)
	}
	if !isOutboxFile(it.Att.Path) {
		t.Fatalf("not in the outbox: %s", it.Att.Path)
	}
	// Bad pixels toast; a chat switch meanwhile drops the new file.
	a.ctl.StagePixels(chatX, 2, 2, 8, []byte{1})
	a.runOne(t)
	if len(a.toasts) != 1 {
		t.Fatalf("toasts %v", a.toasts)
	}
	a.ctl.StagePixels(chatX, 1, 1, 4, []byte{1, 2, 3, 4})
	a.ctl.SetChat(chatY)
	a.runOne(t)
	if _, _, _, ok := a.ctl.Staged(chatY); ok {
		t.Fatal("staged into the new chat")
	}
	if last := a.removed[len(a.removed)-1]; !isOutboxFile(last) || last == it.Att.Path {
		t.Fatalf("new temp not dropped: %v", a.removed)
	}
	// Reset in between: the file is dropped, nothing toasts.
	a.ctl.StagePixels(chatY, 1, 1, 4, []byte{1, 2, 3, 4})
	a.ctl.Reset()
	a.runOne(t)
	if _, _, _, ok := a.ctl.Staged(chatY); ok {
		t.Fatal("staged after reset")
	}
	a.ctl.StagePixels(chatY, 0, 0, 0, nil)
	a.ctl.Reset()
	n := len(a.toasts)
	a.runOne(t)
	if len(a.toasts) != n {
		t.Fatal("toast after reset")
	}
}

func TestSendMediaErrorText(t *testing.T) {
	for err, want := range map[error]string{
		fmt.Errorf("x: %w: y (send it as a document)", model.ErrInvalid):               "This file can't be sent as media. Send it as a document.",
		fmt.Errorf("x: %w", model.ErrUnsupported):                                      "Media can't be sent to this chat",
		fmt.Errorf("x: %w: too long", model.ErrInvalid):                                "This file can't be sent",
		fmt.Errorf("backend: %w: caption too long (9 bytes, max 8)", model.ErrInvalid): "The caption is too long",
		fmt.Errorf("backend: not ready: %w", model.ErrOffline):                         "You're offline",
		errors.New("not connected"):                                                    "Message not sent", // text is never matched
		errors.New("send it as a document"):                                            "Message not sent",
	} {
		if got := sendMediaErrorText(err); got != want {
			t.Errorf("%v → %q", err, got)
		}
	}
}

func TestHostAttachDeps(t *testing.T) {
	withCacheDir(t)
	h := &Host{c: &Context{Ctx: context.Background(), Backend: &stubBackend{}, Post: func(f func()) { f() }}}
	d := hostAttachDeps(h)
	if d.service() != nil {
		t.Fatal("stub backend has no media service")
	}
	if d.ctx() != h.c.Ctx {
		t.Fatal("ctx")
	}
	if (&Host{}).Context() != nil || hostAttachDeps(&Host{}).ctx() == nil {
		t.Fatal("ctx fallback")
	}
	var got []bool
	d.sendText(chatX, "x", func(ok bool) { got = append(got, ok) })
	if !slices.Equal(got, []bool{false}) {
		t.Fatal("sendText without a chat view")
	}
	ran := make(chan struct{})
	d.run(func() { close(ran) })
	<-ran
	// removeOutboxFile deletes outbox files only.
	p, err := writeOutbox([]byte("x"), ".png")
	if err != nil {
		t.Fatal(err)
	}
	keep := writeFile(t, t.TempDir(), "paste-keep.png", []byte("x"))
	removeOutboxFile("")
	removeOutboxFile(keep)
	removeOutboxFile(p)
	waitFor(t, func() bool { _, err := os.Stat(p); return os.IsNotExist(err) })
	time.Sleep(20 * time.Millisecond)
	if _, err := os.Stat(keep); err != nil {
		t.Fatal("removed a file outside the outbox")
	}
}
