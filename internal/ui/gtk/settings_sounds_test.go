package gtkui

import (
	"reflect"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestIncomingSoundThrottle(t *testing.T) {
	var th notifyPrefThrottle
	t0 := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	steps := []struct {
		k    soundKind
		at   time.Duration
		want bool
	}{
		{soundIncoming, 0, true},
		{soundIncoming, 10 * time.Millisecond, false}, // burst
		{soundIncoming, 999 * time.Millisecond, false},
		{soundOutgoing, 999 * time.Millisecond, true}, // kinds are separate
		{soundIncoming, time.Second, true},
		{soundIncoming, time.Second, false},           // same instant
		{soundIncoming, 500 * time.Millisecond, true}, // clock went backwards
		{soundIncoming, 600 * time.Millisecond, false},
		{soundIncoming, time.Hour, true},
	}
	for i, s := range steps {
		if got := th.allow(s.k, t0.Add(s.at)); got != s.want {
			t.Fatalf("step %d (%v at %v) = %v, want %v", i, s.k, s.at, got, s.want)
		}
	}
}

// notifyPrefTestSeams records sounds; dnd is the do-not-disturb answer.
func notifyPrefTestSeams(t *testing.T, dnd *bool) *[]soundKind {
	t.Helper()
	var played []soundKind
	prevPlay, prevPlayFile, prevNow, prevDND, prevTh := notifyPrefPlay, notifyPrefPlayFile, notifyPrefNow, notifyPrefDND, notifyPrefSounds
	t.Cleanup(func() {
		notifyPrefPlay, notifyPrefPlayFile, notifyPrefNow, notifyPrefDND, notifyPrefSounds = prevPlay, prevPlayFile, prevNow, prevDND, prevTh
	})
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	notifyPrefPlay = func(_ *Host, k soundKind) { played = append(played, k) }
	notifyPrefNow = func() time.Time { now = now.Add(2 * time.Second); return now }
	notifyPrefDND = func() bool { return *dnd }
	notifyPrefSounds = notifyPrefThrottle{}
	return &played
}

func TestPreviewSelectedSound(t *testing.T) {
	h := &Host{c: &Context{}}
	s := model.DefaultSettings()
	s.IncomingCallRingtone, s.IncomingCallSoundFile = model.SoundPresetCustom, "/user/sounds/ring.ogg"
	s.IncomingMessageSound = model.SoundPresetBong
	h.ApplyPrefs(s)
	var got []struct {
		kind soundKind
		path string
	}
	prev := settingsSoundPreview
	settingsSoundPreview = func(_ *Host, k soundKind, path string) {
		got = append(got, struct {
			kind soundKind
			path string
		}{k, path})
	}
	t.Cleanup(func() { settingsSoundPreview = prev })
	previewSelectedSound(h, soundRing)
	previewSelectedSound(h, soundIncoming)
	want := []struct {
		kind soundKind
		path string
	}{{soundRingCustom, "/user/sounds/ring.ogg"}, {soundIncomingBong, ""}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("preview %v, want %v", got, want)
	}
}

func TestCallRingtonePresetMapping(t *testing.T) {
	h := &Host{c: &Context{}}
	s := model.DefaultSettings()
	for _, tc := range []struct {
		preset string
		kind   soundKind
	}{
		{model.SoundPresetClassic, soundRing},
		{model.SoundPresetSoft, soundRingSoft},
		{model.SoundPresetDoubleChime, soundRingDoubleChime},
		{model.SoundPresetConfirmation, soundRingConfirmation},
		{model.SoundPresetBong, soundRingBong},
	} {
		s.IncomingCallRingtone = tc.preset
		h.ApplyPrefs(s)
		if got, path := selectedSound(h, soundRing); got != tc.kind || path != "" {
			t.Errorf("preset %q: sound %d path %q, want %d no path", tc.preset, got, path, tc.kind)
		}
	}
}

func TestNotifyPrefCustomSound(t *testing.T) {
	dnd := false
	notifyPrefTestSeams(t, &dnd)
	h := &Host{c: &Context{}}
	s := model.DefaultSettings()
	s.IncomingMessageSound, s.IncomingMessageSoundFile = model.SoundPresetCustom, "/user/sounds/notice.wav"
	h.ApplyPrefs(s)
	var gotKind soundKind
	var gotPath string
	prev := notifyPrefPlayFile
	notifyPrefPlayFile = func(_ *Host, k soundKind, path string) {
		gotKind, gotPath = k, path
	}
	t.Cleanup(func() { notifyPrefPlayFile = prev })
	notifyPrefSound(h, soundIncoming)
	if gotKind != soundIncomingCustom || gotPath != s.IncomingMessageSoundFile {
		t.Fatalf("custom sound %d %q", gotKind, gotPath)
	}
}

func TestNotifyPrefSound(t *testing.T) {
	dnd := false
	played := notifyPrefTestSeams(t, &dnd)
	notifyPrefSound(nil, soundIncoming)
	dnd = true
	notifyPrefSound(nil, soundIncoming)
	dnd = false
	notifyPrefSound(nil, soundOutgoing)
	if len(*played) != 2 || (*played)[0] != soundIncoming || (*played)[1] != soundOutgoing {
		t.Fatalf("played %v", *played)
	}
	// A screenshot host stays silent.
	muted := &Host{u: &ui{opts: Options{Screenshot: "x.png"}}}
	notifyPrefSound(muted, soundIncoming)
	if len(*played) != 2 {
		t.Fatalf("screenshot host played: %v", *played)
	}
}

func TestOutgoingSoundEvent(t *testing.T) {
	dnd := false
	played := notifyPrefTestSeams(t, &dnd)
	ev := func(st model.MessageStatus, ids ...string) model.Event {
		return model.Event{Type: model.EventMessageStatus, ChatID: "c", MessageIDs: ids, NewStatus: st}
	}
	// nil host: DefaultSettings, OutgoingSounds on.
	for _, e := range []model.Event{ev(model.StatusDelivered, "m"), ev(model.StatusRead, "m"), ev(model.StatusFailed, "m"),
		ev(model.StatusPending, "m"), ev(model.StatusSent)} {
		outgoingSound(nil, e)
	}
	if len(*played) != 0 {
		t.Fatalf("played for non-sends: %v", *played)
	}
	outgoingSound(nil, ev(model.StatusSent, "m"))
	if !reflect.DeepEqual(*played, []soundKind{soundOutgoing}) {
		t.Fatalf("played %v", *played)
	}
}
