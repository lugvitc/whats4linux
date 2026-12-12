package fake

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// progressEvents collects EventMediaProgress for (chat, id) until Ready or
// Failed.
func progressEvents(t *testing.T, b *Backend, chatID, id string) []model.Media {
	t.Helper()
	var out []model.Media
	for {
		ev := waitFor(t, b, isType(model.EventMediaProgress))
		if ev.ChatID != chatID || ev.MessageIDs[0] != id {
			continue
		}
		out = append(out, *ev.Media)
		if ev.Media.State == model.MediaReady || ev.Media.State == model.MediaFailed {
			return out
		}
	}
}

func TestFetchMediaReady(t *testing.T) {
	b := newMB(t, "m4")
	md, err := b.FetchMedia(bg, M4ChatID, M4MsgImage)
	if err != nil || md.State != model.MediaReady || md.LocalPath == "" {
		t.Fatalf("%+v %v", md, err)
	}
	noEvent(t, b)
	_, err = b.FetchMedia(bg, M4ChatID, "m4-c-01") // text
	wantErr(t, err, model.ErrNotFound)
	_, err = b.FetchMedia(bg, M4ChatID, "nope")
	wantErr(t, err, model.ErrNotFound)
	_, err = b.FetchMedia(bg, M4GroupID, M4MsgExpired)
	wantErr(t, err, model.ErrExpired)
}

func TestFetchMediaRemote(t *testing.T) {
	b := newMB(t, "m4")
	before := msgOf(t, b, M4GroupID, M4MsgRemote).Media
	md, err := b.FetchMedia(bg, M4GroupID, M4MsgRemote)
	if err != nil || md.State != model.MediaReady || md.LocalPath == "" || md.Progress != 0 {
		t.Fatalf("%+v %v", md, err)
	}
	evs := progressEvents(t, b, M4GroupID, M4MsgRemote)
	var got []int
	for _, e := range evs[:len(evs)-1] {
		if e.State != model.MediaDownloading {
			t.Fatalf("state %v", e.State)
		}
		got = append(got, e.Progress)
	}
	if len(got) != 3 || got[0] != 0 || got[1] != 40 || got[2] != 80 {
		t.Fatalf("progress %v", got)
	}
	after := msgOf(t, b, M4GroupID, M4MsgRemote).Media
	if before.State != model.MediaRemote || before.LocalPath != "" || after == before || after.LocalPath != md.LocalPath {
		t.Fatalf("copy-on-write: before %+v after %+v", before, after)
	}
	if data, err := os.ReadFile(md.LocalPath); err != nil || len(data) != int(md.Size) {
		t.Fatalf("file %v", err)
	}
	// cached now
	if again, err := b.FetchMedia(bg, M4GroupID, M4MsgRemote); err != nil || again != md {
		t.Fatalf("again %+v %v", again, err)
	}
}

func TestFetchMediaDownloadingResumes(t *testing.T) {
	b := newMB(t, "m4")
	if _, err := b.FetchMedia(bg, M4GroupID, M4MsgDownloading); err != nil {
		t.Fatal(err)
	}
	evs := progressEvents(t, b, M4GroupID, M4MsgDownloading)
	if len(evs) != 2 || evs[0].Progress != 80 {
		t.Fatalf("events %+v", evs)
	}
}

func TestFetchMediaFailsOnce(t *testing.T) {
	b := newMB(t, "m4")
	_, err := b.FetchMedia(bg, M4GroupID, M4MsgFailed)
	if !errors.Is(err, errDownload) {
		t.Fatalf("first fetch %v", err)
	}
	if evs := progressEvents(t, b, M4GroupID, M4MsgFailed); evs[len(evs)-1].State != model.MediaFailed {
		t.Fatalf("events %+v", evs)
	}
	if md, err := b.FetchMedia(bg, M4GroupID, M4MsgFailed); err != nil || md.State != model.MediaReady {
		t.Fatalf("retry %+v %v", md, err)
	}
}

func TestFetchMediaCancelRestores(t *testing.T) {
	b := newTB(t, Options{Scenario: "m4", Seed: 1, MediaDir: t.TempDir(), StatusStep: time.Hour})
	ctx, cancel := context.WithCancel(bg)
	done := make(chan error)
	go func() { _, err := b.FetchMedia(ctx, M4GroupID, M4MsgRemote); done <- err }()
	if ev := waitFor(t, b, isType(model.EventMediaProgress)); ev.Media.State != model.MediaDownloading {
		t.Fatalf("first %+v", ev.Media)
	}
	// a second fetch waits for the first; its own cancel returns at once
	ctx2, cancel2 := context.WithTimeout(bg, 20*time.Millisecond)
	defer cancel2()
	if _, err := b.FetchMedia(ctx2, M4GroupID, M4MsgRemote); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waiter %v", err)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel %v", err)
	}
	if ev := waitFor(t, b, isType(model.EventMediaProgress)); ev.Media.State != model.MediaRemote {
		t.Fatalf("restored %+v", ev.Media)
	}
	if md := msgOf(t, b, M4GroupID, M4MsgRemote).Media; md.State != model.MediaRemote {
		t.Fatalf("stored %+v", md)
	}
	_, err := b.FetchMedia(cancelled(), M4GroupID, M4MsgRemote)
	wantErr(t, err, context.Canceled)
}

func TestFetchMediaClose(t *testing.T) {
	b, err := New(Options{Scenario: "m4", MediaDir: t.TempDir(), AvatarDir: t.TempDir(), StatusStep: time.Hour, Now: func() time.Time { return fixedNow }})
	if err != nil {
		t.Fatal(err)
	}
	first, second := make(chan error), make(chan error)
	go func() { _, err := b.FetchMedia(bg, M4GroupID, M4MsgRemote); first <- err }()
	waitFor(t, b, isType(model.EventMediaProgress))
	go func() { _, err := b.FetchMedia(bg, M4GroupID, M4MsgRemote); second <- err }()
	time.Sleep(20 * time.Millisecond)
	go b.Close()
	for _, ch := range []chan error{first, second} {
		if err := <-ch; !errors.Is(err, ErrClosed) {
			t.Fatalf("close %v", err)
		}
	}
}

func TestFetchMediaConcurrentShare(t *testing.T) {
	b := newMB(t, "m4")
	var wg sync.WaitGroup
	paths := make([]string, 8)
	for i := range paths {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			md, err := b.FetchMedia(bg, M4ChatID, M4MsgDocLongName)
			if err != nil {
				t.Error(err)
			}
			paths[i] = md.LocalPath
		}(i)
	}
	wg.Wait()
	n := 0
	for {
		select {
		case ev := <-b.Events():
			if ev.Type == model.EventMediaProgress && ev.Media.State == model.MediaDownloading && ev.Media.Progress == 0 {
				n++
			}
			continue
		default:
		}
		break
	}
	if n != 1 {
		t.Fatalf("downloads started %d", n)
	}
	for _, p := range paths {
		if p == "" || p != paths[0] {
			t.Fatalf("paths %v", paths)
		}
	}
}

func TestFetchMediaMessageRemoved(t *testing.T) {
	b := newTB(t, Options{Scenario: "m4", Seed: 1, MediaDir: t.TempDir(), StatusStep: 30 * time.Millisecond})
	done := make(chan error)
	go func() { _, err := b.FetchMedia(bg, M4GroupID, M4MsgRemote); done <- err }()
	waitFor(t, b, isType(model.EventMediaProgress))
	if err := b.DeleteForMe(bg, M4GroupID, []string{M4MsgRemote}); err != nil {
		t.Fatal(err)
	}
	wantErr(t, <-done, model.ErrNotFound)

	// removed during the last step
	b.mu.Lock()
	b.msgs["gone"] = nil
	b.mu.Unlock()
	if _, err := b.download(bg, msgKey{"gone", "x"}, model.Media{State: model.MediaDownloading, Progress: 80}, "/x"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("last step %v", err)
	}
}

func TestMediaThumbnailAndFileName(t *testing.T) {
	b := newMB(t, "m4")
	p, err := b.MediaThumbnail(bg, M4ChatID, M4MsgImage)
	if err != nil || !strings.HasSuffix(p, "m4-image-thumb.png") {
		t.Fatalf("%q %v", p, err)
	}
	if p, err := b.MediaThumbnail(bg, M4ChatID, M4MsgSticker); p != "" || err != nil {
		t.Fatalf("sticker %q %v", p, err)
	}
	_, err = b.MediaThumbnail(bg, M4ChatID, "m4-c-01")
	wantErr(t, err, model.ErrNotFound)
	want := map[string]string{
		M4MsgImage:   "IMG-20261211-WA-m4-image.png",
		M4MsgVideo:   "VID-20261211-WA-m4-video.webm",
		M4MsgVoice:   "PTT-20261211-WA-m4-voice.wav",
		M4MsgAudio:   "Morning Raga.wav",
		M4MsgSticker: "STK-20261211-WA-m4-sticker.png",
		M4MsgDoc:     "Quarterly_Report_Q3_2026.pdf",
	}
	for id, w := range want {
		if got, err := b.MediaFileName(bg, M4ChatID, id); err != nil || got != w {
			t.Errorf("%s: %q %v, want %q", id, got, err, w)
		}
	}
	b.mu.Lock()
	i, _ := b.msgIndexLocked(M4ChatID, M4MsgAudio)
	md := *b.msgs[M4ChatID][i].Media
	md.FileName = ""
	b.msgs[M4ChatID][i].Media = &md
	b.mu.Unlock()
	if got, _ := b.MediaFileName(bg, M4ChatID, M4MsgAudio); got != "AUD-20261211-WA-m4-audio.wav" {
		t.Errorf("audio %q", got)
	}
	_, err = b.MediaFileName(bg, M4ChatID, "nope")
	wantErr(t, err, model.ErrNotFound)
	if filePrefix(model.Message{Kind: model.KindDocument}) != "DOC" {
		t.Error("doc prefix")
	}
}

func TestSanitizeFileName(t *testing.T) {
	long := strings.Repeat("ü", 150) + ".pdf"
	cases := []struct{ in, ext, want string }{
		{"../../etc/passwd", ".bin", "_.._etc_passwd.bin"},
		{"a/b\\c:d*e?f\"g<h>i|j", ".txt", "a_b_c_d_e_f_g_h_i_j.txt"},
		{"\x00name", ".bin", "_name.bin"},
		{".hidden", ".png", "hidden.png"},
		{"  . ", ".png", "file.png"},
		{"", ".pdf", "file.pdf"},
		{"report.pdf", ".bin", "report.pdf"},
		{"bad\xffutf8", ".bin", "bad_utf8.bin"},
	}
	for _, c := range cases {
		if got := sanitizeFileName(c.in, c.ext); got != c.want {
			t.Errorf("%q -> %q, want %q", c.in, got, c.want)
		}
	}
	got := sanitizeFileName(long, ".bin")
	if len(got) > maxFileNameBytes || !strings.HasSuffix(got, ".pdf") || !utf8Valid(got) {
		t.Errorf("long -> %d bytes %q", len(got), got[len(got)-8:])
	}
	odd := strings.Repeat("a", 250) + "." + strings.Repeat("x", 20)
	if got := sanitizeFileName(odd, ".bin"); len(got) != maxFileNameBytes || !strings.HasSuffix(got, ".bin") {
		t.Errorf("long ext -> %d %q", len(got), got[len(got)-6:])
	}
	if fileExt("a.tar-gz") != "" || fileExt("a.") != "" || fileExt("a.PDF") != ".PDF" {
		t.Error("fileExt")
	}
}

func utf8Valid(s string) bool { return strings.ToValidUTF8(s, "!") == s }

func TestSaveMediaAs(t *testing.T) {
	b := newMB(t, "m4")
	dir := t.TempDir()
	dest := filepath.Join(dir, "out.pdf")
	if err := b.SaveMediaAs(bg, M4ChatID, M4MsgDocLongName, dest); err != nil { // downloads first
		t.Fatal(err)
	}
	src := msgOf(t, b, M4ChatID, M4MsgDocLongName).Media.LocalPath
	a, _ := os.ReadFile(src)
	c, _ := os.ReadFile(dest)
	if !bytes.Equal(a, c) || !bytes.HasPrefix(c, []byte("%PDF-")) {
		t.Fatal("copy differs")
	}
	if fi, _ := os.Stat(dest); fi.Mode().Perm() != 0o644 {
		t.Fatalf("mode %v", fi.Mode())
	}
	// overwrite an existing regular file
	if err := b.SaveMediaAs(bg, M4ChatID, M4MsgImage, dest); err != nil {
		t.Fatal(err)
	}
	// saving onto the source itself is a no-op
	img := msgOf(t, b, M4ChatID, M4MsgImage).Media.LocalPath
	if err := b.SaveMediaAs(bg, M4ChatID, M4MsgImage, img); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	target := filepath.Join(dir, "target")
	os.WriteFile(target, []byte("keep"), 0o600)
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "relative/x.png", dir, link, filepath.Join(dir, "missing", "x.png"), "/tmp/a\x00b"} {
		wantErr(t, b.SaveMediaAs(bg, M4ChatID, M4MsgImage, bad), model.ErrInvalid)
	}
	if data, _ := os.ReadFile(target); string(data) != "keep" {
		t.Fatal("symlink followed")
	}
	wantErr(t, b.SaveMediaAs(bg, M4GroupID, M4MsgExpired, filepath.Join(dir, "e.png")), model.ErrExpired)
	wantErr(t, b.SaveMediaAs(cancelled(), M4ChatID, M4MsgImage, dest), context.Canceled)
	// unreadable source
	b.mu.Lock()
	i, _ := b.msgIndexLocked(M4ChatID, M4MsgImage)
	md := *b.msgs[M4ChatID][i].Media
	md.LocalPath = filepath.Join(dir, "vanished.png")
	b.msgs[M4ChatID][i].Media = &md
	b.mu.Unlock()
	if err := b.SaveMediaAs(bg, M4ChatID, M4MsgImage, filepath.Join(dir, "v.png")); err == nil {
		t.Fatal("missing source")
	}
	// unwritable destination directory
	ro := t.TempDir()
	os.Chmod(ro, 0o500)
	t.Cleanup(func() { os.Chmod(ro, 0o700) })
	if os.Getuid() != 0 {
		if err := b.SaveMediaAs(bg, M4ChatID, M4MsgDoc, filepath.Join(ro, "x.pdf")); err == nil {
			t.Fatal("read-only dir")
		}
	}
}

func TestSendMedia(t *testing.T) {
	b := newMB(t, "m4")
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	png := write("pic.png", genPNG(30, 20, 1, 1, false))
	wav := write("a.wav", genWAV(time.Second))
	pdf := write("doc", genPDF("x"))
	webm := write("v.webm", sampleWebM)
	txt := write("notes.txt", []byte("hello"))
	empty := write("empty.png", nil)

	m, err := b.SendMedia(bg, M4ChatID, model.Attachment{Kind: model.KindImage, Path: png, Caption: "*hi* there"}, model.SendOptions{QuotedID: M4MsgImage})
	if err != nil {
		t.Fatal(err)
	}
	if m.Kind != model.KindImage || m.Text != "hi there" || len(m.Entities) != 1 || m.Media.Width != 30 || m.Media.Height != 20 ||
		m.Media.Mime != "image/png" || m.Media.State != model.MediaReady || m.Quote == nil || m.Status != model.StatusPending {
		t.Fatalf("image %+v media %+v", m, m.Media)
	}
	// The sent file is copied into MediaDir (as the real backend copies it
	// into its cache): deleting the attachment keeps the bubble's file.
	if m.Media.LocalPath == png || filepath.Dir(m.Media.LocalPath) != filepath.Join(b.opts.MediaDir, "sent") ||
		m.Media.ThumbPath != m.Media.LocalPath || filepath.Ext(m.Media.LocalPath) != ".png" {
		t.Fatalf("not copied into MediaDir: %q thumb %q", m.Media.LocalPath, m.Media.ThumbPath)
	}
	if fi, err := os.Stat(m.Media.LocalPath); err != nil || fi.Mode().Perm() != 0o600 || fi.Size() != m.Media.Size {
		t.Fatalf("copy %v %v", fi, err)
	}
	if ev := waitFor(t, b, isType(model.EventNewMessage)); ev.Message.Media != m.Media {
		t.Fatal("echo without the media")
	}
	ok := []model.Attachment{
		{Kind: model.KindAudio, Path: wav, Voice: true, Caption: "ignored"},
		{Kind: model.KindDocument, Path: pdf, FileName: "../Report"},
		{Kind: model.KindDocument, Path: txt},
		{Kind: model.KindVideo, Path: webm, GIF: true, Caption: "loop"},
		{Kind: model.KindSticker, Path: png},
		{Kind: model.KindImage, Path: png, Mime: "image/png; x=y"},
	}
	for _, a := range ok {
		m, err := b.SendMedia(bg, M4ChatID, a, model.SendOptions{})
		if err != nil {
			t.Fatalf("%+v: %v", a, err)
		}
		switch a.Kind {
		case model.KindAudio:
			if m.Text != "" || !m.Media.Voice || m.Media.Mime != "audio/wave" {
				t.Errorf("audio %+v %+v", m, m.Media)
			}
		case model.KindDocument:
			if m.FileName == "" || m.FileName != m.Media.FileName || strings.Contains(m.FileName, "/") {
				t.Errorf("doc %q", m.FileName)
			}
		case model.KindVideo:
			if !m.Media.GIF || m.Text != "loop" || m.Media.Mime != "video/webm" {
				t.Errorf("video %+v", m.Media)
			}
		}
	}
	bad := []model.Attachment{
		{Kind: model.KindText, Path: png},
		{Kind: model.KindImage, Path: png, Voice: true},
		{Kind: model.KindAudio, Path: wav, GIF: true},
		{Kind: model.KindImage},
		{Kind: model.KindImage, Path: filepath.Join(dir, "missing.png")},
		{Kind: model.KindImage, Path: dir},
		{Kind: model.KindImage, Path: empty},
		{Kind: model.KindImage, Path: wav},
		{Kind: model.KindVideo, Path: png},
		{Kind: model.KindAudio, Path: png},
		{Kind: model.KindSticker, Path: write("s.gif", []byte("GIF89a\x01\x00\x01\x00"))},
		{Kind: model.KindImage, Path: png, Caption: strings.Repeat("a", maxTextBytes+1)},
	}
	for _, a := range bad {
		if _, err := b.SendMedia(bg, M4ChatID, a, model.SendOptions{}); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("%+v: %v", a.Kind, err)
		}
	}
	sentDir := filepath.Join(b.opts.MediaDir, "sent")
	before, _ := os.ReadDir(sentDir)
	_, err = b.SendMedia(bg, "nope", model.Attachment{Kind: model.KindImage, Path: png}, model.SendOptions{})
	wantErr(t, err, model.ErrNotFound)
	if after, _ := os.ReadDir(sentDir); len(after) != len(before) {
		t.Fatalf("a failed send left its copy: %d → %d files", len(before), len(after))
	}
	_, err = b.SendMedia(cancelled(), M4ChatID, model.Attachment{Kind: model.KindImage, Path: png}, model.SendOptions{})
	wantErr(t, err, context.Canceled)
}

func TestMediaHelpers(t *testing.T) {
	if extOf("application/x-unknown") != ".bin" || extOf("AUDIO/OGG; codecs=opus") != ".ogg" {
		t.Error("extOf")
	}
	if !mimeFits(model.KindDocument, "application/zip") || mimeFits(model.KindDocument, "") {
		t.Error("document mime")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "data.json")
	os.WriteFile(p, []byte("{\"a\": 1}"), 0o600)
	if mt, err := detectMime(p); err != nil || mt != "application/json" {
		t.Errorf("by extension %q %v", mt, err)
	}
	if _, err := detectMime(filepath.Join(dir, "missing")); err == nil {
		t.Error("missing file")
	}
	if _, err := detectMime(dir); err == nil {
		t.Error("directory")
	}
	if _, err := mediaOf(model.Attachment{Kind: model.KindDocument, Path: dir + "/../" + filepath.Base(dir)}); !errors.Is(err, model.ErrInvalid) {
		t.Error("dir as document")
	}
}

func TestSendMediaCopy(t *testing.T) {
	src := filepath.Join(t.TempDir(), "pic.png")
	if err := os.WriteFile(src, genPNG(4, 4, 1, 1, false), 0o600); err != nil {
		t.Fatal(err)
	}
	att := model.Attachment{Kind: model.KindImage, Path: src}

	// The copy outlives the attachment (a pasted image's temp file).
	b := newMB(t, "m4")
	m, err := b.SendMedia(bg, M4ChatID, att, model.SendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	m2, err := b.SendMedia(bg, M4ChatID, att, model.SendOptions{})
	if err != nil || m2.Media.LocalPath == m.Media.LocalPath {
		t.Fatalf("second send shares the copy: %v", err)
	}
	keep, _ := os.ReadFile(src)
	os.Remove(src)
	if data, err := os.ReadFile(m.Media.LocalPath); err != nil || !bytes.Equal(data, keep) {
		t.Fatalf("copy lost with the source: %v", err)
	}
	os.WriteFile(src, keep, 0o600)

	// No MediaDir (no scenario files): the attachment's own path is kept.
	b0 := newMB(t, "m4")
	b0.opts.MediaDir = ""
	if m, err := b0.SendMedia(bg, M4ChatID, att, model.SendOptions{}); err != nil || m.Media.LocalPath != src {
		t.Fatalf("no MediaDir: %q %v", m.Media.LocalPath, err)
	}

	// MediaDir unusable (a file where the sent folder goes): the send fails,
	// nothing is stored.
	bf := newMB(t, "m4")
	if err := os.WriteFile(filepath.Join(bf.opts.MediaDir, "sent"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := bf.SendMedia(bg, M4ChatID, att, model.SendOptions{}); err == nil {
		t.Fatal("sent without a copy")
	}

	// A symlinked sent folder is refused (never written through).
	bl := newMB(t, "m4")
	if err := os.Symlink(t.TempDir(), filepath.Join(bl.opts.MediaDir, "sent")); err != nil {
		t.Fatal(err)
	}
	if _, err := bl.SendMedia(bg, M4ChatID, att, model.SendOptions{}); err == nil {
		t.Fatal("wrote through a symlinked folder")
	}

	// The source vanishing after validation fails the copy.
	if _, err := copySent(bf.opts.MediaDir+"-none", filepath.Join(t.TempDir(), "gone.png"), 1<<20); err == nil {
		t.Fatal("copied a missing file")
	}
	// A source that is not readable fails too (and leaves no partial copy).
	dir := t.TempDir()
	unread := filepath.Join(t.TempDir(), "unread.png")
	os.WriteFile(unread, keep, 0o000)
	if os.Geteuid() != 0 {
		if _, err := copySent(dir, unread, 1<<20); err == nil {
			t.Fatal("copied an unreadable file")
		}
		if ents, _ := os.ReadDir(filepath.Join(dir, "sent")); len(ents) != 0 {
			t.Fatalf("partial copy left: %v", ents)
		}
	}
}

func TestCopySentExtAndLimit(t *testing.T) {
	dir := t.TempDir()
	for name, ext := range map[string]string{"a.png": ".png", "b.p g": "", "c": "", "d.toolongextension": "", "e.PDF": ".PDF"} {
		src := filepath.Join(t.TempDir(), name)
		os.WriteFile(src, []byte("x"), 0o600)
		if p, err := copySent(dir, src, 10); err != nil || filepath.Ext(p) != ext {
			t.Errorf("%s: copy %q %v, want ext %q", name, p, err, ext)
		}
	}
	// Larger than the limit (grew after the size check): refused, no copy left.
	big := filepath.Join(t.TempDir(), "big.png")
	os.WriteFile(big, make([]byte, 11), 0o600)
	before, _ := os.ReadDir(filepath.Join(dir, "sent"))
	if _, err := copySent(dir, big, 10); err == nil {
		t.Fatal("copied past the limit")
	}
	if after, _ := os.ReadDir(filepath.Join(dir, "sent")); len(after) != len(before) {
		t.Fatal("partial copy left behind")
	}
	if sendLimit(model.KindDocument) != maxDocumentBytes || sendLimit(model.KindImage) != maxMediaBytes {
		t.Fatal("sendLimit")
	}
}
