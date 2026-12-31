package gtkui

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/gif"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// attachGIF is a w×h GIF with one frame per delay (hundredths of a second).
func attachGIF(t *testing.T, w, h int, delays ...int) []byte {
	t.Helper()
	g := &gif.GIF{Delay: delays}
	for i := range delays {
		f := image.NewPaletted(image.Rect(0, 0, w, h), color.Palette{color.Black, color.White})
		f.Pix[i%len(f.Pix)] = 1
		g.Image = append(g.Image, f)
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// gifSender records what SendMedia got while the file is still there.
type gifSender struct {
	recSender
	content [][]byte
	probe   func(path string)
}

func (s *gifSender) SendMedia(ctx context.Context, chatID string, att model.Attachment, opts model.SendOptions) (model.Message, error) {
	data, _ := os.ReadFile(att.Path)
	s.mu.Lock()
	s.content = append(s.content, data)
	s.mu.Unlock()
	if s.probe != nil {
		s.probe(att.Path)
	}
	return s.recSender.SendMedia(ctx, chatID, att, opts)
}

// newGIFHarness is an attachment controller on chatX with a real outbox.
func newGIFHarness(t *testing.T) (*attachHarness, *gifSender) {
	t.Helper()
	withCacheDir(t)
	a := newAttachHarness(t, true)
	s := &gifSender{}
	a.ctl.deps.service = func() model.MediaService { return s }
	a.ctl.SetChat(chatX)
	return a, s
}

// gifSend sends the staged item with caption and waits for the result.
func gifSend(t *testing.T, a *attachHarness, caption string) []bool {
	t.Helper()
	var d doneRec
	if !a.ctl.InterceptSend(chatX, caption, model.SendOptions{}, d.done) {
		t.Fatal("not intercepted")
	}
	for len(d.got()) == 0 {
		a.runOne(t)
	}
	return d.got()
}

// gifOutbox lists the files in the outbox.
func gifOutbox(t *testing.T) []string {
	t.Helper()
	dir, err := outboxPath()
	if err != nil {
		t.Fatal(err)
	}
	ents, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	return names
}

func needFFmpeg(t *testing.T) {
	t.Helper()
	if out, err := exec.Command("ffmpeg", "-hide_banner", "-encoders").Output(); err != nil || !bytes.Contains(out, []byte("libx264 ")) {
		t.Skip("no ffmpeg with libx264")
	}
}

// gifFFmpegScript puts a shell script on PATH instead of ffmpeg.
func gifFFmpegScript(t *testing.T, body string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell")
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "ffmpeg"), []byte("#!/bin/sh\n"+body), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func gifLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(prev) })
	return &buf
}

// gifStage stages path and returns the staged item.
func gifStage(t *testing.T, a *attachHarness, path string, asDocument bool) stagedItem {
	t.Helper()
	a.ctl.StagePaths(chatX, []string{path}, asDocument)
	a.runOne(t)
	it, _, _, ok := a.ctl.Staged(chatX)
	if !ok {
		t.Fatal("not staged")
	}
	return it
}

func TestAttachGIFSentAsVideo(t *testing.T) {
	needFFmpeg(t)
	a, s := newGIFHarness(t)
	path := writeFile(t, t.TempDir(), "party time.gif", attachGIF(t, 65, 47, 2, 100, 3, 50, 200))
	it := gifStage(t, a, path, false)
	// Staged like any picture: the card shows its first frame, its name.
	if it.Att.Kind != model.KindImage || it.Att.Path != path || it.Name != "party time.gif" || it.Temp {
		t.Fatalf("staged %+v", it)
	}
	if got := gifOutbox(t); len(got) != 0 {
		t.Fatalf("converted before sending: %v", got)
	}
	var info struct {
		Streams []struct {
			Codec  string `json:"codec_name"`
			PixFmt string `json:"pix_fmt"`
			Width  int
			Height int
		}
		Format struct{ Duration string }
	}
	if _, err := exec.LookPath("ffprobe"); err == nil {
		s.probe = func(p string) {
			out, err := exec.Command("ffprobe", "-v", "error", "-show_streams", "-show_format", "-of", "json", p).Output()
			if err != nil || json.Unmarshal(out, &info) != nil {
				t.Errorf("ffprobe: %v", err)
			}
		}
	}
	if got := gifSend(t, a, "look"); !slices.Equal(got, []bool{true}) {
		t.Fatalf("done %v", got)
	}
	sends := s.all()
	if len(sends) != 1 {
		t.Fatalf("%d sends", len(sends))
	}
	att := sends[0].att
	if att.Kind != model.KindVideo || !att.GIF || att.Mime != "video/mp4" || att.Caption != "look" || !isOutboxFile(att.Path) {
		t.Fatalf("sent %+v", att)
	}
	if b := s.content[0]; len(b) < 12 || string(b[4:8]) != "ftyp" {
		t.Fatal("not an MP4 when sent")
	}
	if s.probe != nil {
		if len(info.Streams) != 1 || info.Streams[0].Codec != "h264" || info.Streams[0].PixFmt != "yuv420p" ||
			info.Streams[0].Width != 64 || info.Streams[0].Height != 46 {
			t.Fatalf("streams %+v", info.Streams)
		}
		if d, _ := strconv.ParseFloat(info.Format.Duration, 64); d < 3.5 || d > 3.6 {
			t.Fatalf("duration %q, want 3.55", info.Format.Duration)
		}
	}
	if got := gifOutbox(t); len(got) != 0 {
		t.Fatalf("left in the outbox: %v", got)
	}
	if len(a.toasts) != 0 {
		t.Fatalf("toasts %v", a.toasts)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("the user's file is gone")
	}
}

// As a document the GIF itself goes, under its own name.
func TestAttachGIFAsDocument(t *testing.T) {
	gifFFmpegScript(t, "exit 1\n")
	a, s := newGIFHarness(t)
	data := attachGIF(t, 8, 8, 10, 10)
	path := writeFile(t, t.TempDir(), "party.gif", data)
	check := func(how string) {
		t.Helper()
		gifSend(t, a, "")
		sends := s.all()
		att := sends[len(sends)-1].att
		if att.Kind != model.KindDocument || att.GIF || att.FileName != "party.gif" || att.Path != path || att.Mime != "image/gif" {
			t.Fatalf("%s: sent %+v", how, att)
		}
		if !bytes.Equal(s.content[len(sends)-1], data) {
			t.Fatalf("%s: other bytes sent", how)
		}
	}
	gifStage(t, a, path, false)
	a.ctl.SetKind(chatX, model.KindDocument) // the card's "Send as document"
	check("switched")
	gifStage(t, a, path, true)
	check("picked as a document")
	if len(a.toasts) != 0 {
		t.Fatalf("toasts %v", a.toasts)
	}
}

// Only animated GIFs become videos.
func TestAttachStillGIFStaysImage(t *testing.T) {
	gifFFmpegScript(t, "exit 1\n")
	a, s := newGIFHarness(t)
	dir := t.TempDir()
	for name, data := range map[string][]byte{
		"still.gif":  attachGIF(t, 8, 8, 10),
		"broken.gif": []byte("GIF89a\x08\x00\x08\x00\x80"),
		"text.gif":   []byte("not a gif at all"),
		"photo.png":  pngBytes(t, 4, 4),
	} {
		path := writeFile(t, dir, name, data)
		gifStage(t, a, path, false)
		gifSend(t, a, "")
		sends := s.all()
		if att := sends[len(sends)-1].att; att.Kind != model.KindImage || att.GIF || att.Path != path {
			t.Fatalf("%s: sent %+v", name, att)
		}
	}
	if len(a.toasts) != 0 {
		t.Fatalf("toasts %v", a.toasts)
	}
}

// Without a usable FFmpeg the GIF goes as the still picture it was before,
// with a note, and the log names no file.
func TestAttachGIFFallsBackToStill(t *testing.T) {
	for name, script := range map[string]string{
		"fails":      "for out; do :; done\necho \"$out: Unknown encoder\" >&2\nexit 8\n",
		"no ffmpeg":  "",
		"bad outbox": "exit 0\n",
		"bad cache":  "exit 0\n",
		"too big":    "for out; do :; done\ntruncate -s 104857601 \"$out\"\n",
	} {
		t.Run(name, func(t *testing.T) {
			gifFFmpegScript(t, script)
			a, s := newGIFHarness(t)
			switch name {
			case "no ffmpeg":
				t.Setenv("PATH", t.TempDir())
			case "bad cache": // a file where the cache directory should be
				file := writeFile(t, t.TempDir(), "secret-dir", []byte("x"))
				attachCacheDir = func() (string, error) { return file, nil } // newGIFHarness restores it
			case "bad outbox":
				out, err := outboxPath()
				if err != nil {
					t.Fatal(err)
				}
				os.MkdirAll(filepath.Dir(out), 0o700)
				writeFile(t, filepath.Dir(out), filepath.Base(out), []byte("x"))
			}
			buf := gifLog(t)
			dir := filepath.Join(t.TempDir(), "secret-dir")
			os.Mkdir(dir, 0o700)
			path := writeFile(t, dir, "secret-name.gif", attachGIF(t, 8, 8, 10, 10))
			gifStage(t, a, path, false)
			if got := gifSend(t, a, "hi"); !slices.Equal(got, []bool{true}) {
				t.Fatalf("done %v", got)
			}
			if sends := s.all(); len(sends) != 1 || sends[0].att.Kind != model.KindImage || sends[0].att.GIF ||
				sends[0].att.Path != path || sends[0].att.Mime != "image/gif" || sends[0].att.Caption != "hi" {
				t.Fatalf("sent %+v", sends)
			}
			if !slices.Equal(a.toasts, []string{"The GIF can't be animated. It is sent as a picture."}) {
				t.Fatalf("toasts %v", a.toasts)
			}
			if !strings.HasPrefix(name, "bad") {
				if got := gifOutbox(t); len(got) != 0 {
					t.Fatalf("left in the outbox: %v", got)
				}
			}
			if _, msg, ok := strings.Cut(buf.String(), "attach: "); !ok || strings.Contains(msg, "/") {
				t.Fatalf("log %q", buf)
			}
		})
	}
}

// A GIF deleted before it is sent goes to the backend as picked, which
// refuses it.
func TestAttachGIFGone(t *testing.T) {
	a, s := newGIFHarness(t)
	path := writeFile(t, t.TempDir(), "a.gif", attachGIF(t, 8, 8, 10, 10))
	gifStage(t, a, path, false)
	os.Remove(path)
	if animatedGIF(path) {
		t.Fatal("a missing file is animated")
	}
	s.err = model.ErrInvalid
	if got := gifSend(t, a, ""); !slices.Equal(got, []bool{false}) || s.all()[0].att.Path != path {
		t.Fatalf("done %v, sent %+v", got, s.all())
	}
	if got := gifOutbox(t); len(got) != 0 {
		t.Fatalf("left in the outbox: %v", got)
	}
}

// Leaving the chat (or logging out) before the GIF is staged leaves no
// temp file behind.
func TestAttachGIFStageAbandoned(t *testing.T) {
	needFFmpeg(t)
	for name, leave := range map[string]func(*attachCtl){
		"chat switched": func(c *attachCtl) { c.SetChat(chatY) },
		"logged out":    func(c *attachCtl) { c.Reset() },
	} {
		t.Run(name, func(t *testing.T) {
			a, _ := newGIFHarness(t)
			a.ctl.deps.remove = func(p string) { os.Remove(p) }
			path := writeFile(t, t.TempDir(), "a.gif", attachGIF(t, 8, 8, 10, 10))
			a.ctl.StagePaths(chatX, []string{path, path}, false)
			leave(a.ctl)
			a.runOne(t)
			if got := gifOutbox(t); len(got) != 0 {
				t.Fatalf("left in the outbox: %v", got)
			}
		})
	}
}

// Closing the app (or cancelling the upload) kills FFmpeg; nothing is
// sent, not even as a picture.
func TestAttachGIFCancelled(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	gifFFmpegScript(t, "echo $$ > '"+pidFile+"'\nexec sleep 60\n")
	a, s := newGIFHarness(t)
	gifStage(t, a, writeFile(t, t.TempDir(), "a.gif", attachGIF(t, 8, 8, 10, 10)), false)
	var d doneRec
	a.ctl.InterceptSend(chatX, "", model.SendOptions{}, d.done)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if b, _ := os.ReadFile(pidFile); bytes.HasSuffix(b, []byte("\n")) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("ffmpeg not started")
		}
	}
	a.cancel()
	a.runOne(t)
	if got := d.got(); !slices.Equal(got, []bool{false}) {
		t.Fatalf("done %v", got)
	}
	if len(s.all()) != 0 || len(a.toasts) != 0 {
		t.Fatalf("sent %v toasts %v", s.all(), a.toasts)
	}
	if got := gifOutbox(t); len(got) != 0 {
		t.Fatalf("left in the outbox: %v", got)
	}
	pid, _ := os.ReadFile(pidFile)
	if out, err := exec.Command("ps", "-o", "stat=", "-p", strings.TrimSpace(string(pid))).Output(); err == nil && len(bytes.TrimSpace(out)) != 0 {
		t.Fatalf("ffmpeg still runs: %s", out)
	}
	if _, _, _, ok := a.ctl.Staged(chatX); !ok {
		t.Fatal("the GIF is not staged any more")
	}
}
