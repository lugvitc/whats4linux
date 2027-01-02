package view

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func typingEv(sender string, on bool) model.Event {
	return model.Event{Type: model.EventTyping, ChatID: "g@g.us", SenderID: sender, Typing: on}
}

const (
	typAlice = "911111111111@s.whatsapp.net"
	typBob   = "912222222222@s.whatsapp.net"
	typCarol = "913333333333@s.whatsapp.net"
)

func typNames(jid string) string {
	return map[string]string{typAlice: "Alice", typBob: "Bob", typCarol: "Carol"}[jid]
}

func TestTypingExpiry(t *testing.T) {
	t0 := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	var s TypingState
	s.Reset(true)
	if !s.Apply(typingEv(typAlice, true), t0) {
		t.Fatal("start not a change")
	}
	if got := s.Text(typNames, t0.Add(5*time.Second)); got != "Alice is typing…" {
		t.Fatalf("at 5s: %q", got)
	}
	// Expires exactly TypingTimeout after the last refresh.
	if got := s.Text(typNames, t0.Add(TypingTimeout)); got != "" {
		t.Fatalf("at TypingTimeout: %q", got)
	}
	if at, ok := s.NextExpiry(t0); !ok || !at.Equal(t0.Add(TypingTimeout)) {
		t.Fatalf("next expiry %v %v", at, ok)
	}
	// A refresh extends it and is not a change in the set.
	if s.Apply(typingEv(typAlice, true), t0.Add(4*time.Second)) {
		t.Fatal("refresh reported as change")
	}
	if got := s.Text(typNames, t0.Add(9*time.Second)); got != "Alice is typing…" {
		t.Fatalf("refreshed at 9s: %q", got)
	}
	if _, ok := s.NextExpiry(t0.Add(4*time.Second + TypingTimeout)); ok {
		t.Fatal("expiry after everyone expired")
	}
	// Applying after expiry prunes and reports the change.
	if !s.Apply(model.Event{Type: model.EventTyping, SenderID: typBob, Typing: false}, t0.Add(5*time.Second+TypingTimeout)) {
		t.Fatal("prune on apply not reported")
	}
	if len(s.typers) != 0 {
		t.Fatalf("typers after prune: %+v", s.typers)
	}
	// Paused stops at once.
	s.Apply(typingEv(typAlice, true), t0)
	if !s.Apply(typingEv(typAlice, false), t0.Add(time.Second)) || s.Text(typNames, t0.Add(time.Second)) != "" {
		t.Fatal("paused did not stop")
	}
	// Earliest of several expiries.
	s.Apply(typingEv(typAlice, true), t0)
	s.Apply(typingEv(typBob, true), t0.Add(2*time.Second))
	if at, _ := s.NextExpiry(t0.Add(time.Second)); !at.Equal(t0.Add(TypingTimeout)) {
		t.Fatalf("earliest expiry %v", at)
	}
	if got := s.Active(t0.Add(time.Second + TypingTimeout)); !slices.Equal(got, []string{typBob}) {
		t.Fatalf("active after Alice expired %v", got)
	}
}

func TestTypingText(t *testing.T) {
	t0 := time.Unix(1_800_000_000, 0)
	var direct TypingState
	if direct.Text(typNames, t0) != "" {
		t.Fatal("empty state has text")
	}
	direct.Apply(typingEv(typAlice, true), t0)
	if got := direct.Text(typNames, t0); got != "typing…" {
		t.Fatalf("direct %q", got)
	}

	var g TypingState
	g.Reset(true)
	g.Apply(typingEv(typAlice, true), t0)
	g.Apply(typingEv(typBob, true), t0)
	if got := g.Text(typNames, t0); got != "Alice and Bob are typing…" {
		t.Fatalf("two %q", got)
	}
	g.Apply(typingEv(typCarol, true), t0)
	if got := g.Text(typNames, t0); got != "3 people are typing…" {
		t.Fatalf("three %q", got)
	}
	// Order is who started first; stopping Alice keeps Bob first.
	g.Stop(typAlice)
	if got := g.Text(typNames, t0); got != "Bob and Carol are typing…" {
		t.Fatalf("after stop %q", got)
	}
	if g.Stop("nobody") {
		t.Fatal("stopping an unknown sender reported")
	}
	// Unknown names: phone number, else "Someone"; nil names works.
	g.Reset(true)
	g.Apply(typingEv("919000000001@s.whatsapp.net", true), t0)
	if got := g.Text(nil, t0); got != "+919000000001 is typing…" {
		t.Fatalf("number fallback %q", got)
	}
	g.Reset(true)
	g.Apply(typingEv("12345@lid", true), t0)
	if got := g.Text(func(string) string { return "  " }, t0); got != "Someone is typing…" {
		t.Fatalf("lid fallback %q", got)
	}
	// Reset to direct wording.
	g.Reset(false)
	g.Apply(typingEv(typAlice, true), t0)
	if g.Text(typNames, t0) != "typing…" || g.Group {
		t.Fatal("reset to direct")
	}
}

func TestTypingIgnoresOtherEvents(t *testing.T) {
	var s TypingState
	t0 := time.Unix(1_800_000_000, 0)
	if s.Apply(model.Event{Type: model.EventNewMessage, SenderID: typAlice, Typing: true}, t0) {
		t.Fatal("non-typing event applied")
	}
	if s.Apply(model.Event{Type: model.EventTyping, Typing: true}, t0) {
		t.Fatal("typing without sender applied")
	}
}

func TestTypingBounded(t *testing.T) {
	var s TypingState
	s.Reset(true)
	t0 := time.Unix(1_800_000_000, 0)
	for i := range maxTypers + 10 {
		s.Apply(typingEv(fmt.Sprintf("9100%08d@s.whatsapp.net", i), true), t0)
	}
	if len(s.typers) != maxTypers {
		t.Fatalf("typers %d, want %d", len(s.typers), maxTypers)
	}
	if got := s.Text(nil, t0); got != fmt.Sprintf("%d people are typing…", maxTypers) {
		t.Fatalf("text %q", got)
	}
}

func TestPhoneOfUserJID(t *testing.T) {
	for in, want := range map[string]string{
		"919876543210@s.whatsapp.net":     "919876543210",
		"919876543210:12@s.whatsapp.net":  "919876543210",
		"919876543210.0:1@s.whatsapp.net": "919876543210",
		"12345@lid":                       "",
		"1203630@g.us":                    "",
		"abc@s.whatsapp.net":              "",
		"@s.whatsapp.net":                 "",
		"nojid":                           "",
		"":                                "",
	} {
		if got := phoneOfUserJID(in); got != want {
			t.Errorf("phoneOfUserJID(%q) = %q, want %q", in, got, want)
		}
	}
}

// L2: the expiry outlasts our own 10 s refresh with a margin, so a typer
// that refreshes at that pace never blinks off.
func TestTypingTimeoutOutlastsRefresh(t *testing.T) {
	const refresh = 10 * time.Second // composer.go typingRefresh
	if TypingTimeout < refresh+2*time.Second {
		t.Fatalf("TypingTimeout %v too close to the %v refresh", TypingTimeout, refresh)
	}
	t0 := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	var s TypingState
	for i := range 5 {
		s.Apply(typingEv(typAlice, true), t0.Add(time.Duration(i)*refresh))
		if got := s.Text(typNames, t0.Add(time.Duration(i)*refresh+refresh-time.Millisecond)); got != "typing…" {
			t.Fatalf("blinked off before refresh %d: %q", i, got)
		}
	}
}

// L2: "recording audio…" for voice-message presence, distinct from typing.
func TestTypingRecordingAudio(t *testing.T) {
	t0 := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	rec := func(sender string) model.Event {
		e := typingEv(sender, true)
		e.Recording = true
		return e
	}
	var s TypingState
	s.Apply(rec(typAlice), t0)
	if got := s.Text(typNames, t0); got != "recording audio…" {
		t.Fatalf("direct: %q", got)
	}
	// Switching to typing is a change of the line.
	if !s.Apply(typingEv(typAlice, true), t0) {
		t.Fatal("recording -> typing not a change")
	}
	if got := s.Text(typNames, t0); got != "typing…" {
		t.Fatalf("back to typing: %q", got)
	}
	s.Reset(true)
	s.Apply(rec(typAlice), t0)
	if got := s.Text(typNames, t0); got != "Alice is recording audio…" {
		t.Fatalf("group one: %q", got)
	}
	s.Apply(rec(typBob), t0)
	if got := s.Text(typNames, t0); got != "Alice and Bob are recording audio…" {
		t.Fatalf("group two: %q", got)
	}
	s.Apply(rec(typCarol), t0)
	if got := s.Text(typNames, t0); got != "3 people are recording audio…" {
		t.Fatalf("group three: %q", got)
	}
	// Mixed: someone types, so the line says typing.
	s.Apply(typingEv(typBob, true), t0)
	if got := s.Text(typNames, t0); got != "3 people are typing…" {
		t.Fatalf("mixed: %q", got)
	}
	if s.allRecording(t0.Add(TypingTimeout)) {
		t.Fatal("nobody active counts as recording")
	}
}

func TestTypingBubbleParticipants(t *testing.T) {
	var s TypingState
	now := time.Unix(100, 0)
	s.Apply(typingEv(typAlice, true), now)
	voice := typingEv(typBob, true)
	voice.Recording = true
	s.Apply(voice, now)
	s.Apply(typingEv(typCarol, true), now.Add(time.Second))
	s.Apply(typingEv(typCarol, true), now.Add(2*time.Second))
	if got := s.TextTypers(now.Add(2 * time.Second)); !slices.Equal(got, []string{typAlice, typCarol}) {
		t.Fatalf("typing alongside a voice recording: %v", got)
	}
	if got := s.TextTypers(now.Add(TypingTimeout)); !slices.Equal(got, []string{typCarol}) {
		t.Fatalf("after Alice expires: %v", got)
	}
}

func TestTyperNameIsolation(t *testing.T) {
	bidiOnly := func(string) string { return "\u202e\u2066\u2069" }
	// A name made only of bidi controls isolates to "" and falls through to
	// the phone number for a phone JID (issue #149).
	if got := typerName(bidiOnly, "919876543210@s.whatsapp.net"); got != "+919876543210" {
		t.Fatalf("bidi phone fallback = %q", got)
	}
	// Non-phone JIDs fall back to the generic label.
	if got := typerName(bidiOnly, "120363@g.us"); got != "Someone" {
		t.Fatalf("bidi group fallback = %q", got)
	}
	if got := typerName(nil, "120363@g.us"); got != "Someone" {
		t.Fatalf("nil names = %q", got)
	}
	// An ordinary name passes through unchanged (LTR needs no wrapper).
	if got := typerName(func(string) string { return "Alice" }, "a@s.whatsapp.net"); got != "Alice" {
		t.Fatalf("ordinary name = %q", got)
	}
}
