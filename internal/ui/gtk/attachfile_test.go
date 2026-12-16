package gtkui

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestClassifyAttachment(t *testing.T) {
	for _, tc := range []struct {
		mime string
		want model.MessageKind
	}{
		{"image/png", model.KindImage},
		{"IMAGE/JPEG", model.KindImage},
		{"image/webp", model.KindImage},
		{"image/gif", model.KindImage},
		{"video/mp4", model.KindVideo},
		{"video/3gpp; codecs=x", model.KindVideo},
		{"video/webm", model.KindDocument},
		{"video/quicktime", model.KindDocument},
		{"audio/ogg; codecs=opus", model.KindAudio},
		{"audio/mpeg", model.KindAudio},
		{"application/pdf", model.KindDocument},
		{"", model.KindDocument},
		{"garbage", model.KindDocument},
		{"image/", model.KindDocument},
	} {
		if got := classifyAttachment(tc.mime); got != tc.want {
			t.Errorf("classifyAttachment(%q) = %v, want %v", tc.mime, got, tc.want)
		}
	}
}

func TestCanToggleSticker(t *testing.T) {
	for m, want := range map[string]bool{
		"image/webp": true, "Image/WebP; q=1": true, "image/png": false, "": false, "video/webp": false,
	} {
		if got := canToggleSticker(m); got != want {
			t.Errorf("canToggleSticker(%q) = %v", m, got)
		}
	}
}

func writeFile(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSniffFile(t *testing.T) {
	dir := t.TempDir()
	img := writeFile(t, dir, "a.png", pngBytes(t, 3, 2))
	m, size, err := sniffFile(img)
	if err != nil || m != "image/png" || size <= 0 {
		t.Fatalf("png: %q %d %v", m, size, err)
	}
	// Symlink to a file: followed.
	link := filepath.Join(dir, "link.png")
	if err := os.Symlink(img, link); err != nil {
		t.Fatal(err)
	}
	if m, _, err := sniffFile(link); err != nil || m != "image/png" {
		t.Fatalf("symlink: %q %v", m, err)
	}
	// Errors.
	sub := filepath.Join(dir, "sub")
	os.Mkdir(sub, 0o755)
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	empty := writeFile(t, dir, "empty", nil)
	huge := filepath.Join(dir, "huge.bin")
	f, _ := os.Create(huge)
	f.Truncate(maxAttachBytes + 1)
	f.Close()
	exact := filepath.Join(dir, "exact.bin")
	f, _ = os.Create(exact)
	f.Truncate(maxAttachBytes)
	f.Close()
	for _, tc := range []struct {
		path string
		want error
	}{
		{"", errAttachNotLocal},
		{filepath.Join(dir, "missing"), errAttachUnreadable},
		{sub, errAttachFolder},
		{fifo, errAttachNotFile},
		{empty, errAttachEmpty},
		{huge, errAttachTooBig},
	} {
		if _, _, err := sniffFile(tc.path); !errors.Is(err, tc.want) {
			t.Errorf("sniffFile(%s) = %v, want %v", filepath.Base(tc.path), err, tc.want)
		}
	}
	if m, size, err := sniffFile(exact); err != nil || size != maxAttachBytes || m != "application/octet-stream" {
		t.Fatalf("100 MiB exactly: %q %d %v", m, size, err)
	}
	// Unreadable (not as root).
	locked := writeFile(t, dir, "locked.txt", []byte("x"))
	os.Chmod(locked, 0)
	if os.Geteuid() != 0 {
		if _, _, err := sniffFile(locked); !errors.Is(err, errAttachUnreadable) {
			t.Fatalf("unreadable: %v", err)
		}
	}
	// Swapped between Stat and open; a read failure.
	prev := attachOpen
	t.Cleanup(func() { attachOpen = prev })
	other := writeFile(t, dir, "other.png", pngBytes(t, 1, 1))
	attachOpen = func(string) (*os.File, error) { return os.Open(other) }
	if _, _, err := sniffFile(img); !errors.Is(err, errAttachNotFile) {
		t.Fatalf("swapped: %v", err)
	}
	attachOpen = func(string) (*os.File, error) { return os.Open(sub) }
	if _, _, err := sniffFile(img); !errors.Is(err, errAttachNotFile) {
		t.Fatalf("swapped to a dir: %v", err)
	}
	attachOpen = func(p string) (*os.File, error) {
		f, err := os.Open(p)
		f.Close() // reads fail
		return f, err
	}
	if _, _, err := sniffFile(img); err == nil {
		t.Fatal("closed file read")
	}
	attachOpen = func(p string) (*os.File, error) {
		f, err := os.Open(p)
		if err == nil {
			os.Truncate(p, 0) // emptied after the Stat
		}
		return f, err
	}
	trunc := writeFile(t, dir, "trunc.png", pngBytes(t, 1, 1))
	if _, _, err := sniffFile(trunc); err == nil {
		t.Fatal("file emptied after the stat accepted")
	}
}

func TestSniffMime(t *testing.T) {
	webp := append([]byte("RIFF\x10\x00\x00\x00WEBPVP8 "), make([]byte, 20)...)
	mp4 := append([]byte("\x00\x00\x00\x18ftypmp42"), make([]byte, 16)...)
	gp := append([]byte("\x00\x00\x00\x18ftyp3gp4"), make([]byte, 16)...)
	ogg := append([]byte("OggS\x00"), make([]byte, 30)...)
	wav := append([]byte("RIFF\x10\x00\x00\x00WAVEfmt "), make([]byte, 20)...)
	zip := []byte("PK\x03\x04" + strings.Repeat("\x00", 30))
	for _, tc := range []struct {
		head []byte
		name string
		want string
	}{
		{webp, "x", "image/webp"},
		{mp4, "x", "video/mp4"},
		{gp, "x.3gp", "video/3gpp"},
		{ogg, "x", "audio/ogg"},
		{wav, "x", "audio/wav"},
		{zip, "x.zip", "application/zip"},
		{zip, "x.weird-unknown", "application/zip"},
		{[]byte("a,b\n1,2\n"), "t.csv", "text/csv"},
		{[]byte("hello"), "t", "text/plain"},
		{[]byte{0, 1, 2, 3, 0xfe}, "blob", "application/octet-stream"},
		{[]byte{0, 1, 2, 3, 0xfe}, "doc.pdf", "application/pdf"},
	} {
		if got := sniffMime(tc.head, tc.name); got != tc.want {
			t.Errorf("sniffMime(%q, %s) = %q, want %q", tc.head[:min(len(tc.head), 12)], tc.name, got, tc.want)
		}
	}
}

func TestPickFirstAttachable(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	os.Mkdir(sub, 0o755)
	img := writeFile(t, dir, "a.png", pngBytes(t, 1, 1))
	c, err := pickFirstAttachable([]string{sub, "", img})
	if err != nil || c.Path != img || c.Mime != "image/png" || c.Size == 0 {
		t.Fatalf("pick %+v %v", c, err)
	}
	if _, err := pickFirstAttachable([]string{sub, img + ".missing"}); !errors.Is(err, errAttachFolder) {
		t.Fatalf("first error: %v", err)
	}
	if _, err := pickFirstAttachable(nil); !errors.Is(err, errAttachNotLocal) {
		t.Fatalf("none: %v", err)
	}
}

// withCacheDir points the outbox at a temp cache dir.
func withCacheDir(t *testing.T) string {
	t.Helper()
	cache := t.TempDir()
	prev := attachCacheDir
	attachCacheDir = func() (string, error) { return cache, nil }
	t.Cleanup(func() { attachCacheDir = prev })
	return cache
}

func TestOutbox(t *testing.T) {
	cache := withCacheDir(t)
	dir, err := outboxDir()
	if err != nil || dir != filepath.Join(cache, "whats4linux", "outbox") {
		t.Fatalf("dir %q %v", dir, err)
	}
	if st, _ := os.Stat(dir); st.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode %v", st.Mode())
	}
	// A loosened dir is tightened.
	os.Chmod(dir, 0o755)
	if _, err := outboxDir(); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(dir); st.Mode().Perm() != 0o700 {
		t.Fatalf("dir not re-tightened %v", st.Mode())
	}
	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		p, err := writeOutbox([]byte("data"), ".png")
		if err != nil {
			t.Fatal(err)
		}
		if seen[p] || filepath.Dir(p) != dir || !strings.HasPrefix(filepath.Base(p), "paste-") || filepath.Ext(p) != ".png" {
			t.Fatalf("name %s", p)
		}
		seen[p] = true
		if st, _ := os.Lstat(p); st.Mode().Perm() != 0o600 || !st.Mode().IsRegular() {
			t.Fatalf("file mode %v", st.Mode())
		}
		if !isOutboxFile(p) {
			t.Fatalf("isOutboxFile(%s)", p)
		}
	}
	for _, ext := range []string{"", "png", ".PNG", "./x", ".toolongext", "../a"} {
		if _, err := writeOutbox([]byte("x"), ext); err == nil {
			t.Errorf("ext %q accepted", ext)
		}
	}
	for _, p := range []string{"", filepath.Join(dir, "other.png"), filepath.Join(cache, "paste-x.png"), "/etc/passwd"} {
		if isOutboxFile(p) {
			t.Errorf("isOutboxFile(%q)", p)
		}
	}

	// A symlinked outbox (or a file in its place) is refused.
	cache2 := withCacheDir(t)
	target := t.TempDir()
	os.MkdirAll(filepath.Join(cache2, "whats4linux"), 0o700)
	if err := os.Symlink(target, filepath.Join(cache2, "whats4linux", "outbox")); err != nil {
		t.Fatal(err)
	}
	if _, err := outboxDir(); err == nil {
		t.Fatal("symlinked outbox accepted")
	}
	if _, err := writeOutbox([]byte("x"), ".png"); err == nil {
		t.Fatal("wrote through a symlinked outbox")
	}
	if ents, _ := os.ReadDir(target); len(ents) != 0 {
		t.Fatal("file written into the symlink target")
	}
	cache3 := withCacheDir(t)
	os.MkdirAll(filepath.Join(cache3, "whats4linux"), 0o700)
	os.WriteFile(filepath.Join(cache3, "whats4linux", "outbox"), nil, 0o600)
	if _, err := outboxDir(); err == nil {
		t.Fatal("file outbox accepted")
	}
	cache4 := withCacheDir(t)
	os.WriteFile(filepath.Join(cache4, "whats4linux"), nil, 0o600)
	if _, err := outboxDir(); err == nil {
		t.Fatal("parent is a file")
	}

	// No cache dir.
	prev := attachCacheDir
	attachCacheDir = func() (string, error) { return "", errors.New("no home") }
	if _, err := outboxDir(); err == nil {
		t.Fatal("cache error ignored")
	}
	attachCacheDir = func() (string, error) { return "", nil }
	if _, err := outboxPath(); err == nil {
		t.Fatal("empty cache dir accepted")
	}
	attachCacheDir = prev
}

func TestOutboxWriteFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores permissions")
	}
	cache := withCacheDir(t)
	parent := filepath.Join(cache, "whats4linux")
	if err := os.MkdirAll(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	os.Chmod(parent, 0o500) // the outbox cannot be created
	t.Cleanup(func() { os.Chmod(parent, 0o700) })
	if _, err := writeOutbox([]byte("x"), ".png"); err == nil {
		t.Fatal("wrote without an outbox")
	}
	os.Chmod(parent, 0o700)
	// A read-only outbox is tightened back to 0700 (it is ours).
	dir, err := outboxDir()
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(dir, 0o500)
	if _, err := writeOutbox([]byte("x"), ".png"); err != nil {
		t.Fatalf("read-only outbox not repaired: %v", err)
	}
}

func TestOutboxCreateFailures(t *testing.T) {
	withCacheDir(t)
	prev := outboxCreate
	t.Cleanup(func() { outboxCreate = prev })
	outboxCreate = func(string) (*os.File, error) { return nil, os.ErrExist }
	if _, err := writeOutbox([]byte("x"), ".png"); !errors.Is(err, os.ErrExist) {
		t.Fatalf("open failure: %v", err)
	}
	var made string
	outboxCreate = func(p string) (*os.File, error) {
		made = p
		os.WriteFile(p, nil, 0o600)
		return os.Open(p) // read-only: the write fails
	}
	if _, err := writeOutbox([]byte("x"), ".png"); err == nil {
		t.Fatal("write failure ignored")
	}
	if _, err := os.Stat(made); !os.IsNotExist(err) {
		t.Fatal("partial file left behind")
	}
	outboxCreate = func(p string) (*os.File, error) {
		made = p
		f, err := prev(p)
		if err == nil {
			f.Close() // the write fails on a closed file
		}
		return f, err
	}
	if _, err := writeOutbox([]byte("x"), ".png"); err == nil {
		t.Fatal("closed file accepted")
	}
	if _, err := os.Stat(made); !os.IsNotExist(err) {
		t.Fatal("file left behind")
	}
}

func TestOutboxPurge(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	old := writeFile(t, dir, "paste-old.png", []byte("x"))
	os.Chtimes(old, now.Add(-48*time.Hour), now.Add(-48*time.Hour))
	fresh := writeFile(t, dir, "paste-new.png", []byte("x"))
	sub := filepath.Join(dir, "sub")
	os.Mkdir(sub, 0o700)
	os.Chtimes(sub, now.Add(-48*time.Hour), now.Add(-48*time.Hour))
	outside := writeFile(t, t.TempDir(), "keep.txt", []byte("x"))
	os.Chtimes(outside, now.Add(-48*time.Hour), now.Add(-48*time.Hour))
	link := filepath.Join(dir, "link")
	os.Symlink(outside, link)
	if err := purgeOutbox(dir, 24*time.Hour, now); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]bool{old: false, fresh: true, sub: true, link: true, outside: true} {
		if _, err := os.Lstat(p); (err == nil) != want {
			t.Errorf("%s exists=%v, want %v", filepath.Base(p), err == nil, want)
		}
	}
	if err := purgeOutbox(filepath.Join(dir, "missing"), time.Hour, now); err != nil {
		t.Fatalf("missing dir: %v", err)
	}
	if err := purgeOutbox(fresh, time.Hour, now); err == nil {
		t.Fatal("file as dir accepted")
	}
	ldir := filepath.Join(t.TempDir(), "ldir")
	os.Symlink(dir, ldir)
	if err := purgeOutbox(ldir, time.Hour, now.Add(48*time.Hour)); err == nil {
		t.Fatal("symlinked dir purged")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatal("purged through a symlink")
	}
	if os.Geteuid() != 0 {
		// Unremovable entries are reported; unreadable dirs too.
		ro := t.TempDir()
		f := writeFile(t, ro, "paste-x.png", []byte("x"))
		os.Chtimes(f, now.Add(-48*time.Hour), now.Add(-48*time.Hour))
		os.Chmod(ro, 0o500)
		t.Cleanup(func() { os.Chmod(ro, 0o700) })
		if err := purgeOutbox(ro, time.Hour, now); err == nil {
			t.Fatal("remove failure not reported")
		}
		os.Chmod(ro, 0o000)
		if err := purgeOutbox(ro, time.Hour, now); err == nil {
			t.Fatal("unreadable dir not reported")
		}
		os.Chmod(ro, 0o700)
		noexec := t.TempDir()
		inner := filepath.Join(noexec, "o")
		os.Mkdir(inner, 0o700)
		os.Chmod(noexec, 0o000)
		t.Cleanup(func() { os.Chmod(noexec, 0o700) })
		if err := purgeOutbox(inner, time.Hour, now); err == nil {
			t.Fatal("lstat failure not reported")
		}
	}
}

func TestEncodeTexturePNG(t *testing.T) {
	// 3×2, stride 16 (padding), premultiplied with alpha.
	w, h, stride := 3, 2, 16
	pix := make([]byte, stride*h)
	px := [][4]byte{{255, 0, 0, 255}, {0, 128, 0, 128}, {0, 0, 0, 0}, {10, 20, 30, 255}, {64, 64, 64, 64}, {1, 2, 3, 255}}
	for i, p := range px {
		x, y := i%w, i/w
		copy(pix[y*stride+4*x:], p[:])
	}
	for i := 4 * w; i < stride; i++ {
		pix[i] = 0xee // padding must not leak
	}
	data, err := encodeTexturePNG(w, h, stride, pix)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds().Dx() != w || img.Bounds().Dy() != h {
		t.Fatalf("size %v", img.Bounds())
	}
	for i, p := range px {
		r, g, b, a := img.At(i%w, i/w).RGBA()
		got := [4]byte{byte(r >> 8), byte(g >> 8), byte(b >> 8), byte(a >> 8)}
		// Premultiplied round trip through NRGBA may lose 1 step.
		for k := range 4 {
			if d := int(got[k]) - int(p[k]); d < -1 || d > 1 {
				t.Fatalf("pixel %d = %v, want %v", i, got, p)
			}
		}
	}
	// Exact last row without trailing padding is fine.
	if _, err := encodeTexturePNG(w, h, stride, pix[:stride+4*w]); err != nil {
		t.Fatalf("tight last row: %v", err)
	}
	for _, tc := range []struct {
		w, h, stride, n int
		tooLarge        bool
	}{
		{0, 1, 4, 4, false},
		{1, -1, 4, 4, false},
		{2, 2, 7, 16, false},           // stride < 4w
		{2, 2, 8, 15, false},           // short buffer
		{10000, 5001, 40000, 0, true},  // 50 000 001+ px
		{50001, 1000, 200004, 0, true}, // 50 001 000 px
		{7681, 4320, 30724, 0, true},   // one column past 8K UHD
		{7680, 4321, 30720, 0, true},   // one row past 8K UHD
	} {
		_, err := encodeTexturePNG(tc.w, tc.h, tc.stride, make([]byte, tc.n))
		if err == nil || errors.Is(err, errAttachTooLarge) != tc.tooLarge {
			t.Errorf("%+v: %v", tc, err)
		}
	}
}

func TestAttachStateMachine(t *testing.T) {
	var s attachState
	if _, ok := s.Staged(); ok || s.Sending() {
		t.Fatal("zero state not empty")
	}
	if s.Remove() != "" || s.Finish(true) != "" || s.SetKind(model.KindSticker) {
		t.Fatal("empty transitions")
	}
	if _, ok := s.BeginSend("x"); ok {
		t.Fatal("BeginSend on empty")
	}
	user := stagedItem{Att: model.Attachment{Kind: model.KindImage, Path: "/home/u/a.webp", Mime: "image/webp"}, Name: "a.webp"}
	tmp1 := stagedItem{Att: model.Attachment{Kind: model.KindImage, Path: "/o/paste-1.png"}, Temp: true}
	tmp2 := stagedItem{Att: model.Attachment{Kind: model.KindImage, Path: "/o/paste-2.png"}, Temp: true}

	// Empty → Staged (user file: nothing to delete ever).
	if d, ok := s.Stage(user); d != "" || !ok {
		t.Fatalf("stage user %q %v", d, ok)
	}
	if it, ok := s.Staged(); !ok || it.Att.Path != user.Att.Path {
		t.Fatal("staged")
	}
	// Replace user → temp1: nothing deleted; temp1 → temp2: temp1 deleted.
	if d, _ := s.Stage(tmp1); d != "" {
		t.Fatalf("replace user: %q", d)
	}
	if d, _ := s.Stage(tmp1); d != "" {
		t.Fatalf("restaging the same temp deleted it: %q", d)
	}
	if d, _ := s.Stage(tmp2); d != tmp1.Att.Path {
		t.Fatalf("replace temp: %q", d)
	}
	// Remove reports temp2 once.
	if d := s.Remove(); d != tmp2.Att.Path {
		t.Fatalf("remove %q", d)
	}
	if d := s.Remove(); d != "" {
		t.Fatalf("second remove %q", d)
	}
	// Sticker toggle; document keeps a file name.
	s.Stage(user)
	if !s.SetKind(model.KindSticker) {
		t.Fatal("SetKind")
	}
	if !s.SetKind(model.KindDocument) {
		t.Fatal("SetKind doc")
	}
	if it, _ := s.Staged(); it.Att.FileName != "a.webp" || it.Att.Kind != model.KindDocument {
		t.Fatalf("doc %+v", it.Att)
	}
	s.SetKind(model.KindImage)
	s.Remove()

	// Staged → Sending → Staged (failure) → Sending → Empty (success).
	s.Stage(tmp1)
	att, ok := s.BeginSend("caption *b*")
	if !ok || att.Caption != "caption *b*" || !s.Sending() {
		t.Fatalf("begin %+v %v", att, ok)
	}
	if _, ok := s.BeginSend("again"); ok {
		t.Fatal("BeginSend twice")
	}
	if s.Remove() != "" || s.SetKind(model.KindSticker) {
		t.Fatal("changed while sending")
	}
	if d, ok := s.Stage(tmp2); ok || d != tmp2.Att.Path {
		t.Fatalf("stage while sending: %q %v", d, ok)
	}
	if d, ok := s.Stage(user); ok || d != "" {
		t.Fatalf("stage user while sending: %q %v", d, ok)
	}
	if d := s.Finish(false); d != "" || s.Sending() {
		t.Fatalf("failure %q", d)
	}
	if it, ok := s.Staged(); !ok || it.Att.Path != tmp1.Att.Path || it.Att.Caption != "" {
		t.Fatalf("kept %+v", it)
	}
	if d := s.Finish(false); d != "" {
		t.Fatal("Finish without send")
	}
	s.BeginSend("x")
	if d := s.Finish(true); d != tmp1.Att.Path {
		t.Fatalf("success %q", d)
	}
	if _, ok := s.Staged(); ok {
		t.Fatal("not empty after success")
	}
	if d := s.Finish(true); d != "" {
		t.Fatal("temp reported twice")
	}
	// A user file is never reported.
	s.Stage(user)
	s.BeginSend("")
	if d := s.Finish(true); d != "" {
		t.Fatalf("user file reported %q", d)
	}
}

func TestAttachSmallHelpers(t *testing.T) {
	for _, kind := range []model.MessageKind{model.KindImage, model.KindVideo, model.KindAudio, model.KindSticker, model.KindDocument, model.KindPoll, model.KindContact, model.KindLocation, model.KindDeleted} {
		if ops, err := parseSVGPath(mediaIconDef(kind).d); err != nil || len(ops) == 0 {
			t.Errorf("kind %v: invalid icon %v", kind, err)
		}
	}
	for n, want := range map[int64]string{0: "0.00 KB", -5: "0.00 KB", 1536: "1.50 KB", 1: "0.00 KB", 104857600: "102400.00 KB"} {
		if got := formatKB(n); got != want {
			t.Errorf("formatKB(%d) = %q", n, got)
		}
	}
	long := strings.Repeat("é", 200) + ".pdf"
	for in, want := range map[string]string{
		"/a/b/report.pdf":   "report.pdf",
		"/a/b/x\ny\x7f.txt": "x�y�.txt",
		"/a/evil‮gpj.sh":    "evil�gpj.sh",
		"/a/bad\xffname":    "bad�name",
		"/":                 "",
		"":                  "",
	} {
		if got := attachDisplayName(in); got != want {
			t.Errorf("attachDisplayName(%q) = %q, want %q", in, got, want)
		}
	}
	if got := attachDisplayName("/x/" + long); len(got) > 255 || !strings.HasPrefix(got, "é") || !strings.HasSuffix(got, ".pdf") || strings.ContainsRune(got, '�') {
		t.Errorf("long name %d bytes %q", len(got), got[len(got)-4:])
	}
	// Every format character (bidi controls, isolates, zero-width, BOM,
	// soft hyphen) and the line/paragraph separators are replaced.
	for _, r := range []rune{'\u202a', '\u202b', '\u202c', '\u202d', '\u202e', '\u2066', '\u2067', '\u2068', '\u2069', '\u200b', '\u200e', '\u200f', '\ufeff', '\u00ad', '\u2028', '\u2029', '\U000e0001'} {
		if got := attachDisplayName("/a/x" + string(r) + "y.pdf"); got != "x�y.pdf" {
			t.Errorf("attachDisplayName with %U = %q", r, got)
		}
	}
	// ZWNJ and ZWJ are part of words and emoji: kept (the name is sent as
	// the document's file name).
	for _, name := range []string{"می\u200cخواهم.pdf", "👨\u200d👩\u200d👧.pdf"} {
		if got := attachDisplayName("/a/" + name); got != name {
			t.Errorf("attachDisplayName(%q) = %q", name, got)
		}
	}
	// A long extension is not kept whole (it would leave no name): plain cut.
	if got := attachDisplayName("/x/a." + strings.Repeat("e", 300)); len(got) > 255 || !strings.HasPrefix(got, "a.") {
		t.Errorf("long extension %d bytes", len(got))
	}
	// The cut never splits a rune of the stem.
	if got := attachDisplayName("/x/" + strings.Repeat("€", 100) + ".pdf"); len(got) > 255 || !utf8.ValidString(got) || !strings.HasSuffix(got, ".pdf") {
		t.Errorf("multibyte cut %q", got)
	}
	for _, err := range []error{errAttachFolder, errAttachNotFile, errAttachEmpty, errAttachTooBig, errAttachNotLocal, errAttachTooLarge, errAttachUnreadable, errors.New("x")} {
		if attachErrorText(err) == "" {
			t.Errorf("no text for %v", err)
		}
	}
	if attachErrorText(errAttachFolder) != "Folders can't be sent" {
		t.Fatal(attachErrorText(errAttachFolder))
	}
	if mimeBaseOf(" Text/Plain ; charset=utf-8") != "text/plain" || mimeBaseOf("/x") != "" || mimeBaseOf("x") != "" {
		t.Fatal("mimeBaseOf")
	}
}

func TestAttachThumbSize(t *testing.T) {
	for _, tc := range []struct{ w, h, scale, ww, wh int }{
		{640, 360, 1, 284, 160},
		{1280, 720, 2, 284, 160},
		{100, 50, 1, 100, 50},   // never upscaled
		{2000, 100, 1, 320, 16}, // wide
		{1, 1000, 1, 1, 160},    // tall
		{0, 0, 0, 1, 1},
	} {
		if w, h := attachThumbSize(tc.w, tc.h, tc.scale); w != tc.ww || h != tc.wh {
			t.Errorf("attachThumbSize(%d, %d, %d) = %d×%d, want %d×%d", tc.w, tc.h, tc.scale, w, h, tc.ww, tc.wh)
		}
	}
}
