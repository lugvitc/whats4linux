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
	prevPlay, prevNow, prevDND, prevTh := notifyPrefPlay, notifyPrefNow, notifyPrefDND, notifyPrefSounds
	t.Cleanup(func() {
		notifyPrefPlay, notifyPrefNow, notifyPrefDND, notifyPrefSounds = prevPlay, prevNow, prevDND, prevTh
	})
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	notifyPrefPlay = func(_ *Host, k soundKind) { played = append(played, k) }
	notifyPrefNow = func() time.Time { now = now.Add(2 * time.Second); return now }
	notifyPrefDND = func() bool { return *dnd }
	notifyPrefSounds = notifyPrefThrottle{}
	return &played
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
