package gtkui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
		stopped := false
		h.timers = append(h.timers, func() {
			if !stopped {
				f()
			}
		})
		return func() { stopped = true }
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
	h.sender.send = func(items []model.AlbumItem, _ model.SendOptions) []model.AlbumResult {
		if items[0].Context.Err() == nil {
			t.Error("still being uploaded")
		}
		return h.deliver(items, func(string) {})
	}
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
	if got := show(jobs[0]); got != none {
		t.Fatalf("%s at once", got)
	}
	for _, f := range h.timers {
		f()
	}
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
	if _, ok := l.cache.Get(key("b", "/sent", 3)); ok {
		t.Error("a picture of another chat")
	}
	if l.cache.cost != 60 {
		t.Errorf("cost %d", l.cache.cost)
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

// A message that was stored and then not delivered shows its own failure.
func TestUploadStoredButNotDelivered(t *testing.T) {
	h := newUploadHarness(t, false)
	h.queue(photo("/1"))
	h.sender.send = func(items []model.AlbumItem, _ model.SendOptions) []model.AlbumResult {
		m := h.message("real-1", items[0].Attachment)
		model.UploadFrom(items[0].Context).BeginSend(m.ID)
		stored := m
		h.k.apply(model.Event{Type: model.EventNewMessage, ChatID: chatA.ID, Message: &stored})
		h.k.apply(model.Event{Type: model.EventMessageStatus, ChatID: chatA.ID, MessageIDs: []string{m.ID}, NewStatus: model.StatusFailed})
		m.Status = model.StatusFailed
		return []model.AlbumResult{{Message: m, Err: model.ErrOffline}}
	}
	h.runWork()
	if ids := rowFiles(h.s.last(t).rows); len(h.k.uploads) != 0 || len(ids) != 3 || ids[2] != "real-1" || !slices.Contains(h.removed, "/1") {
		t.Fatalf("files %v, %d uploads, removed %v", ids, len(h.k.uploads), h.removed)
	}
	if m, _ := h.k.message(chatA.ID, "real-1"); m.Status != model.StatusFailed {
		t.Fatalf("status %v", m.Status)
	}
}

// A photo deleted while the rest of its album is still sent is gone.
func TestUploadedMessageDeletedMeanwhile(t *testing.T) {
	h := newUploadHarness(t, true)
	h.queue(photo("/1"), photo("/2"), photo("/3"))
	h.sender.send = func(items []model.AlbumItem, _ model.SendOptions) []model.AlbumResult {
		first := h.deliver(items[:1], func(string) {})
		h.k.apply(model.Event{Type: model.EventMessageRemoved, ChatID: chatA.ID, MessageIDs: []string{"real-1"}})
		if ids := rowFiles(h.s.last(t).rows); slices.Contains(ids, "real-1") || len(ids) != 4 {
			t.Errorf("after the deletion: %v", ids)
		}
		return append(first, h.deliver(items[1:], func(string) {})...)
	}
	h.runWork()
	if ids := rowFiles(h.s.last(t).rows); !slices.Equal(ids[2:], []string{"real-2", "real-3"}) {
		t.Fatalf("files %v", ids)
	}
}

// rowFiles lists the message IDs of the rows and of the albums' files.
func rowFiles(rows []view.Row) []string {
	var out []string
	for _, r := range rows {
		switch {
		case r.Kind != view.RowMessage:
		case len(r.Album) > 0:
			for _, m := range r.Album {
				out = append(out, m.ID)
			}
		default:
			out = append(out, r.Msg.ID)
		}
	}
	return out
}

// Sent while another chat was open and older than the page loaded then: it
// is not shown as if it were still on its way.
func TestUploadSentUnseen(t *testing.T) {
	h := newUploadHarness(t, true)
	h.queue(photo("/1"), photo("/2"))
	h.sender.send = func(items []model.AlbumItem, _ model.SendOptions) []model.AlbumResult {
		h.k.open(chatB)
		h.pump(1)
		out := h.deliver(items[:1], func(string) {})
		h.k.open(chatA) // the stub's page has neither
		h.pump(1)
		if ids := rowFiles(h.s.last(t).rows); len(ids) != 3 || !strings.HasPrefix(ids[2], "upload-") {
			t.Errorf("files %v", ids)
		}
		return append(out, h.deliver(items[1:], func(string) {})...)
	}
	h.runWork()
}

// The end of an upload does not take the user away from what they read:
// only sending does.
func TestUploadEndKeepsTheScrollPosition(t *testing.T) {
	h := newUploadHarness(t, true)
	h.queue(photo("/1"), photo("/2"))
	n := len(h.s.rows)
	h.sender.send = func(items []model.AlbumItem, _ model.SendOptions) []model.AlbumResult {
		return h.deliver(items, func(string) {})
	}
	h.runWork()
	for _, c := range h.s.rows[n:] {
		if c.upd != updInPlace {
			t.Fatalf("published with %v", c.upd)
		}
	}
}

func (h *uploadHarness) window(b *windowBackend) {
	h.k.c.Backend = b
	h.k.open(chatA)
	h.pump(1)
	h.k.showWindow("a0100", func(bool) {})
	h.pump(1)
	if !h.k.hasNewer {
		h.t.Fatal("not detached")
	}
}

func TestUploadEndKeepsTheHistoryWindow(t *testing.T) {
	h := newUploadHarness(t, false)
	b := newWindowBackend(mkMsgs(chatA.ID, 300, h.now.Add(-time.Hour), "a"))
	h.queue(photo("/1"))
	h.window(b)
	first, calls := shape(h.s.last(t).rows), len(b.fetches)
	h.sender.send = func(items []model.AlbumItem, _ model.SendOptions) []model.AlbumResult {
		return h.deliver(items, func(stage string) {
			if stage == "begun" {
				b.add(h.message("real-1", items[0].Attachment))
			}
		})
	}
	h.runWork()
	if !h.k.hasNewer || len(b.fetches) != calls || !slices.Equal(shape(h.s.last(t).rows), first) {
		t.Fatalf("left the window: detached %v, %d fetches", h.k.hasNewer, len(b.fetches)-calls)
	}
}

// Files on their way show again as soon as the newest message does.
func TestUploadShowsAfterTheHistoryWindow(t *testing.T) {
	for name, after := range map[string]int{"last page": 20, "empty page": 0} {
		t.Run(name, func(t *testing.T) {
			h := newUploadHarness(t, false)
			all := mkMsgs(chatA.ID, 300, h.now.Add(-time.Hour), "a")
			b := newWindowBackend(all)
			j := h.queue(photo("/1"))[0]
			h.window(b)
			h.k.windowEnd = model.CursorOf(all[len(all)-1-after])
			if !h.k.loadNewer() {
				t.Fatal("no newer page")
			}
			h.pump(1)
			if h.k.hasNewer {
				t.Fatal("still detached")
			}
			if ids := rowFiles(h.s.last(t).rows); ids[len(ids)-1] != j.msg.ID {
				t.Fatalf("last row %s", ids[len(ids)-1])
			}
		})
	}
}

// A failed file stays where it failed; what is sent later goes below it.
func TestFailedUploadKeepsItsPlace(t *testing.T) {
	h := newUploadHarness(t, true)
	bad := h.queue(photo("/bad"))[0]
	h.sender.send = func([]model.AlbumItem, model.SendOptions) []model.AlbumResult {
		h.now = h.now.Add(time.Minute) // it took a while, and an answer came meanwhile
		h.k.apply(model.Event{Type: model.EventNewMessage, Message: &model.Message{ID: "in", ChatID: chatA.ID, SenderID: chatA.ID, At: h.now.Add(time.Second), Text: "x"}})
		return []model.AlbumResult{{Err: model.ErrOffline}}
	}
	h.runWork()
	h.now = h.now.Add(24 * time.Hour)
	good := h.queue(photo("/good"))[0]
	want := []string{"a0000", "a0001", "in", bad.msg.ID}
	if ids := rowFiles(h.s.last(t).rows); !slices.Equal(ids, append(want, good.msg.ID)) {
		t.Fatalf("files %v", ids)
	}
	h.sender.send = func(items []model.AlbumItem, _ model.SendOptions) []model.AlbumResult {
		return h.deliver(items, func(string) {})
	}
	h.runWork()
	if ids := rowFiles(h.s.last(t).rows); !slices.Equal(ids, append(want, "real-1")) {
		t.Fatalf("files %v", ids)
	}
	days := func() (n int) {
		seen := map[string]bool{}
		for _, r := range h.s.last(t).rows {
			if strings.HasPrefix(r.Key, "d_") {
				if n++; seen[r.Key] {
					t.Errorf("day %s twice", r.Key)
				}
				seen[r.Key] = true
			}
		}
		return n
	}
	if days() != 2 {
		t.Errorf("%d days", days())
	}
	// Sent again it is a new message.
	bad.retry()
	if ids := rowFiles(h.s.last(t).rows); ids[len(ids)-1] != bad.msg.ID || bad.msg.At.Before(h.now) || days() != 2 {
		t.Fatalf("files %v at %v, %d days", ids, bad.msg.At, days())
	}
}

// Not in the loaded part of the history: it shows when that is paged in.
func TestFailedUploadOlderThanTheLoadedPage(t *testing.T) {
	h := newUploadHarness(t, false)
	j := h.queue(photo("/1"))[0]
	h.sender.send = func([]model.AlbumItem, model.SendOptions) []model.AlbumResult {
		return []model.AlbumResult{{Err: model.ErrOffline}}
	}
	h.runWork()
	j.msg.At = h.k.msgs[0].At.Add(-time.Minute)
	for _, more := range []bool{true, false} {
		h.k.hasMore = more
		h.k.publish(updInPlace)
		ids := rowFiles(h.s.last(t).rows)
		if slices.Contains(ids, j.msg.ID) == more || !more && ids[0] != j.msg.ID {
			t.Errorf("more history %v: files %v", more, ids)
		}
	}
}

// A file waiting past midnight belongs to the day of the newest message.
func TestUploadPastMidnight(t *testing.T) {
	h := newUploadHarness(t, false)
	j := h.queue(photo("/1"))[0]
	at := h.now.Add(24 * time.Hour)
	h.k.apply(model.Event{Type: model.EventNewMessage, Message: &model.Message{ID: "in", ChatID: chatA.ID, SenderID: chatA.ID, At: at, Text: "x"}})
	rows := h.s.last(t).rows
	if last := rows[len(rows)-1]; last.Msg == nil || last.Msg.ID != j.msg.ID || !last.Msg.At.Equal(at) || rows[len(rows)-2].Kind != view.RowMessage {
		t.Fatalf("rows %v, last at %v", rowFiles(rows), last.Msg.At)
	}
}

// A file of an album that cannot be sent says so at once, not when the
// others are through, and may be sent again meanwhile.
func TestAlbumFileFails(t *testing.T) {
	h := newUploadHarness(t, true)
	jobs := h.queue(photo("/1"), photo("/2"), photo("/3"))
	b := jobs[1]
	h.sender.send = func(items []model.AlbumItem, _ model.SendOptions) []model.AlbumResult {
		model.UploadFrom(items[1].Context).Fail(model.ErrInvalid)
		if b.msg.Status != model.StatusFailed || len(h.toasts) != 1 {
			t.Errorf("status %v, toasts %v", b.msg.Status, h.toasts)
		}
		want := shape(h.s.last(t).rows)
		if len(want) != 4 || !strings.Contains(want[3], " ×2 ") {
			t.Errorf("rows %v", want)
		}
		sent := h.deliver([]model.AlbumItem{items[0], items[2]}, func(stage string) {
			if got := shape(h.s.last(t).rows); !slices.Equal(got, want) {
				t.Errorf("%s: rows %v, were %v", stage, got, want)
			}
		})
		b.retry()
		return []model.AlbumResult{sent[0], {Err: model.ErrInvalid}, sent[1]}
	}
	h.runWork()
	if b.msg.Status != model.StatusPending || len(h.toasts) != 1 || slices.Contains(h.removed, "/2") || len(h.work) != 1 {
		t.Fatalf("status %v, toasts %v, removed %v, %d workers", b.msg.Status, h.toasts, h.removed, len(h.work))
	}
	h.sender.send = func(items []model.AlbumItem, _ model.SendOptions) []model.AlbumResult {
		return h.deliver(items, func(string) {})
	}
	h.runWork()
	if ids := rowFiles(h.s.last(t).rows); !slices.Equal(ids[2:], []string{"real-1", "real-2", "real-3"}) || len(h.k.uploads) != 0 {
		t.Fatalf("files %v", ids)
	}
}

func TestRetryDelaysTheRing(t *testing.T) {
	h := newUploadHarness(t, false)
	j := h.queue(photo("/1"))[0]
	h.sender.send = func([]model.AlbumItem, model.SendOptions) []model.AlbumResult {
		return []model.AlbumResult{{Err: model.ErrOffline}}
	}
	h.runWork()
	old := h.timers
	j.retry()
	for _, f := range old {
		f() // of the first attempt
	}
	if ov, _ := j.overlay(); ov != view.OverlayNone {
		t.Fatalf("overlay %v right after the retry", ov)
	}
	for _, f := range h.timers[len(old):] {
		f()
	}
	if ov, _ := j.overlay(); ov != view.OverlayProgress {
		t.Fatalf("overlay %v later", ov)
	}
}

// Windows keeps a file that a player has open: it is deleted later.
func TestRemoveTempLater(t *testing.T) {
	old := removeRetries
	removeRetries = []time.Duration{time.Millisecond, 30 * time.Millisecond, 30 * time.Millisecond}
	t.Cleanup(func() { removeRetries = old })
	p := filepath.Join(t.TempDir(), "busy")
	inside := filepath.Join(p, "x")
	if err := os.MkdirAll(inside, 0o700); err != nil { // cannot be removed while not empty
		t.Fatal(err)
	}
	removeTemp(p)
	if _, err := os.Stat(p); err != nil {
		t.Fatal(err)
	}
	os.Remove(inside)
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if _, err := os.Stat(p); errors.Is(err, os.ErrNotExist) {
			break
		}
		if time.Now().After(end) {
			t.Fatal("never removed")
		}
	}
	removeTemp(p) // gone already
}
