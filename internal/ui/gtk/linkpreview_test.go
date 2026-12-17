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
		"https://bücher.de/katalog":                   "xn--bcher-kva.de",
		"https://WWW.Bücher.DE":                       "xn--bcher-kva.de",
		"https://例え.テスト/":                             "xn--r8jz45g.xn--zckzah",
		// A mixed-script homograph (Cyrillic а) shows as punycode.
		"https://\u0430pple.com/": "xn--pple-43d.com",
		// Fullwidth letters map to ASCII, as a browser resolves them.
		"https://\uff41\uff50\uff50\uff4c\uff45.com": "apple.com",
		// Bidi controls and zero-width characters anywhere: no domain.
		"https://exa\u202emple.com":            "",
		"https://moc.elgoog\u202e.example.com": "",
		"https://example.com/\u202egpj.exe":    "",
		"https://app\u200ble.com":              "",
		"https://apple.com\u200d":              "",
		"https://\ufeffapple.com":              "",
		"https://apple\u2066.com":              "",
		"https://apple\u061c.com":              "",
		"https://exa%E2%80%AEmple.com/":        "",
		"https://exa%E2%80%8Bmple.com/":        "",
		// Labels that vanish or are invalid.
		"https://\u3164.com":                                "",
		"https://a..b":                                      "",
		"https://xn--bcher-kva\u00e9.de/":                   "",
		"https://" + strings.Repeat("\u00e9", 200) + ".com": "",
		"https://xn--bcher-kva.de/":                         "xn--bcher-kva.de",
		"http://[2001:db8::1]:8443/":                        "2001:db8::1",
		"https://user:pw@example.com/":                      "example.com",
		long:                                                "example.com",
		"":                                                  "",
		"   ":                                               "",
		"http://":                                           "",
		"https://exa mple.com":                              "",
		"https://example.com/\nnext":                        "",
		"%%%garbage%%%":                                     "",
		"javascript:alert(1)":                               "",
		"https://" + strings.Repeat("a", 300) + ".com": "",
		"https://" + strings.Repeat("x", 1<<20):        "",
	}
	for in, want := range cases {
		if got := previewDomain(in); got != want {
			t.Errorf("previewDomain(%.60q) = %q, want %q", in, got, want)
		}
	}
}

func TestPreviewTooltip(t *testing.T) {
	cases := map[string]string{
		"https://example.com/x":        "https://example.com/x",
		"example.com/x":                "https://example.com/x",
		"https://bücher.de/katalog":    "https://xn--bcher-kva.de/katalog",
		"https://\u0430pple.com/login": "https://xn--pple-43d.com/login",
		// Non-ASCII path, query and fragment are escaped: plain ASCII.
		"https://münchen.de:8443/a?b=ü#ä": "https://xn--mnchen-3ya.de:8443/a?b=%C3%BC#%C3%A4",
		"https://[2001:db8::1]:8443/x":    "https://[2001:db8::1]:8443/x",
		"https://u:p@example.com/":        "https://u:p@example.com/",
		// Unsafe runes anywhere, garbage, no host: no tooltip.
		"https://example.com/?q=\u202egnp.exe":  "",
		"https://exa\u200bmple.com":             "",
		"https://exa%E2%80%AEmple.com/":         "",
		"https://example.com/\nx":               "",
		"%%%garbage%%%":                         "",
		"https://":                              "",
		"":                                      "",
		"https://" + strings.Repeat("x", 1<<20): "",
	}
	for in, want := range cases {
		if got := previewTooltip(in); got != want {
			t.Errorf("previewTooltip(%.60q) = %q, want %q", in, got, want)
		}
	}
}

func TestSafeLinkHelpers(t *testing.T) {
	for in, want := range map[string]string{
		"":                       "",
		"Example.COM.":           "example.com",
		"a/b":                    "",
		"a b":                    "",
		"a@b":                    "",
		"a\\b":                   "",
		"fe80::1%25eth0":         "fe80::1%25eth0",
		"\u00e9:1":               "", // non-ASCII with a colon: not a host
		"\xff.com":               "", // invalid UTF-8
		"\x7f.com":               "",
		strings.Repeat("a", 254): "",
	} {
		if got := safeLinkHost(in); got != want {
			t.Errorf("safeLinkHost(%.40q) = %q, want %q", in, got, want)
		}
	}
	if got := escapeNonASCII("a b\x01\u00e9~"); got != "a%20b%01%C3%A9~" {
		t.Errorf("escapeNonASCII = %q", got)
	}
	if safeLinkText("mailto:x@example.com") != "" || safeLinkText("https://exa\u202emple.com") != "" {
		t.Error("safeLinkText shows an unsafe or hostless URL")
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
		{&model.LinkPreview{HasPoster: true, ThumbPath: "/small.jpg", HasLargerPoster: true}, true},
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
	m.LinkPreview = &model.LinkPreview{ThumbPath: "/small.jpg", HasPoster: true, HasLargerPoster: true}
	if fallback := withPoster(m, "").LinkPreview; !fallback.HasPoster || fallback.ThumbPath != "/small.jpg" || posterWanted(fallback) {
		t.Fatalf("lost embedded thumbnail or retried empty poster: %+v", fallback)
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
	if b.nlinks() != 1 || st.inflight[posterKey("c@s.whatsapp.net", "m1")] != nil {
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
	b.linkErr = context.Canceled // cancelled: neither logged nor backed off
	b.mu.Unlock()
	fetchPoster(h, "c@s.whatsapp.net", "m3")
	q.runOne(t)
	if b.nlinks() != n+1 {
		t.Fatal("not retried after the backoff")
	}
	if at := st.failed[posterKey("c@s.whatsapp.net", "m3")]; at.Equal(now) {
		t.Fatal("a cancelled download backs off")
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

// A download is shared by the cards waiting for it and cancelled once the
// last one lets go; a download still queued for a slot never starts.
func TestFetchPosterRelease(t *testing.T) {
	b := newPinBackend()
	b.link["m1"] = "/cache/m1.jpg"
	b.linkGo = make(chan struct{})
	h, q := pinTestHost(b)
	st := posterStateOf(h)
	key := posterKey("c@s.whatsapp.net", "m1")

	r1 := fetchPoster(h, "c@s.whatsapp.net", "m1")
	r2 := fetchPoster(h, "c@s.whatsapp.net", "m1")
	pinWaitFor(t, func() bool { return b.nlinks() == 1 })
	r1()
	r1() // idempotent: r2 still holds it
	if f := st.inflight[key]; f == nil || f.refs != 1 {
		t.Fatalf("in flight %+v", f)
	}
	r2()
	q.runOne(t) // cancelled
	if st.inflight[key] != nil {
		t.Fatal("cancelled download still in flight")
	}
	if _, ok := st.paths.Peek(key); ok {
		t.Fatal("cancelled download cached")
	}
	if _, failed := st.failed[key]; failed {
		t.Fatal("cancelled download backs off")
	}

	// Fill every slot, queue one more and let it go: it never asks.
	var hold []func()
	for i := range posterConcurrency {
		hold = append(hold, fetchPoster(h, "c@s.whatsapp.net", strings.Repeat("s", i+1)))
	}
	pinWaitFor(t, func() bool { return b.nlinks() == 1+posterConcurrency })
	queued := fetchPoster(h, "c@s.whatsapp.net", "queued")
	queued()
	q.runOne(t)
	if st.inflight[posterKey("c@s.whatsapp.net", "queued")] != nil {
		t.Fatal("released queued download still in flight")
	}
	close(b.linkGo)
	for range hold {
		q.runOne(t)
	}
	if got := b.nlinks(); got != 1+posterConcurrency {
		t.Fatalf("requests %d: the released queued download ran", got)
	}
	for _, r := range hold {
		r() // after completion: harmless
	}
	// A late release of a finished download does not touch a new one.
	b.linkGo = nil
	rOld := fetchPoster(h, "c@s.whatsapp.net", "late")
	q.runOne(t)
	rOld()
	if _, ok := st.paths.Peek(posterKey("c@s.whatsapp.net", "late")); !ok {
		t.Fatal("finished download not cached")
	}
}
