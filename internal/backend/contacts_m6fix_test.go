package backend

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/voip"
)

func TestParseContactTextStripsControls(t *testing.T) {
	text := "‮Alice‬ Evil\x1b[31m\n+1 555 0100\n" +
		"Bo\tb\x00⁦⁧⁨⁩‎‏؜‪‫‭\n" +
		"​‍👨‍👩‍👧 Fam\x7f\u0085ily\n" +
		"‮‬\n" + // nothing left: skipped
		"\x1b+44 20 7946 0958\n" // a phone after cleaning
	card := parseContactText(text)
	want := []model.SharedContact{
		{Name: "Alice Evil [31m", Phone: "+1 555 0100", JID: "15550100@s.whatsapp.net"},
		{Name: "Bo b"},
		{Name: "​‍👨‍👩‍👧 Fam ily", Phone: "+44 20 7946 0958", JID: "442079460958@s.whatsapp.net"},
	}
	if len(card.Contacts) != len(want) {
		t.Fatalf("contacts %+v", card.Contacts)
	}
	for i, w := range want {
		if card.Contacts[i] != w {
			t.Errorf("contact %d = %+q, want %+q", i, card.Contacts[i], w)
		}
	}
	if card.DisplayName != "Alice Evil [31m" {
		t.Fatalf("display name %q", card.DisplayName)
	}
}

func TestContactCleanName(t *testing.T) {
	for in, want := range map[string]string{
		"":                  "",
		"Plain":             "Plain",
		"a\tb":              "a b",
		"a b c":             "a b c",
		"‮evil":             "evil",
		"x⁦y⁩":              "xy",
		"ZWJ👩‍💻 stays":      "ZWJ👩‍💻 stays",
		"soft­hyphen stays": "soft­hyphen stays",
		"\x00\x01\x1f":      "",
		"\xff bad":          "� bad",
		"  pad  ":           "pad",
	} {
		if got := contactCleanName(in); got != want {
			t.Errorf("contactCleanName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseContactTextCap(t *testing.T) {
	var sb strings.Builder
	for i := range contactMaxCards + 50 {
		fmt.Fprintf(&sb, "Name %d\n+1 555 %04d\n", i, i)
	}
	card := parseContactText(sb.String())
	if len(card.Contacts) != contactMaxCards {
		t.Fatalf("parsed %d contacts, want %d", len(card.Contacts), contactMaxCards)
	}
	last := card.Contacts[contactMaxCards-1]
	if last.Name != fmt.Sprintf("Name %d", contactMaxCards-1) || last.Phone == "" {
		t.Fatalf("last kept %+v", last)
	}
	// Exactly the cap: all kept; one name-only contact at the end too.
	sb.Reset()
	for i := range contactMaxCards {
		fmt.Fprintf(&sb, "N%d\n", i)
	}
	if n := len(parseContactText(sb.String()).Contacts); n != contactMaxCards {
		t.Fatalf("at the cap: %d", n)
	}
	sb.WriteString("one more\n")
	if n := len(parseContactText(sb.String()).Contacts); n != contactMaxCards {
		t.Fatalf("over the cap by one: %d", n)
	}
}

func TestListAudioDevicesSingleflight(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	started := make(chan struct{}, 8)
	m6pTestAudio(t, func() (voip.AudioDevices, error) {
		calls.Add(1)
		started <- struct{}{}
		<-release
		return m6pTestDevices, nil
	})
	b, _ := newTestBackend(t)
	const n = 8
	var wg sync.WaitGroup
	results := make([]model.AudioDevices, n)
	errs := make([]error, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], errs[i] = b.ListAudioDevices(context.Background())
		}()
	}
	<-started
	// Every caller is waiting on the one enumeration.
	waitFor(t, func() bool { return audioFlightWaiters() == n })
	close(release)
	wg.Wait()
	if c := calls.Load(); c != 1 {
		t.Fatalf("%d enumerations for %d concurrent callers", c, n)
	}
	for i := range n {
		if errs[i] != nil || len(results[i].Outputs) != 3 {
			t.Fatalf("caller %d: %+v %v", i, results[i], errs[i])
		}
	}
	// Results are independent copies.
	results[0].Outputs[0].Name = "changed"
	if results[1].Outputs[0].Name == "changed" {
		t.Fatal("callers share a slice")
	}
	// A later call enumerates again (nothing is cached).
	if _, err := b.ListAudioDevices(context.Background()); err != nil || calls.Load() != 2 {
		t.Fatalf("second round: %d %v", calls.Load(), err)
	}
}

func TestListAudioDevicesSingleflightErrorAndCancel(t *testing.T) {
	boom := errors.New("no audio")
	release := make(chan struct{})
	var calls atomic.Int32
	m6pTestAudio(t, func() (voip.AudioDevices, error) {
		calls.Add(1)
		<-release
		return voip.AudioDevices{}, boom
	})
	b, _ := newTestBackend(t)
	ctx, cancel := context.WithCancel(context.Background())
	got := make(chan error, 2)
	go func() { _, err := b.ListAudioDevices(ctx); got <- err }()
	go func() { _, err := b.ListAudioDevices(context.Background()); got <- err }()
	waitFor(t, func() bool { return audioFlightWaiters() == 2 })
	cancel() // one caller leaves; the other keeps waiting for the shared result
	if err := <-got; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled caller: %v", err)
	}
	close(release)
	if err := <-got; !errors.Is(err, boom) {
		t.Fatalf("shared error: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("enumerations %d", calls.Load())
	}
}

func TestListAudioDevicesSingleflightPanic(t *testing.T) {
	m6pTestAudio(t, func() (voip.AudioDevices, error) { panic("malgo exploded") })
	b, _ := newTestBackend(t)
	done := make(chan error, 1)
	go func() { _, err := b.ListAudioDevices(context.Background()); done <- err }()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "malgo exploded") {
			t.Fatalf("panic not reported: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a panicking enumeration hung its caller")
	}
	// The flight is cleared: the next call enumerates again.
	m6pTestAudio(t, func() (voip.AudioDevices, error) { return m6pTestDevices, nil })
	if _, err := b.ListAudioDevices(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// audioFlightWaiters is how many callers wait on the enumeration in flight.
func audioFlightWaiters() int {
	audioFlight.mu.Lock()
	defer audioFlight.mu.Unlock()
	if audioFlight.cur == nil {
		return 0
	}
	return audioFlight.cur.waiters
}

func TestSendPollDropsBlankOptions(t *testing.T) {
	b, fk, sent := m6pTestPaired(t)
	in := model.NewPoll{Question: "Lunch?", Options: []string{"", " Pizza ", "  ", "\t\n", "Dosa", ""}, SelectableCount: 1}
	m, err := b.SendPoll(context.Background(), group, in)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(m.Poll.Options, "|"); got != "Pizza|Dosa" {
		t.Fatalf("options %q", got)
	}
	opts := sent.last(t).GetPollCreationMessage().GetOptions()
	if len(opts) != 2 || opts[0].GetOptionName() != "Pizza" || opts[1].GetOptionName() != "Dosa" {
		t.Fatalf("sent options %v", opts)
	}
	if len(in.Options) != 6 || in.Options[1] != " Pizza " {
		t.Fatal("caller's options modified")
	}
	n := fk.count("SendMessage")
	// Still validated after dropping: fewer than 2, duplicates, selectable count.
	for name, p := range map[string]model.NewPoll{
		"one left":       {Question: "q", Options: []string{"a", " ", ""}},
		"none left":      {Question: "q", Options: []string{" ", ""}},
		"dup after drop": {Question: "q", Options: []string{"a", "", " a"}},
		"selectable > n": {Question: "q", Options: []string{"a", "b", ""}, SelectableCount: 3},
	} {
		if _, err := b.SendPoll(context.Background(), group, p); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if fk.count("SendMessage") != n {
		t.Fatal("an invalid poll was sent")
	}
}

func TestPollTrimmedDrops(t *testing.T) {
	if got := pollTrimmed(model.NewPoll{Question: " q "}); got.Question != "q" || got.Options != nil {
		t.Fatalf("no options: %+v", got)
	}
	if got := pollTrimmed(model.NewPoll{Options: []string{" ", ""}}); len(got.Options) != 0 {
		t.Fatalf("all blank: %+v", got)
	}
}

func TestLegacySendContactEscapes(t *testing.T) {
	b, _, sent := m6pTestPaired(t)
	name := "Smith; John, \\Jr\nThe 2nd\r\u2028x"
	if _, err := b.SendContact(context.Background(), dm, name, "+1 (555) 0100"); err != nil {
		t.Fatal(err)
	}
	cm := sent.last(t).GetContactMessage()
	wantName := `Smith; John, \Jr The 2nd  x`
	if cm.GetDisplayName() != wantName {
		t.Fatalf("display name %q", cm.GetDisplayName())
	}
	esc := `Smith\; John\, \\Jr The 2nd  x`
	want := buildVCard(wantName, "15550100")
	if cm.GetVcard() != want || !strings.Contains(want, "FN:"+esc+"\n") || !strings.Contains(want, "N:;"+esc+";;;\n") {
		t.Fatalf("vcard %q", cm.GetVcard())
	}
	if n := strings.Count(cm.GetVcard(), "\n"); n != 5 {
		t.Fatalf("%d lines breaks, a name broke out of its line: %q", n, cm.GetVcard())
	}
	// Still refused without a name or a number.
	for _, in := range [][2]string{{"", "1"}, {"A", "abc"}, {" \n ", "1"}} {
		if _, err := b.SendContact(context.Background(), dm, in[0], in[1]); err == nil {
			t.Errorf("contact %q accepted", in)
		}
	}
}
