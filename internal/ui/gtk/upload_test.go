package gtkui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// uploadSender sends what the test tells it to, in the test's goroutine.
type uploadSender struct {
	recSender
	send func(items []model.AlbumItem, opts model.SendOptions) []model.AlbumResult
}

func (s *uploadSender) SendMedia(ctx context.Context, _ string, att model.Attachment, opts model.SendOptions) (model.Message, error) {
	r := s.send([]model.AlbumItem{{Attachment: att, Context: ctx}}, opts)[0]
	return r.Message, r.Err
}

type uploadAlbumSender struct{ *uploadSender }

func (s uploadAlbumSender) SendAlbum(_ context.Context, _ string, items []model.AlbumItem, opts model.SendOptions) []model.AlbumResult {
	return s.send(items, opts)
}

// uploadHarness is a controller whose uploads run when the test says so.
type uploadHarness struct {
	*harness
	ctl     *attachCtl
	sender  *uploadSender
	work    []func() // started workers
	timers  []func()
	removed []string
	toasts  []string
	n       int
}

func newUploadHarness(t *testing.T, albums bool) *uploadHarness {
	t.Helper()
	end := time.Date(2026, 12, 11, 11, 0, 0, 0, time.UTC)
	h := &uploadHarness{harness: newHarness(t, &stubBackend{fetch: pagedFetch(mkMsgs(chatA.ID, 2, end, "a"))}), sender: &uploadSender{}}
	h.k.after = func(_ time.Duration, f func()) func() {
		h.timers = append(h.timers, f)
		return func() {}
	}
	h.ctl = &attachCtl{deps: attachDeps{
		service: func() model.MediaService {
			if albums {
				return uploadAlbumSender{h.sender}
			}
			return h.sender
		},
		ctx:    func() context.Context { return h.ctx },
		post:   func(f func()) { f() },
		run:    func(f func()) { h.work = append(h.work, f) },
		remove: func(p string) { h.removed = append(h.removed, p) },
		toast:  func(s string) { h.toasts = append(h.toasts, s) },
	}}
	h.k.open(chatA)
	h.pump(1)
	h.timers = nil
	return h
}

// runWork runs the workers started so far.
func (h *uploadHarness) runWork() {
	work := h.work
	h.work = nil
	for _, f := range work {
		f()
	}
}

// deliver sends the items like the backend: the ID first, then the event,
// then the acknowledgement. each is called after every step.
func (h *uploadHarness) deliver(items []model.AlbumItem, each func(stage string)) []model.AlbumResult {
	out := make([]model.AlbumResult, len(items))
	for i, it := range items {
		h.n++
		id := fmt.Sprintf("real-%d", h.n)
		if !model.UploadFrom(it.Context).BeginSend(id) {
			out[i].Err = context.Canceled
			continue
		}
		each("begun")
		m := h.message(id, it.Attachment)
		h.k.apply(model.Event{Type: model.EventNewMessage, ChatID: chatA.ID, Message: &m})
		each("stored")
		h.k.apply(model.Event{Type: model.EventMessageStatus, ChatID: chatA.ID, MessageIDs: []string{id}, NewStatus: model.StatusSent})
		each("sent")
		m.Status = model.StatusSent
		out[i].Message = m
	}
	return out
}

// message is the stored message of a sent file.
func (h *uploadHarness) message(id string, att model.Attachment) model.Message {
	return model.Message{ID: id, ChatID: chatA.ID, FromMe: true, SenderID: "me", At: h.now.Add(time.Duration(h.n) * time.Second), Kind: att.Kind,
		Media: &model.Media{Mime: att.Mime, State: model.MediaReady, LocalPath: "/sent/" + id}}
}

// queue queues the files and returns their jobs.
func (h *uploadHarness) queue(files ...batchFile) []*uploadJob {
	h.t.Helper()
	n := len(h.k.uploads)
	h.k.queueUploads(h.ctl, files, model.SendOptions{})
	if len(h.k.uploads) != n+len(files) {
		h.t.Fatalf("%d uploads, want %d more than %d", len(h.k.uploads), len(files), n)
	}
	return slices.Clone(h.k.uploads[n:])
}

// shape lists the message rows: key, number of files, first and last of a run.
func shape(rows []view.Row) []string {
	var out []string
	for _, r := range rows {
		if r.Kind == view.RowMessage {
			out = append(out, fmt.Sprintf("%s ×%d %v %v", r.Key, max(1, len(r.Album)), r.FirstInGroup, r.LastInGroup))
		}
	}
	return out
}

func photo(path string) batchFile { return batchFile{item: imageItem(path, true)} }

func document(path string) batchFile {
	return batchFile{item: stagedItem{Name: "a.pdf", Size: 3, Att: model.Attachment{Kind: model.KindDocument, Path: path, Mime: "application/pdf"}}}
}

// The rows of files on their way stay the same ones until they are sent:
// nothing is added, removed or regrouped.
func TestUploadKeepsItsRow(t *testing.T) {
	for name, c := range map[string]struct {
		files []batchFile
		plain bool  // the service cannot send albums
		sizes []int // files in each new row
	}{
		"photo":                  {files: []batchFile{photo("/1")}, sizes: []int{1}},
		"photos":                 {files: []batchFile{photo("/1"), photo("/2"), photo("/3")}, sizes: []int{3}},
		"photos sent one by one": {files: []batchFile{photo("/1"), photo("/2")}, plain: true, sizes: []int{1, 1}},
		"photos and a document":  {files: []batchFile{photo("/1"), photo("/2"), document("/a"), photo("/3")}, sizes: []int{2, 1, 1}},
	} {
		t.Run(name, func(t *testing.T) {
			h := newUploadHarness(t, !c.plain)
			before := len(h.s.rows)
			h.queue(c.files...)
			if upd := h.s.last(t).upd; upd != updSent {
				t.Errorf("queued with %v", upd)
			}
			first := shape(h.s.last(t).rows)
			if len(first) != 2+len(c.sizes) {
				t.Fatalf("rows %v", first)
			}
			for i, n := range c.sizes {
				if !strings.Contains(first[2+i], fmt.Sprintf(" ×%d ", n)) {
					t.Fatalf("rows %v, want sizes %v", first, c.sizes)
				}
			}
			check := func(stage string) {
				t.Helper()
				for _, call := range h.s.rows[before:] {
					if got := shape(call.rows); !slices.Equal(got, first) {
						t.Fatalf("%s: rows\n%v\nwere\n%v", stage, got, first)
					}
				}
			}
			h.sender.send = func(items []model.AlbumItem, _ model.SendOptions) []model.AlbumResult { return h.deliver(items, check) }
			for len(h.work) > 0 {
				h.runWork()
			}
			check("done")
			if len(h.k.uploads) != 0 || len(h.toasts) != 0 || h.n != len(c.files) {
				t.Fatalf("%d uploads left, %d sent, toasts %v", len(h.k.uploads), h.n, h.toasts)
			}
			for _, r := range h.s.last(t).rows {
				if r.Msg != nil && (strings.HasPrefix(r.Msg.ID, "upload-") || h.k.rowKey(r.Msg.ID) != r.Key) {
					t.Errorf("row %s shows %s, whose key is %s", r.Key, r.Msg.ID, h.k.rowKey(r.Msg.ID))
				}
			}
			if len(h.removed) != strings.Count(fmt.Sprint(c.files), "true") {
				t.Errorf("removed %v", h.removed)
			}
		})
	}
}

// What the upload shows is what the message will be.
func TestUploadShowsTheFinalMessage(t *testing.T) {
	h := newUploadHarness(t, true)
	files := []batchFile{
		{item: imageItem("/p", false), caption: " \n"},
		{item: imageItem("/q", false), caption: "*b* @123"},
		document("/d"),
		{item: stagedItem{Att: model.Attachment{Kind: model.KindSticker, Path: "/s"}, Media: model.Media{State: model.MediaReady, LocalPath: "/s", Width: 9, Height: 8}}, caption: "none"},
		{item: stagedItem{Att: model.Attachment{Kind: model.KindAudio, Voice: true, Path: "/v"}, Size: 7}},
	}
	files[2].item.Att.FileName = "named.pdf"
	jobs := h.queue(files...)
	var ids []string
	for _, j := range jobs {
		m := j.msg
		ids = append(ids, m.ID)
		if !m.FromMe || m.Status != model.StatusPending || !m.At.Equal(h.now) || m.ChatID != chatA.ID || m.Media == nil || m.Media.State != model.MediaReady || m.Media.LocalPath != j.item.Att.Path {
			t.Errorf("message %+v media %+v", m, m.Media)
		}
	}
	if slices.Sort(ids); len(slices.Compact(ids)) != len(jobs) {
		t.Errorf("IDs %v", ids)
	}
	if m := jobs[0].msg; m.Text != "" || m.Kind != model.KindImage || m.FileName != "" {
		t.Errorf("blank caption: %+v", m)
	}
	if m := jobs[1].msg; m.Text != "b @123" || len(m.Entities) == 0 {
		t.Errorf("caption %q %v", m.Text, m.Entities)
	}
	if m := jobs[2].msg; m.Kind != model.KindDocument || m.FileName != "named.pdf" || m.Media.Size != 3 {
		t.Errorf("document %+v", m)
	}
	if m := jobs[3].msg; m.Text != "" || m.Kind != model.KindSticker || m.Media.Width != 9 || m.Media.Height != 8 {
		t.Errorf("sticker %+v", m)
	}
	if m := jobs[4].msg; !m.Media.Voice || m.Media.Size != 7 {
		t.Errorf("voice note %+v", m.Media)
	}
}

func TestStagedItemLook(t *testing.T) {
	ready := func(md model.Media) model.Media { md.State = model.MediaReady; return md }
	video := &videoStill{path: "/poster"}
	for name, c := range map[string]struct {
		it   stagedItem
		kind model.MessageKind
		want model.Media
	}{
		"not described": {stagedItem{Size: 4, Att: model.Attachment{Kind: model.KindVideo, GIF: true, Mime: "video/mp4", Path: "/v"}},
			model.KindVideo, ready(model.Media{GIF: true, Mime: "video/mp4", Size: 4, LocalPath: "/v"})},
		"described": {stagedItem{Size: 4, Media: ready(model.Media{Width: 3, Height: 2, LocalPath: "/p"}), Att: model.Attachment{Kind: model.KindImage}},
			model.KindImage, ready(model.Media{Width: 3, Height: 2, LocalPath: "/p"})},
		"document named by its file": {stagedItem{Name: "shown", Att: model.Attachment{Kind: model.KindDocument, Path: "/d"}},
			model.KindDocument, ready(model.Media{FileName: "shown", LocalPath: "/d"})},
		"document with a name": {stagedItem{Name: "shown", Media: ready(model.Media{FileName: "own"}), Att: model.Attachment{Kind: model.KindDocument, FileName: "sent"}},
			model.KindDocument, ready(model.Media{FileName: "own"})},
		"video with its picture": {stagedItem{Still: video, Media: ready(model.Media{LocalPath: "/v"}), Att: model.Attachment{Kind: model.KindVideo}},
			model.KindVideo, ready(model.Media{LocalPath: "/v", ThumbPath: "/poster"})},
		"animated GIF": {stagedItem{Animated: true, Media: ready(model.Media{Width: 101, Height: 51, Mime: mimeGIF, LocalPath: "/g"}), Att: model.Attachment{Kind: model.KindImage}},
			model.KindVideo, ready(model.Media{Width: 100, Height: 50, GIF: true, Mime: "video/mp4", ThumbPath: "/g"})},
		"animated GIF as a sticker": {stagedItem{Animated: true, Media: ready(model.Media{LocalPath: "/g"}), Att: model.Attachment{Kind: model.KindSticker}},
			model.KindSticker, ready(model.Media{LocalPath: "/g"})},
		"animated GIF as a document": {stagedItem{Animated: true, Name: "a.gif", Media: ready(model.Media{LocalPath: "/g"}), Att: model.Attachment{Kind: model.KindDocument}},
			model.KindDocument, ready(model.Media{LocalPath: "/g", FileName: "a.gif"})},
	} {
		if kind, md := c.it.look(); kind != c.kind || md != c.want {
			t.Errorf("%s: %v %+v\nwant %v %+v", name, kind, md, c.kind, c.want)
		}
	}
}

// The message stays when the send is over before its event has come, and is
// not shown twice when the event comes then.
func TestUploadResultBeforeTheEvent(t *testing.T) {
	h := newUploadHarness(t, true)
	j := h.queue(photo("/1"))[0]
	first := shape(h.s.last(t).rows)
	m := h.message("real", j.item.Att)
	h.k.apply(model.Event{Type: model.EventMessageStatus, ChatID: chatA.ID, MessageIDs: []string{"real"}, NewStatus: model.StatusDelivered})
	h.sender.send = func([]model.AlbumItem, model.SendOptions) []model.AlbumResult { // an observer that is never told
		return []model.AlbumResult{{Message: m}}
	}
	h.runWork()
	last := h.s.last(t).rows
	if got := shape(last); !slices.Equal(got, first) || last[len(last)-1].Msg.ID != "real" || last[len(last)-1].Msg.Status != model.StatusDelivered {
		t.Fatalf("rows %v, were %v", got, first)
	}
	h.k.apply(model.Event{Type: model.EventNewMessage, ChatID: chatA.ID, Message: &m})
	if got := shape(h.s.last(t).rows); !slices.Equal(got, first) {
		t.Fatalf("after the event: rows %v, were %v", got, first)
	}
}

func TestUploadFailsAndRetries(t *testing.T) {
	h := newUploadHarness(t, true)
	jobs := h.queue(photo("/1"), photo("/2"))
	offline := errors.New("offline")
	h.sender.send = func(items []model.AlbumItem, _ model.SendOptions) []model.AlbumResult {
		out := h.deliver(items[:1], func(string) {})
		// Given its ID but never stored.
		model.UploadFrom(items[1].Context).BeginSend("lost")
		return append(out, model.AlbumResult{Message: model.Message{ID: "lost", ChatID: chatA.ID}, Err: offline})
	}
	h.runWork()
	j := jobs[1]
	if len(h.k.uploads) != 1 || h.k.uploads[0] != j || j.msg.Status != model.StatusFailed || len(h.toasts) != 1 {
		t.Fatalf("uploads %v, toasts %v", h.k.uploads, h.toasts)
	}
	if ov, _ := j.overlay(); ov != view.OverlayRetry {
		t.Errorf("overlay %v", ov)
	}
	rows := h.s.last(t).rows
	if n := len(rowMessages(rows)); n != 4 || h.k.has("lost") || h.k.stableID("lost") != "lost" {
		t.Fatalf("%d rows, lost known: %v", n, h.k.has("lost"))
	}
	if slices.Contains(h.removed, "/2") {
		t.Fatal("the file of a failed upload is gone")
	}
	first := shape(rows)
	h.sender.send = func(items []model.AlbumItem, _ model.SendOptions) []model.AlbumResult {
		return h.deliver(items, func(string) {})
	}
	j.retry()
	j.retry()
	if j.msg.Status != model.StatusPending || len(h.work) != 1 {
		t.Fatalf("status %v, %d workers", j.msg.Status, len(h.work))
	}
	h.runWork()
	if got := shape(h.s.last(t).rows); !slices.Equal(got, first) || len(h.k.uploads) != 0 {
		t.Fatalf("rows %v, were %v", got, first)
	}
	j.retry() // over
	j.stop()
	if len(h.work) != 0 || len(h.s.last(t).rows) != len(rows) {
		t.Fatal("a finished upload still reacts")
	}
}

func rowMessages(rows []view.Row) []string { return msgIDs(rows) }

func TestUploadDiscard(t *testing.T) {
	h := newUploadHarness(t, false)
	jobs := h.queue(photo("/1"), photo("/2"), photo("/3"))
	jobs[1].item.Still = &videoStill{path: "/2.jpg"}
	jobs[1].stop() // waiting
	if !slices.Equal(h.removed, []string{"/2", "/2.jpg"}) || len(rowMessages(h.s.last(t).rows)) != 4 {
		t.Fatalf("removed %v, rows %v", h.removed, shape(h.s.last(t).rows))
	}
	jobs[0].stop() // on its way: its worker still reads the file
	if slices.Contains(h.removed, "/1") || len(rowMessages(h.s.last(t).rows)) != 3 || len(h.work) != 2 {
		t.Fatalf("removed %v, %d workers", h.removed, len(h.work))
	}
	h.sender.send = func(items []model.AlbumItem, _ model.SendOptions) []model.AlbumResult {
		return h.deliver(items, func(string) {})
	}
	h.runWork()
	if got := rowMessages(h.s.last(t).rows); len(got) != 3 || got[2] != "real-2" || len(h.k.uploads) != 0 {
		t.Fatalf("rows %v", got)
	}
	if slices.Sort(h.removed); !slices.Equal(h.removed, []string{"/1", "/2", "/2.jpg", "/3"}) {
		t.Fatalf("removed %v", h.removed)
	}
}

// Nothing of an account's uploads is left after a logout.
func TestUploadsForgottenOnClose(t *testing.T) {
	h := newUploadHarness(t, false)
	h.sender.send = func(items []model.AlbumItem, _ model.SendOptions) []model.AlbumResult {
		return h.deliver(items, func(string) {})
	}
	h.queue(photo("/1"))
	h.runWork()
	if h.k.stableID("real-1") == "real-1" {
		t.Fatal("the sent file has no row of its own")
	}
	j := h.queue(photo("/2"), photo("/3"))[0]
	a := j.attempt
	h.k.close()
	if h.k.stableID("real-1") != "real-1" || len(h.k.uploads) != 0 || a.BeginSend("late") || h.k.upload(j.msg.ID) != nil {
		t.Fatal("uploads survived")
	}
	h.runWork()
	if len(h.k.sentUploads) != 0 {
		t.Fatalf("a late upload was recorded: %v", h.k.sentUploads)
	}
	if slices.Sort(h.removed); !slices.Equal(h.removed, []string{"/1", "/2", "/3"}) {
		t.Fatalf("removed %v", h.removed)
	}
}

// A chat opened meanwhile shows none of it; back in the first one the
// message is still in its row.
func TestUploadInAnotherChat(t *testing.T) {
	h := newUploadHarness(t, false)
	j := h.queue(photo("/1"))[0]
	h.k.open(chatB)
	h.pump(1)
	calls := len(h.s.rows)
	h.sender.send = func(items []model.AlbumItem, _ model.SendOptions) []model.AlbumResult {
		return h.deliver(items, func(string) {})
	}
	h.runWork()
	if len(h.s.rows) != calls || h.k.has("real-1") {
		t.Fatalf("the other chat was told: %v", shape(h.s.last(t).rows))
	}
	if h.k.rowKey("real-1") != "m_"+j.msg.ID {
		t.Fatalf("key %s", h.k.rowKey("real-1"))
	}
}

func TestUploadOverlay(t *testing.T) {
	h := newUploadHarness(t, false)
	jobs := h.queue(photo("/1"), batchFile{item: stagedItem{Att: model.Attachment{Kind: model.KindSticker, Path: "/s"}}})
	show := func(j *uploadJob) string { ov, p := j.overlay(); return fmt.Sprint(ov, p) }
	none := fmt.Sprint(view.OverlayNone, 0)
	jobs[0].attempt.Progress(30)
	if len(h.timers) != 1 || show(jobs[0]) != none {
		t.Fatalf("%d timers, %s at once", len(h.timers), show(jobs[0]))
	}
	h.timers[0]()
	for _, p := range []int{20, 45, 200} { // never back, never complete
		jobs[0].attempt.Progress(p)
	}
	if got := show(jobs[0]); got != fmt.Sprint(view.OverlayProgress, 99) {
		t.Errorf("photo: %s", got)
	}
	if got := show(jobs[1]); got != none {
		t.Errorf("sticker: %s", got)
	}
	jobs[1].msg.Status = model.StatusFailed
	if ov, _ := jobs[1].overlay(); ov != view.OverlayRetry {
		t.Errorf("failed sticker: %v", ov)
	}
	jobs[0].attempt.BeginSend("real")
	if got := show(jobs[0]); got != none {
		t.Errorf("handed over: %s", got)
	}
}

// describeSender describes files like a backend.
type describeSender struct {
	uploadSender
	err     error
	preview func(att model.Attachment) ([]byte, error)
}

func (d *describeSender) DescribeAttachment(_ context.Context, att model.Attachment) (model.Media, error) {
	return model.Media{Width: 5, State: model.MediaReady, LocalPath: att.Path}, d.err
}
func (d *describeSender) AttachmentPreview(_ context.Context, att model.Attachment) ([]byte, error) {
	return d.preview(att)
}

func TestStagedItemDescribe(t *testing.T) {
	bg := context.Background()
	d := &describeSender{}
	it := stagedItem{Att: model.Attachment{Kind: model.KindVideo, Path: "/v"}}
	if it.describe(bg, d); it.Media.Width != 5 || it.Still == nil {
		t.Errorf("video %+v", it)
	}
	it = stagedItem{Att: model.Attachment{Kind: model.KindImage, Path: "/p"}}
	d.err = model.ErrInvalid
	if it.describe(bg, d); it.Media != (model.Media{}) || it.Still != nil {
		t.Errorf("refused file %+v", it)
	}
	if it.describe(bg, &uploadSender{}); it.Media != (model.Media{}) {
		t.Errorf("no describer %+v", it)
	}
	if it.describe(bg, nil); it.Media != (model.Media{}) {
		t.Errorf("no service %+v", it)
	}
}

// The picture of a video arrives while its message shows, or before.
func TestVideoStills(t *testing.T) {
	withCacheDir(t)
	h := newUploadHarness(t, false)
	video := func(p string) stagedItem {
		return stagedItem{Att: model.Attachment{Kind: model.KindVideo, Path: p}, Still: &videoStill{}}
	}
	d := &describeSender{}
	items := []stagedItem{video("/ok"), imageItem("/image", false), video("/dropped"), video("/none"), video("/fails"), video("/late")}
	items[2].Still.dropped.Store(true)
	d.preview = func(att model.Attachment) ([]byte, error) {
		switch att.Path {
		case "/ok":
			return []byte("jpeg"), nil
		case "/none":
			return nil, nil
		case "/late": // discarded while its picture was made
			items[5].Still.dropped.Store(true)
			return []byte("late"), nil
		case "/fails":
			return nil, errors.New("no decoder")
		}
		t.Errorf("made a picture of %s", att.Path)
		return nil, nil
	}
	j := h.queue(batchFile{item: items[0]})[0]
	h.k.publish(updInPlace)
	old, calls := j.msg.Media, len(h.s.rows)
	h.ctl.makeStills(h.ctx, d, items)
	if j.msg.Media == old || !isOutboxFile(j.msg.Media.ThumbPath) || old.ThumbPath != "" || len(h.s.rows) == calls {
		t.Errorf("shown media %+v, was %+v", j.msg.Media, old)
	}
	for _, i := range []int{3, 4, 5} {
		if items[i].Still.path != "" {
			t.Errorf("%s has %s", items[i].Att.Path, items[i].Still.path)
		}
	}
	if !slices.ContainsFunc(h.removed, isOutboxFile) {
		t.Error("the late picture was kept")
	}
	ctx, cancel := context.WithCancel(h.ctx)
	cancel()
	h.ctl.makeStills(ctx, &describeSender{preview: func(model.Attachment) ([]byte, error) { t.Error("after the end"); return nil, nil }}, []stagedItem{video("/x")})
	h.ctl.makeStills(h.ctx, h.sender, items) // no describer
	j.stop()
	h.sender.send = func([]model.AlbumItem, model.SendOptions) []model.AlbumResult {
		return []model.AlbumResult{{Err: context.Canceled}}
	}
	h.runWork()
	if items[0].Still.path != "" || items[0].Still.ready != nil {
		t.Error("the picture outlived its upload")
	}
}

func TestMediaLoaderAdopt(t *testing.T) {
	l := newMediaLoader(func(f func()) { f() }, nil, nil)
	key := func(chat, path string, w int) textureKey { return textureKey{ChatID: chat, Path: path, W: w} }
	l.cache.Add(key("a", "/staged", 1), cachedTexture{}, 10)
	l.cache.Add(key("a", "/staged", 2), cachedTexture{}, 10)
	l.cache.Add(key("b", "/staged", 3), cachedTexture{}, 10)
	l.cache.Add(key("a", "/other", 4), cachedTexture{}, 10)
	for _, p := range [][2]string{{"", "/x"}, {"/staged", ""}, {"/staged", "/staged"}, {"/unknown", "/x"}} {
		l.adopt("a", p[0], p[1])
	}
	if len(l.cache.items) != 4 {
		t.Fatalf("%d pictures", len(l.cache.items))
	}
	l.adopt("a", "/staged", "/sent")
	for w, want := range map[int]bool{1: true, 2: true, 3: false, 4: false} {
		if _, ok := l.cache.Get(key("a", "/sent", w)); ok != want {
			t.Errorf("size %d: %v", w, ok)
		}
	}
	l.cache = nil
	l.adopt("a", "/staged", "/sent") // no cache
}

// A file on its way is its own download.
func TestDownloadsOfAnUpload(t *testing.T) {
	d := newMediaDownloads(&recSender{}, context.Background(), func(f func()) { t.Error("went to the backend") })
	md := &model.Media{State: model.MediaReady, LocalPath: "/v", ThumbPath: "/t"}
	d.local = func(id string) *model.Media {
		if id == "upload" {
			return md
		}
		return nil
	}
	var got model.Media
	d.Fetch("a", "upload", func(m model.Media, err error) { got = m })()
	thumb := ""
	d.Thumbnail("a", "upload", func(p string) { thumb = p })()
	if got != *md || thumb != "/t" {
		t.Fatalf("%+v, %q", got, thumb)
	}
	md.ThumbPath = "/later" // not remembered
	if d.Thumbnail("a", "upload", func(p string) { thumb = p }); thumb != "/later" {
		t.Fatalf("thumbnail %q", thumb)
	}
}
