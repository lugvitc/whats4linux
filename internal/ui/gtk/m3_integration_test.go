package gtkui

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/emoji"

	"github.com/lugvitc/whats4linux/internal/i18n"

	"github.com/lugvitc/whats4linux/internal/model"
)

// M3 integration (T12): pure UI fixes.

// Looked-up names bump the names generation once per burst (one idle
// restyle for many answers); an unchanged name and names learned from
// messages (their rows bind anyway) do not.
func TestNamesGenerationBumps(t *testing.T) {
	h, _ := newLiveHarness(t, &stubBackend{})
	g0 := h.k.namesGen
	h.k.gotName("1@s.whatsapp.net", "One")
	h.k.gotName("2@s.whatsapp.net", "Two")
	h.k.gotName("3@s.whatsapp.net", "Three")
	if h.k.namesGen != g0 || h.s.renames != 0 {
		t.Fatal("restyled before the coalesced callback")
	}
	h.pump(1)
	if h.k.namesGen != g0+1 || h.s.renames != 1 {
		t.Fatalf("burst: generation +%d, %d restyles", h.k.namesGen-g0, h.s.renames)
	}
	h.noPending()
	g1 := h.k.namesGen
	h.k.gotName("1@s.whatsapp.net", "One") // unchanged
	h.k.learnNames([]model.Message{{SenderID: "9@s.whatsapp.net", SenderName: "Nine"}})
	h.noPending()
	if h.k.namesGen != g1 {
		t.Fatal("an unchanged or learned name bumped the generation")
	}
	// Without a Post the restyle runs at once.
	k := &chatController{s: h.s, c: &Context{}}
	k.gotName("4@s.whatsapp.net", "Four")
	if k.namesGen != 1 {
		t.Fatal("no restyle without Post")
	}
	var nilHost *Host
	if nilHost.namesGen() != 0 || (&Host{}).namesGen() != 0 {
		t.Fatal("names generation without a chat")
	}
}

func TestSendLockReason(t *testing.T) {
	for _, c := range []struct {
		info model.GroupInfo
		want sendLockReason
	}{
		{model.GroupInfo{SelfIsMember: true}, lockNone},
		{model.GroupInfo{SelfIsMember: true, Announce: true, SelfIsAdmin: true}, lockNone},
		{model.GroupInfo{SelfIsMember: true, Announce: true}, lockAdminsOnly},
		{model.GroupInfo{}, lockLeft},
		{model.GroupInfo{Announce: true, SelfIsAdmin: true}, lockLeft},
		// A community announcement group may list no participants: admins
		// only, never "left".
		{model.GroupInfo{Announce: true, IsDefaultSub: true}, lockAdminsOnly},
		{model.GroupInfo{IsDefaultSub: true}, lockNone},
		{model.GroupInfo{Announce: true}, lockAdminsOnly},
	} {
		if got := groupLockReason(c.info); got != c.want {
			t.Errorf("%+v: %v, want %v", c.info, got, c.want)
		}
	}
	if sendLockText(lockNone) != "" {
		t.Fatal("text without a lock")
	}
	for _, r := range []sendLockReason{lockBlocked, lockLeft, lockAdminsOnly} {
		if sendLockText(r) == "" {
			t.Errorf("no text for %v", r)
		}
	}
}

var replyCatalog sync.Once

// A contact literally named "Unknown" keeps its name in other languages;
// only a quote without a sender reads the translated "Unknown".
func TestReplyLabelUnknownSentinel(t *testing.T) {
	replyCatalog.Do(func() {
		i18n.Register("x-m3t12", "M3 T12 test", map[string]string{"Unknown": "Inconnu", "You": "Vous"})
	})
	prev := i18n.Current()
	if err := i18n.SetLanguage("x-m3t12"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = i18n.SetLanguage(prev) })
	named := func(string) (string, bool) { return "Unknown", true }
	if got := replyLabel(model.Quote{SenderID: "1@s.whatsapp.net"}, named); got != "Unknown" {
		t.Fatalf("contact named Unknown: %q", got)
	}
	if got := replyLabel(model.Quote{}, named); got != "Inconnu" {
		t.Fatalf("no sender: %q", got)
	}
	if got := replyLabel(model.Quote{FromMe: true}, named); got != "Vous" {
		t.Fatalf("self: %q", got)
	}
}

// A card that rebinds right after the last card let go of a poster
// download (cancelled, its result not posted yet) starts a new download
// instead of joining the cancelled one, and gets its poster.
func TestFetchPosterRebindAfterRelease(t *testing.T) {
	b := newPinBackend()
	b.link["m1"] = "/cache/m1.jpg"
	b.linkGo = make(chan struct{})
	h, q := pinTestHost(b)
	st := posterStateOf(h)
	key := posterKey("c@s.whatsapp.net", "m1")
	release := fetchPoster(h, "c@s.whatsapp.net", "m1")
	old := st.inflight[key]
	release() // unbound: cancelled, still in inflight until its result posts
	again := fetchPoster(h, "c@s.whatsapp.net", "m1")
	if st.inflight[key] == old || st.inflight[key] == nil {
		t.Fatal("joined the cancelled download")
	}
	close(b.linkGo)
	q.runOne(t) // either result first
	q.runOne(t)
	if p, ok := st.paths.Peek(key); !ok || p != "/cache/m1.jpg" {
		t.Fatalf("poster after rebind %q %v", p, ok)
	}
	if st.inflight[key] != nil {
		t.Fatal("a download stayed in flight")
	}
	again()
}

// Link-preview titles and descriptions come from the sender: bidi
// controls and other control characters never reach the label, newlines
// become spaces, invalid UTF-8 is replaced and length is bounded.
func TestPreviewTextSanitised(t *testing.T) {
	for in, want := range map[string]string{
		"  Plain title  ":               "Plain title",
		"evil‮gnp.exe":                  "evilgnp.exe",
		"a⁦b⁩c‏d؜e":                     "abcde",
		"line1\nline2\r\nline3":         "line1 line2 line3",
		"tab\there\x00nul\x1b[31m":      "tab herenul[31m",
		"bad\xffutf8":                   "bad�utf8",
		"":                              "",
		"‮‭":                            "",
		"zero​width stays, joiner‍ too": "zero​width stays, joiner‍ too",
	} {
		if got := previewText(in); got != want {
			t.Errorf("previewText(%q) = %q, want %q", in, got, want)
		}
	}
	long := strings.Repeat("é", linkTextMax)
	if got := previewText(long); len(got) > linkTextMax+len("…") || !strings.HasSuffix(got, "…") {
		t.Fatalf("long text %d bytes", len(got))
	}
}

// A flush whose write fails leaves the state unsaved, so the next flush
// (logout after a failed shutdown flush) tries again.
func TestEmojiFlushRetriesAfterFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), emojiStateFile)
	s, sh := newStateHarness(t, path)
	s.start()
	sh.runPosted(t)
	s.Use("😂")
	save := s.save
	fail := true
	s.save = func(p string, st emoji.State) error {
		if fail {
			return errors.New("disk full")
		}
		return save(p, st)
	}
	s.flush() // fails
	fail = false
	s.flush() // retried
	select {
	case <-sh.saved:
	case <-time.After(5 * time.Second):
		t.Fatal("the failed flush was not retried")
	}
	if got := savedState(t, path); !slices.Equal(got.Recents, []string{"😂"}) {
		t.Fatalf("retried flush wrote %v", got.Recents)
	}
	n := len(sh.saves)
	s.flush() // saved now: nothing to write
	if len(sh.saves) != n {
		t.Fatal("flushed again after success")
	}
}

// Pin, unpin and react failures caused by a missing connection say so
// (model.ErrOffline, never the error text).
func TestM3OfflineToasts(t *testing.T) {
	b := newPinBackend()
	h, q := pinTestHost(b)
	var toasts []string
	h.c.Toast = func(s string) { toasts = append(toasts, s) }
	grp := model.Chat{ID: "g@g.us", Kind: model.ChatGroup}
	m := model.Message{ID: "u", ChatID: "g@g.us", Text: "x", Status: model.StatusRead}
	b.mu.Lock()
	b.pinErr = fmt.Errorf("pin: %w", model.ErrOffline)
	b.mu.Unlock()
	setPinned(MessageActionCtx{Host: h, Chat: grp, Msg: m}, true)
	q.runOne(t)
	b.mu.Lock()
	b.pinErr = errors.New("websocket not connected") // text only: generic
	b.mu.Unlock()
	setPinned(MessageActionCtx{Host: h, Chat: grp, Msg: m}, false)
	q.runOne(t)
	if got := strings.Join(toasts, "|"); got != settingsErrOffline+"|Couldn't unpin message" {
		t.Fatalf("pin toasts %q", got)
	}
}

// Edge paths of the own-echo stash and the jump toast.
func TestStashAndJumpEdges(t *testing.T) {
	h, _ := pinTestHost(newPinBackend())
	var toasts []string
	h.c.Toast = func(s string) { toasts = append(toasts, s) }
	at := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	ev := model.Event{Type: model.EventReaction, ChatID: "c", MessageIDs: []string{"m"}, SenderID: "me", Emoji: "👍", At: at}
	stashOwnEcho(h, ev) // nothing in flight: dropped
	noIDs := ev
	noIDs.MessageIDs = nil
	stashOwnEcho(h, noIDs)
	rs := reactStateOf(h)
	rs.inflight[reactKey("c", "m")] = &reactBase{n: 1}
	stashOwnEcho(h, ev)
	older := ev
	older.Emoji, older.At = "😮", at.Add(-time.Second)
	stashOwnEcho(h, older) // older than the stash: kept out
	if got := rs.echo[reactKey("c", "m")]; got.Emoji != "👍" || len(rs.echo) != 1 {
		t.Fatalf("stash %+v (%d)", got, len(rs.echo))
	}
	jumpOrToast(nil, "c", "m") // no Host: nothing
	jumpOrToast(h, "c", "m")   // no chat view: toast at once
	if len(toasts) != 1 || toasts[0] != "Message not available" {
		t.Fatalf("toasts %v", toasts)
	}
}
