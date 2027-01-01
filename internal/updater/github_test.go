package updater

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// github is a pretend GitHub with one release.
type github struct {
	*httptest.Server
	mu       sync.Mutex
	files    map[string][]byte
	tag      string
	title    string
	status   int // of the API (0 = 200)
	header   http.Header
	sent     int64 // bytes of the AppImage
	requests []string
	// file, if set, answers a request for a file itself when it returns true.
	file func(w http.ResponseWriter, r *http.Request, name string) bool
}

func newGitHub(t *testing.T) *github {
	g := &github{files: map[string][]byte{}, tag: "v0.2.0", title: "Whats4Linux v0.2.0", header: http.Header{}}
	g.Server = httptest.NewServer(http.HandlerFunc(g.serve))
	t.Cleanup(g.Close)
	return g
}

func (g *github) asked() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.requests)
}

// sentBytes returns how much of the AppImage went out, and starts over.
func (g *github) sentBytes() int64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	n := g.sent
	g.sent = 0
	return n
}

func (g *github) serve(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	g.requests = append(g.requests, r.URL.Path)
	g.mu.Unlock()
	if name, ok := strings.CutPrefix(r.URL.Path, "/file/"); ok {
		http.Redirect(w, r, "/store/"+name, http.StatusFound) // like github.com
		return
	}
	name, ok := strings.CutPrefix(r.URL.Path, "/store/")
	if !ok {
		for k, v := range g.header {
			w.Header()[k] = v
		}
		if g.status != 0 {
			w.WriteHeader(g.status)
			return
		}
		type asset struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
			Size int    `json:"size"`
		}
		var assets []asset
		for name, data := range g.files {
			assets = append(assets, asset{name, g.URL + "/file/" + name, len(data)})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name": g.tag, "name": g.title, "html_url": "https://github.com/x", "published_at": "2027-01-05T10:00:00Z", "assets": assets,
		})
		return
	}
	if g.file != nil && g.file(w, r, name) {
		return
	}
	data, ok := g.files[name]
	if !ok {
		http.NotFound(w, r)
		return
	}
	if name == appImageName {
		w = &counter{w, g}
	}
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
}

type counter struct {
	http.ResponseWriter
	g *github
}

func (c *counter) Write(p []byte) (int, error) {
	c.g.mu.Lock()
	c.g.sent += int64(len(p))
	c.g.mu.Unlock()
	return c.ResponseWriter.Write(p)
}

// release puts data into the release as AppImage, with the files beside it.
func (g *github) release(data []byte) {
	g.files[appImageName] = data
	g.files[appImageName+indexExt] = makeIndex(data, 4096, 1, 4, 8)
	g.sums()
}

func (g *github) sums() {
	var b strings.Builder
	for name, data := range g.files {
		if name != sumsName && name != sigName {
			sum := sha256.Sum256(data)
			fmt.Fprintf(&b, "%s  %s\n", hex.EncodeToString(sum[:]), name)
		}
	}
	g.files[sumsName] = []byte(b.String())
}

// client runs from an AppImage with the content old (nil = a package).
func (g *github) client(t *testing.T, old []byte) *Client {
	t.Helper()
	dir := t.TempDir()
	c := NewClient(Target{}, filepath.Join(dir, "updates"), t.Logf)
	c.api, c.files, c.idle, c.key = g.URL, g.URL+"/file/", 5*time.Second, nil
	if old != nil {
		c.Target = Target{Method: AppImage, Path: filepath.Join(dir, "W4L.AppImage")}
		if err := os.WriteFile(c.Target.Path, old, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return c
}

func TestLatest(t *testing.T) {
	g := newGitHub(t)
	g.release([]byte("new"))
	g.files[sigName], g.files[setupName] = []byte("s"), []byte("setup")
	c := g.client(t, []byte("old"))
	rel, err := c.Latest(t.Context(), Stable)
	if err != nil {
		t.Fatal(err)
	}
	if rel.Version != "0.2.0" || rel.Channel != Stable || rel.Page != "https://github.com/x" || rel.Published.Day() != 5 {
		t.Errorf("%+v", rel)
	}
	if rel.File.Name != appImageName || rel.File.Size != 3 || rel.Index.URL == "" || rel.Sums.URL == "" || rel.Signature.URL == "" {
		t.Errorf("files: %+v", rel)
	}

	c.Target.Method = Setup
	if rel, err = c.Latest(t.Context(), Stable); err != nil || rel.File.Name != setupName || rel.Index.Name != "" {
		t.Errorf("setup: %+v %v", rel, err)
	}
	c.Target.Method = NoMethod
	if rel, err = c.Latest(t.Context(), Stable); err != nil || rel.File.Name != "" || rel.Version != "0.2.0" || c.CanInstall() {
		t.Errorf("package: %+v %v", rel, err)
	}

	g.tag, g.title = "nightly", "Nightly Build 2027.01.05.131"
	if rel, err = c.Latest(t.Context(), Nightly); err != nil || rel.Version != "2027.01.05.131" || rel.Channel != Nightly {
		t.Errorf("nightly: %+v %v", rel, err)
	}
	if want := "/repos/lugvitc/whats4linux/releases/"; !slices.Contains(g.requests, want+"latest") || !slices.Contains(g.requests, want+"tags/nightly") {
		t.Errorf("asked for %v", g.requests)
	}
}

func TestLatestFailures(t *testing.T) {
	g := newGitHub(t)
	c := g.client(t, nil)
	for _, c2 := range []struct {
		name, tag, title string
		ch               Channel
		status           int
		header           http.Header
		want             error
	}{
		{"nothing released", "", "", Stable, 404, nil, ErrNoRelease},
		{"nightly without a version, as before", "nightly", "Nightly Build", Nightly, 0, nil, ErrNoRelease},
		{"strange tag", "latest", "x", Stable, 0, nil, ErrNoRelease},
	} {
		g.tag, g.title, g.status = c2.tag, c2.title, c2.status
		if _, err := c.Latest(t.Context(), c2.ch); !errors.Is(err, c2.want) {
			t.Errorf("%s: %v", c2.name, err)
		}
	}

	g.status = 403
	g.header = http.Header{"X-Ratelimit-Remaining": {"0"}, "X-Ratelimit-Reset": {"1800000000"}}
	_, err := c.Latest(t.Context(), Stable)
	if e, ok := errors.AsType[*RateLimitError](err); !ok || e.Until.Unix() != 1800000000 || e.Error() == "" {
		t.Errorf("rate limit: %v", err)
	}
	g.status, g.header = 429, http.Header{"X-Ratelimit-Reset": {"soon"}}
	_, err = c.Latest(t.Context(), Stable)
	if e, ok := errors.AsType[*RateLimitError](err); !ok || !e.Until.IsZero() {
		t.Errorf("rate limit without a time: %v", err)
	}
	for _, status := range []int{403, 500, 301} {
		g.status, g.header = status, http.Header{}
		_, err = c.Latest(t.Context(), Stable)
		if _, limit := errors.AsType[*RateLimitError](err); err == nil || limit || errors.Is(err, ErrNoRelease) {
			t.Errorf("status %d: %v", status, err)
		}
	}

	for name, answer := range map[string]string{"web page": "<html>", "too large": `"` + strings.Repeat("x", maxReleaseBytes) + `"`} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, answer) }))
		c.api = s.URL
		if _, err := c.Latest(t.Context(), Stable); err == nil {
			t.Errorf("%s accepted", name)
		}
		s.Close()
		if _, err := c.Latest(t.Context(), Stable); err == nil {
			t.Errorf("no server: no error")
		}
	}
	cut := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		io.WriteString(w, "{")
	}))
	defer cut.Close()
	c.api = cut.URL
	if _, err := c.Latest(t.Context(), Stable); err == nil {
		t.Error("half an answer accepted")
	}
	c.api = "http://bad host"
	if _, err := c.Latest(t.Context(), Stable); err == nil {
		t.Error("bad address accepted")
	}
}

// versions returns an old and a new AppImage that share most of their bytes.
func versions() (old, new []byte) {
	r := rand.New(rand.NewPCG(9, 9))
	old = noise(r, 4<<20)
	new = bytes.Join([][]byte{old[:1<<20], noise(r, 300<<10), old[1<<20+200<<10:], noise(r, 20<<10)}, nil)
	return old, new
}

func download(t *testing.T, g *github, c *Client) (string, []int64, error) {
	t.Helper()
	rel, err := c.Latest(t.Context(), Stable)
	if err != nil {
		t.Fatal(err)
	}
	var steps []int64
	path, err := c.Download(t.Context(), rel, func(done, total int64) { steps = append(steps, done, total) })
	return path, steps, err
}

func wantFile(t *testing.T, path string, data []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("wrong file (%d bytes, want %d): %v", len(got), len(data), err)
	}
	if rest, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "*")); len(rest) != 1 {
		t.Errorf("left behind: %v", rest)
	}
}

func TestDownloadChangedBlocks(t *testing.T) {
	old, next := versions()
	g := newGitHub(t)
	g.release(next)
	c := g.client(t, old)
	path, steps, err := download(t, g, c)
	if err != nil {
		t.Fatal(err)
	}
	wantFile(t, path, next)
	sent := g.sentBytes()
	if sent > 400<<10 {
		t.Errorf("downloaded %d of %d bytes", sent, len(next))
	}
	if n := len(steps); n == 0 || steps[n-2] != sent || steps[n-1] != sent {
		t.Errorf("progress ended at %v, sent %d", steps[max(0, n-2):], sent)
	}
	// github.com is asked once for the address of the file, not per part.
	if n := len(slices.DeleteFunc(g.asked(), func(r string) bool { return r != "/file/"+appImageName })); n != 1 {
		t.Errorf("%d redirects", n)
	}

	// Downloaded already: nothing is fetched again.
	path, _, err = download(t, g, c)
	if sent := g.sentBytes(); err != nil || sent != 0 {
		t.Errorf("again: %v, %d bytes", err, sent)
	}
	wantFile(t, path, next)
	// Damaged on the disk: it is.
	if err := os.WriteFile(path, next[:100], 0o600); err != nil {
		t.Fatal(err)
	}
	path, _, err = download(t, g, c)
	if sent := g.sentBytes(); err != nil || sent == 0 {
		t.Errorf("after damage: %v, %d bytes", err, sent)
	}
	wantFile(t, path, next)
}

// Whatever is wrong with the block list, the update still arrives whole.
func TestDownloadWholeFile(t *testing.T) {
	old, next := versions()
	for name, prepare := range map[string]func(g *github, c *Client){
		"no list":            func(g *github, _ *Client) { delete(g.files, appImageName+indexExt) },
		"list not in sums":   func(g *github, _ *Client) { g.files[appImageName+indexExt] = append(g.files[appImageName+indexExt], 0) },
		"damaged list":       func(g *github, _ *Client) { g.files[appImageName+indexExt] = []byte("x"); g.sums() },
		"list of another":    func(g *github, _ *Client) { g.files[appImageName+indexExt] = makeIndex(old, 4096, 1, 4, 8); g.sums() },
		"everything changed": func(_ *github, c *Client) { os.WriteFile(c.Target.Path, []byte("other"), 0o755) },
		"AppImage gone":      func(_ *github, c *Client) { os.Remove(c.Target.Path) },
		"AppImage a folder":  func(_ *github, c *Client) { os.Remove(c.Target.Path); os.Mkdir(c.Target.Path, 0o755) },
		"list not found": func(g *github, _ *Client) {
			g.file = func(w http.ResponseWriter, r *http.Request, name string) bool {
				if name == appImageName+indexExt {
					http.NotFound(w, r)
				}
				return name == appImageName+indexExt
			}
		},
		"server without ranges": func(g *github, _ *Client) {
			g.file = func(w http.ResponseWriter, _ *http.Request, name string) bool {
				if name == appImageName {
					w.Write(next)
				}
				return name == appImageName
			}
		},
		"list that lies": func(g *github, _ *Client) {
			wrong := bytes.Clone(next)
			copy(wrong[2<<20:], "other bytes")
			wrong = append(wrong[:len(next)-20<<10:len(next)-20<<10], old[:20<<10]...)
			g.files[appImageName+indexExt] = makeIndex(wrong, 4096, 1, 4, 8)
			g.sums()
		},
	} {
		t.Run(name, func(t *testing.T) {
			g := newGitHub(t)
			g.release(next)
			c := g.client(t, old)
			prepare(g, c)
			path, steps, err := download(t, g, c)
			if err != nil {
				t.Fatal(err)
			}
			wantFile(t, path, next)
			if n := len(steps); steps[n-1] != int64(len(next)) || steps[n-2] != int64(len(next)) {
				t.Errorf("progress ended at %v", steps[n-2:])
			}
		})
	}
}

func TestDownloadRefused(t *testing.T) {
	old, next := versions()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	signAs := func(g *github, release string) {
		text := append([]byte("whats4linux "+release+"\n"), g.files[sumsName]...)
		g.files[sigName] = []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, text)) + "\n")
	}
	sign := func(g *github) { signAs(g, "stable 0.2.0") }
	for _, c2 := range []struct {
		name    string
		prepare func(g *github, c *Client)
		want    error // nil = it must work
	}{
		{"another file than listed", func(g *github, _ *Client) { g.files[appImageName] = bytes.Repeat([]byte{1}, len(next)) }, ErrChecksum},
		{"not listed", func(g *github, _ *Client) { g.files[sumsName] = []byte("abc  x\n\n" + strings.Repeat("a", 64) + "\n") }, ErrChecksum},
		{"no sums", func(g *github, _ *Client) { delete(g.files, sumsName) }, ErrNoPackage},
		{"no package", func(g *github, _ *Client) { delete(g.files, appImageName) }, ErrNoPackage},
		{"empty package", func(g *github, _ *Client) { g.files[appImageName] = nil }, ErrNoPackage},
		{"signed", func(g *github, c *Client) { c.key = pub; sign(g) }, nil},
		{"an old release offered as a new one", func(g *github, c *Client) { c.key = pub; signAs(g, "stable 0.1.0") }, ErrSignature},
		{"a nightly release offered as a stable one", func(g *github, c *Client) { c.key = pub; signAs(g, "nightly 0.2.0") }, ErrSignature},
		{"files of somebody else", func(_ *github, c *Client) { c.files = "https://github.com/lugvitc/" }, ErrNoPackage},
		{"key, no signature", func(_ *github, c *Client) { c.key = pub }, ErrSignature},
		{"signature of other sums", func(g *github, c *Client) {
			c.key = pub
			sign(g)
			g.files[sumsName] = append(g.files[sumsName], '\n')
		}, ErrSignature},
		{"damaged signature", func(g *github, c *Client) { c.key = pub; g.files[sigName] = []byte("???") }, ErrSignature},
		{"damaged key", func(g *github, c *Client) { c.key = parseKey("nonsense"); sign(g) }, ErrSignature},
	} {
		t.Run(c2.name, func(t *testing.T) {
			g := newGitHub(t)
			g.release(next)
			c := g.client(t, old)
			c2.prepare(g, c)
			path, _, err := download(t, g, c)
			if c2.want == nil {
				if err != nil {
					t.Fatal(err)
				}
				wantFile(t, path, next)
				return
			}
			if !errors.Is(err, c2.want) {
				t.Fatalf("%v", err)
			}
			if rest, _ := filepath.Glob(filepath.Join(c.Dir, "*")); len(rest) != 0 {
				t.Errorf("left behind: %v", rest)
			}
		})
	}
}

// Small files of the release that fail to load.
func TestDownloadWithoutSums(t *testing.T) {
	g := newGitHub(t)
	g.release([]byte("new"))
	c := g.client(t, []byte("old"))
	c.key = make([]byte, ed25519.PublicKeySize)
	g.files[sigName] = []byte("x")
	for _, broken := range []string{sumsName, sigName} {
		g.file = func(w http.ResponseWriter, _ *http.Request, name string) bool {
			if name == broken {
				w.WriteHeader(500)
			}
			return name == broken
		}
		if _, _, err := download(t, g, c); err == nil {
			t.Errorf("%s: no error", broken)
		}
	}
	g.file, c.key = nil, nil
	if err := os.WriteFile(c.Dir, nil, 0o600); err != nil { // a file where the folder should be
		t.Fatal(err)
	}
	if _, _, err := download(t, g, c); err == nil {
		t.Error("no folder: no error")
	}
}

func TestDownloadContinues(t *testing.T) {
	_, next := versions()
	g := newGitHub(t)
	g.release(next)
	c := g.client(t, nil)
	c.Target = Target{Method: AppImage, Path: "/nonexistent"}
	delete(g.files, appImageName+indexExt)
	tries := 0
	g.file = func(w http.ResponseWriter, r *http.Request, name string) bool {
		if name != appImageName {
			return false
		}
		tries++
		switch tries {
		case 1: // breaks after 1 MB
			w.Header().Set("Content-Length", fmt.Sprint(len(next)))
			w.Write(next[:1<<20])
			return true
		case 2: // the address expired
			w.WriteHeader(http.StatusForbidden)
			return true
		}
		if got := r.Header.Get("Range"); got != fmt.Sprintf("bytes=%d-%d", 1<<20, len(next)-1) {
			t.Errorf("asked for %s", got)
		}
		return false
	}
	// The second answer comes from a fresh address, so it would be final:
	// pretend it came from the stored one.
	rel, err := c.Latest(t.Context(), Stable)
	if err != nil {
		t.Fatal(err)
	}
	rel.File.URL = g.URL + "/store/" + appImageName
	f := &fetcher{c: c, url: rel.File.URL, direct: rel.File.URL, total: int64(len(next)), progress: func(int64, int64) {}}
	out, err := os.Create(filepath.Join(t.TempDir(), "x"))
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	tries = 1 // the stored address fails first
	if err := f.get(t.Context(), span{1 << 20, int64(len(next))}, out); err != nil {
		t.Fatal(err)
	}
	tries = 0
	g.file = func(w http.ResponseWriter, r *http.Request, name string) bool {
		if tries++; name != appImageName || tries > 1 {
			return false
		}
		w.Header().Set("Content-Length", fmt.Sprint(len(next)))
		w.Write(next[:1<<20])
		return true
	}
	path, err := c.Download(t.Context(), rel, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantFile(t, path, next)
}

func TestDownloadGivesUp(t *testing.T) {
	old, next := versions()
	for _, c2 := range []struct {
		name   string
		answer http.HandlerFunc
		want   error
	}{
		{"silent server", func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }, ErrStalled},
		{"silent in the middle", func(w http.ResponseWriter, r *http.Request) {
			var from, to int
			fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &from, &to)
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, to, len(next)))
			w.Header().Set("Content-Length", fmt.Sprint(to-from+1))
			w.WriteHeader(206)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		}, ErrStalled},
		{"gone", func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) }, nil},
		{"wrong part", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Range", "bytes 5-9/10")
			w.WriteHeader(206)
		}, nil},
		{"server error", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(503) }, nil},
	} {
		t.Run(c2.name, func(t *testing.T) {
			t.Parallel()
			g := newGitHub(t)
			g.release(next)
			c := g.client(t, old)
			if c2.want == ErrStalled {
				c.idle = 300 * time.Millisecond
			}
			g.file = func(w http.ResponseWriter, r *http.Request, name string) bool {
				if name == appImageName {
					c2.answer(w, r)
				}
				return name == appImageName
			}
			_, _, err := download(t, g, c)
			if err == nil || c2.want != nil && !errors.Is(err, c2.want) {
				t.Errorf("%v", err)
			}
			n := 0
			for _, path := range g.asked() {
				if path == "/file/"+appImageName {
					n++
				}
			}
			// A lost connection must not start the big download.
			if want := map[bool]int{true: maxTries, false: 2}[c2.name != "gone" && c2.name != "wrong part"]; n != want {
				t.Errorf("%d requests, want %d", n, want)
			}
		})
	}
}

func TestDownloadCancelled(t *testing.T) {
	old, next := versions()
	for name, when := range map[string]string{"during the file": appImageName, "during the list": appImageName + indexExt} {
		t.Run(name, func(t *testing.T) {
			g := newGitHub(t)
			g.release(next)
			c := g.client(t, old)
			rel, err := c.Latest(t.Context(), Stable)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			g.file = func(_ http.ResponseWriter, r *http.Request, name string) bool {
				if name == when {
					cancel()
					<-r.Context().Done()
				}
				return name == when
			}
			if _, err := c.Download(ctx, rel, nil); !errors.Is(err, context.Canceled) {
				t.Errorf("%v", err)
			}
			if rest, _ := filepath.Glob(filepath.Join(c.Dir, "*")); len(rest) != 0 {
				t.Errorf("left behind: %v", rest)
			}
		})
	}
	// While it waits for the next try.
	g := newGitHub(t)
	g.release(next)
	ctx, cancel := context.WithCancel(t.Context())
	g.file = func(w http.ResponseWriter, _ *http.Request, _ string) bool {
		w.WriteHeader(503)
		time.AfterFunc(20*time.Millisecond, cancel)
		return true
	}
	f := &fetcher{c: g.client(t, old), url: g.URL + "/store/x", total: 9, progress: func(int64, int64) {}}
	if err := f.get(ctx, span{0, 9}, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("waiting: %v", err)
	}
	f.url = "http://bad host"
	if err := f.get(t.Context(), span{0, 9}, nil); err == nil {
		t.Error("bad address accepted")
	}
}

func TestDownloadDiskFull(t *testing.T) {
	g := newGitHub(t)
	g.release([]byte("new version"))
	full, err := os.OpenFile("/dev/full", os.O_WRONLY, 0)
	if err != nil {
		t.Skip(err)
	}
	defer full.Close()
	f := &fetcher{c: g.client(t, nil), url: g.URL + "/store/" + appImageName, total: 11, progress: func(int64, int64) {}}
	if _, permanent := errors.AsType[permanentError](f.get(t.Context(), span{0, 11}, full)); !permanent {
		t.Error("tries to write to a full disk again")
	}
}

func TestSigningKey(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	line := base64.StdEncoding.EncodeToString(pub)
	if got := parseKey("# comment\n\n" + line + "\n"); !bytes.Equal(got, pub) {
		t.Errorf("%v", got)
	}
	if parseKey("# no key yet\n") != nil {
		t.Error("a comment is a key")
	}
	if got := parseKey(line[:20]); got == nil || len(got) != 0 {
		t.Errorf("damaged key: %v", got)
	}
	// What ships: no key, or a complete one.
	if k := releaseKey(); k != nil && len(k) != ed25519.PublicKeySize {
		t.Error("release.pub is damaged")
	}
}

// The files of a nightly release are exchanged every night, under the same
// addresses.
func TestNightlyReplacedAfterTheCheck(t *testing.T) {
	old, next := versions()
	g := newGitHub(t)
	g.tag, g.title = "nightly", "Nightly Build 2027.01.05.131"
	g.release(next)
	c := g.client(t, old)
	m := NewManager(c, "2027.01.04.130", Nightly)
	m.Check(t.Context())
	if s := m.Snapshot(); s.State != Available || s.Release.Version != "2027.01.05.131" {
		t.Fatalf("%+v", s)
	}
	newer := next[:len(next)-100<<10] // smaller, too
	g.title = "Nightly Build"         // being replaced
	g.release(newer)
	m.Download(t.Context())
	if s := m.Snapshot(); s.State != Available || !errors.Is(s.Err, ErrNoRelease) {
		t.Fatalf("while the files are replaced: %+v", s)
	}
	g.title = "Nightly Build 2027.01.06.132"
	m.Download(t.Context())
	if s := m.Snapshot(); s.State != Ready || s.Release.Version != "2027.01.06.132" {
		t.Fatalf("%+v", s)
	}
	wantFile(t, m.file, newer)
}

func TestStaySecure(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("x")) }))
	defer plain.Close()
	var to string
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/end" {
			w.Write([]byte("x"))
			return
		}
		http.Redirect(w, r, to, http.StatusFound)
	}))
	defer secure.Close()
	c := NewClient(Target{}, t.TempDir(), nil)
	c.http.Transport = secure.Client().Transport
	for _, c2 := range []struct {
		name, to, want string
	}{{"secure", secure.URL + "/end", ""}, {"insecure", plain.URL, "insecure address"}, {"circle", secure.URL + "/again", "too many redirects"}} {
		to = c2.to
		if _, err := c.small(t.Context(), secure.URL, 10); (err == nil) != (c2.want == "") || err != nil && !strings.Contains(err.Error(), c2.want) {
			t.Errorf("%s: %v", c2.name, err)
		}
	}
}
