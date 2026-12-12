package gtkui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestPreviewDomain(t *testing.T) {
	long := "https://www.example.com/" + strings.Repeat("a", 8<<10)
	cases := map[string]string{
		"https://www.example.com/venues/harbour-loft": "example.com",
		"https://docs.example.org/guide":              "docs.example.org",
		"HTTP://WWW.Example.COM:8080/x?y=1#z":         "example.com",
		"http://example.com.":                         "example.com",
		"example.org/guide/getting-started":           "example.org",
		"www.example.net":                             "example.net",
		"  https://example.com  ":                     "example.com",
		"https://bücher.de/katalog":                   "bücher.de",
		"https://xn--bcher-kva.de/":                   "xn--bcher-kva.de",
		"http://[2001:db8::1]:8443/":                  "2001:db8::1",
		"https://user:pw@example.com/":                "example.com",
		long:                                          "example.com",
		"":                                            "",
		"   ":                                         "",
		"http://":                                     "",
		"https://exa mple.com":                        "",
		"https://example.com/\nnext":                  "",
		"%%%garbage%%%":                               "",
		"javascript:alert(1)":                         "",
		"https://" + strings.Repeat("a", 300) + ".com": "",
		"https://" + strings.Repeat("x", 1<<20):        "",
	}
	for in, want := range cases {
		if got := previewDomain(in); got != want {
			t.Errorf("previewDomain(%.60q) = %q, want %q", in, got, want)
		}
	}
}

func TestPreviewOpenURL(t *testing.T) {
	cases := map[string]string{
		"https://example.com/x": "https://example.com/x",
		"example.com/x":         "https://example.com/x",
		" http://a.b ":          "http://a.b",
		"":                      "",
	}
	for in, want := range cases {
		if got := previewOpenURL(in); got != want {
			t.Errorf("previewOpenURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPosterWanted(t *testing.T) {
	cases := []struct {
		lp   *model.LinkPreview
		want bool
	}{
		{nil, false},
		{&model.LinkPreview{}, false},
		{&model.LinkPreview{HasPoster: true}, true},
		{&model.LinkPreview{HasPoster: true, ThumbPath: "/p.jpg"}, false},
		{&model.LinkPreview{ThumbPath: "/p.jpg"}, false},
	}
	for i, c := range cases {
		if got := posterWanted(c.lp); got != c.want {
			t.Errorf("%d: posterWanted = %v", i, got)
		}
	}
}

func TestWithPoster(t *testing.T) {
	orig := &model.LinkPreview{URL: "u", Title: "t", HasPoster: true}
	m := model.Message{ID: "x", LinkPreview: orig}
	got := withPoster(m, "/cache/p.jpg")
	if got.LinkPreview == orig || got.LinkPreview.ThumbPath != "/cache/p.jpg" || !got.LinkPreview.HasPoster || got.LinkPreview.Title != "t" {
		t.Fatalf("with path %+v", got.LinkPreview)
	}
	if orig.ThumbPath != "" {
		t.Fatal("the original preview was mutated")
	}
	none := withPoster(m, "")
	if none.LinkPreview.HasPoster || none.LinkPreview.ThumbPath != "" || !orig.HasPoster {
		t.Fatalf("no poster %+v", none.LinkPreview)
	}
	if plain := withPoster(model.Message{ID: "y"}, "/p"); plain.LinkPreview != nil {
		t.Fatal("a message without a preview got one")
	}
}

func TestFetchPoster(t *testing.T) {
	b := newPinBackend()
	b.link["m1"] = "/cache/m1.jpg"
	h, q := pinTestHost(b)
	st := posterStateOf(h)
	now := pinT0
	st.now = func() time.Time { return now }

	// One request per message while in flight.
	b.linkGo = make(chan struct{})
	fetchPoster(h, "c@s.whatsapp.net", "m1")
	fetchPoster(h, "c@s.whatsapp.net", "m1")
	close(b.linkGo)
	q.runOne(t)
	if b.nlinks() != 1 {
		t.Fatalf("requests %d", b.nlinks())
	}
	if p, ok := st.paths.Peek(posterKey("c@s.whatsapp.net", "m1")); !ok || p != "/cache/m1.jpg" {
		t.Fatalf("cached %q %v", p, ok)
	}
	// Cached: no new request.
	fetchPoster(h, "c@s.whatsapp.net", "m1")
	if b.nlinks() != 1 || st.inflight[posterKey("c@s.whatsapp.net", "m1")] {
		t.Fatal("cached poster requested again")
	}

	// No poster: "" is cached too.
	fetchPoster(h, "c@s.whatsapp.net", "m2")
	q.runOne(t)
	if p, ok := st.paths.Peek(posterKey("c@s.whatsapp.net", "m2")); !ok || p != "" {
		t.Fatalf("empty poster %q %v", p, ok)
	}

	// Failure: not cached, retried only after posterRetryAfter.
	b.mu.Lock()
	b.linkErr = errors.New("offline")
	b.mu.Unlock()
	fetchPoster(h, "c@s.whatsapp.net", "m3")
	q.runOne(t)
	if _, ok := st.paths.Peek(posterKey("c@s.whatsapp.net", "m3")); ok {
		t.Fatal("failure cached as a path")
	}
	n := b.nlinks()
	fetchPoster(h, "c@s.whatsapp.net", "m3")
	if b.nlinks() != n {
		t.Fatal("retried at once")
	}
	now = now.Add(posterRetryAfter)
	b.mu.Lock()
	b.linkErr = context.Canceled // cancelled: not logged, still a failure
	b.mu.Unlock()
	fetchPoster(h, "c@s.whatsapp.net", "m3")
	q.runOne(t)
	if b.nlinks() != n+1 {
		t.Fatal("not retried after the backoff")
	}
	// Success clears the failure.
	now = now.Add(posterRetryAfter)
	b.mu.Lock()
	b.linkErr = nil
	b.link["m3"] = "/cache/m3.jpg"
	b.mu.Unlock()
	fetchPoster(h, "c@s.whatsapp.net", "m3")
	q.runOne(t)
	if _, failed := st.failed[posterKey("c@s.whatsapp.net", "m3")]; failed {
		t.Fatal("failure kept after success")
	}

	// The failure map is bounded.
	for i := range posterFailedMax + 5 {
		st.failed[posterKey("x", strings.Repeat("i", i+1))] = now
	}
	b.mu.Lock()
	b.linkErr = errors.New("offline")
	b.mu.Unlock()
	fetchPoster(h, "c@s.whatsapp.net", "m9")
	q.runOne(t)
	if len(st.failed) > posterFailedMax {
		t.Fatalf("failed map holds %d", len(st.failed))
	}

	// No-ops: empty IDs, a backend without LinkPreviewer.
	n = b.nlinks()
	fetchPoster(h, "", "m1")
	fetchPoster(h, "c@s.whatsapp.net", "")
	h2, _ := pinTestHost(&stubBackend{})
	fetchPoster(h2, "c@s.whatsapp.net", "m1")
	if b.nlinks() != n {
		t.Fatal("no-op fetches called the backend")
	}
}

func TestFetchPosterLogout(t *testing.T) {
	b := newPinBackend()
	b.link["m1"] = "/cache/m1.jpg"
	b.linkGo = make(chan struct{})
	h, q := pinTestHost(b)
	st := posterStateOf(h)
	fetchPoster(h, "c@s.whatsapp.net", "m1")
	h.resetExt()
	close(b.linkGo)
	q.runOne(t)
	if _, ok := st.paths.Peek(posterKey("c@s.whatsapp.net", "m1")); ok {
		t.Fatal("result of the old session stored")
	}
	if _, ok := posterStateOf(h).paths.Peek(posterKey("c@s.whatsapp.net", "m1")); ok {
		t.Fatal("result leaked into the new session")
	}
}

// Many fetches at once never run more than posterConcurrency requests.
func TestFetchPosterConcurrency(t *testing.T) {
	b := newPinBackend()
	b.linkGo = make(chan struct{})
	h, q := pinTestHost(b)
	const n = 3 * posterConcurrency
	for i := range n {
		fetchPoster(h, "c@s.whatsapp.net", strings.Repeat("m", i+1))
	}
	pinWaitFor(t, func() bool { return b.nlinks() == posterConcurrency })
	time.Sleep(30 * time.Millisecond)
	if got := b.nlinks(); got != posterConcurrency {
		t.Fatalf("%d requests in flight", got)
	}
	close(b.linkGo)
	for range n {
		q.runOne(t)
	}
	if b.nlinks() != n {
		t.Fatalf("requests %d", b.nlinks())
	}
}
