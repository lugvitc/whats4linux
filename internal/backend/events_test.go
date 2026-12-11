package backend

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
)

// maxPublishLatency bounds how long a publish may take when it cannot
// deliver (Review Focus #5: never block the whatsmeow handler).
const maxPublishLatency = 10 * time.Millisecond

func ev(id string) model.Event {
	return model.Event{Type: model.EventNewMessage, ChatID: id}
}

func TestPublishDelivers(t *testing.T) {
	p := newPublisher(4, nil)
	if !p.publish(ev("a")) || !p.publish(ev("b")) {
		t.Fatal("publish into an empty buffer failed")
	}
	got := []string{(<-p.events()).ChatID, (<-p.events()).ChatID}
	if got[0] != "a" || got[1] != "b" {
		t.Fatalf("events out of order: %v", got)
	}
	if p.dropped() != 0 {
		t.Fatalf("dropped = %d", p.dropped())
	}
}

func TestPublishAfterCloseAndFull(t *testing.T) {
	p := newPublisher(2, nil)
	for i := range 2 {
		if !p.publish(ev(fmt.Sprint(i))) {
			t.Fatalf("publish %d failed with free buffer", i)
		}
	}

	// Full buffer: the event is dropped without blocking.
	start := time.Now()
	for range 50 {
		if p.publish(ev("full")) {
			t.Fatal("publish into a full buffer reported delivery")
		}
	}
	if d := time.Since(start); d > maxPublishLatency {
		t.Fatalf("publishing into a full buffer took %v", d)
	}
	if p.dropped() != 50 {
		t.Fatalf("dropped = %d, want 50", p.dropped())
	}

	// Close is idempotent; publishing afterwards neither panics nor blocks.
	p.close()
	p.close()
	start = time.Now()
	if p.publish(ev("late")) {
		t.Fatal("publish after close reported delivery")
	}
	if d := time.Since(start); d > maxPublishLatency {
		t.Fatalf("publishing after close took %v", d)
	}

	// Buffered events are still readable, then the channel is closed.
	n := 0
	for range p.events() {
		n++
	}
	if n != 2 {
		t.Fatalf("drained %d events, want 2", n)
	}
}

func TestPublishAfterCloseOnEmptyBuffer(t *testing.T) {
	p := newPublisher(1, nil)
	p.close()
	if p.publish(ev("x")) {
		t.Fatal("publish after close reported delivery")
	}
	if _, ok := <-p.events(); ok {
		t.Fatal("events channel still open after close")
	}
}

func TestPublishConcurrentWithClose(t *testing.T) {
	for range 20 {
		p := newPublisher(8, nil)
		var wg sync.WaitGroup
		for g := range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := range 200 {
					p.publish(ev(fmt.Sprint(g, i)))
				}
			}()
		}
		go func() {
			for range p.events() {
			}
		}()
		time.Sleep(time.Millisecond)
		p.close()
		wg.Wait()
	}
}

func TestPublisherMinimumBuffer(t *testing.T) {
	p := newPublisher(0, nil)
	if !p.publish(ev("a")) {
		t.Fatal("a zero buffer size must still hold one event")
	}
}

func TestQREvent(t *testing.T) {
	errStatus := model.Event{Type: model.EventStatus, Status: model.LoginError}
	cases := []struct {
		in   whatsmeow.QRChannelItem
		want model.Event
		ok   bool
	}{
		{whatsmeow.QRChannelItem{Event: "code", Code: "2@abc"}, model.Event{Type: model.EventQR, QR: "2@abc"}, true},
		{whatsmeow.QRChannelSuccess, model.Event{Type: model.EventStatus, Status: model.LoginLoggedIn}, true},
		{whatsmeow.QRChannelTimeout, model.Event{Type: model.EventStatus, Status: model.LoginTimeout}, true},
		// Every failure is one terminal "error" status (M1 review: err-*
		// statuses used to fall through to "Waiting for scan").
		{whatsmeow.QRChannelClientOutdated, errStatus, true},
		{whatsmeow.QRChannelErrUnexpectedEvent, errStatus, true},
		{whatsmeow.QRChannelItem{Event: whatsmeow.QRChannelEventError, Error: errors.New("x")}, errStatus, true},
		{whatsmeow.QRChannelItem{Event: ""}, errStatus, true},
		{whatsmeow.QRChannelItem{Event: "something-new"}, errStatus, true},
		// Not terminal and nothing to show: the flow goes on.
		{whatsmeow.QRChannelScannedWithoutMultidevice, model.Event{}, false},
		{whatsmeow.QRChannelItem{Event: whatsmeow.QRChannelEventPasskeyRequest}, model.Event{}, false},
		{whatsmeow.QRChannelItem{Event: whatsmeow.QRChannelEventPasskeyResponse}, model.Event{}, false},
	}
	for _, c := range cases {
		got, ok := qrEvent(c.in)
		if ok != c.ok || got.Type != c.want.Type || got.QR != c.want.QR || got.Status != c.want.Status {
			t.Errorf("qrEvent(%+v) = %+v %v, want %+v %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

// M5: dropping any event (not only a refresh) leaves a coalesced refresh
// behind so the UI reloads what it missed: delivered before the next event,
// or by the retry timer when nothing else is published.
func TestDroppedEventSchedulesRefresh(t *testing.T) {
	p := newPublisher(2, nil)
	p.retryEvery = time.Millisecond
	p.publish(ev("a"))
	p.publish(ev("b"))
	for range 3 { // three drops of different kinds coalesce into one refresh
		if p.publish(model.Event{Type: model.EventMessageStatus, ChatID: "x"}) {
			t.Fatal("delivered into a full buffer")
		}
	}
	<-p.events()
	<-p.events()
	// Nothing else is published: the retry timer delivers the refresh.
	select {
	case got := <-p.events():
		if got.Type != model.EventChatListRefresh {
			t.Fatalf("after drops got %+v, want a refresh", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no refresh after dropped events")
	}
	select {
	case got := <-p.events():
		t.Fatalf("refresh not coalesced: extra %+v", got)
	case <-time.After(20 * time.Millisecond):
	}

	// With the timer slow, the next publish delivers the refresh first.
	p2 := newPublisher(1, nil)
	p2.retryEvery = time.Hour
	p2.publish(ev("a"))
	p2.publish(ev("dropped"))
	<-p2.events()
	if p2.publish(ev("next")) { // the pending refresh takes the only slot
		t.Fatal("next event delivered ahead of the pending refresh")
	}
	if got := <-p2.events(); got.Type != model.EventChatListRefresh {
		t.Fatalf("first after drop = %+v", got)
	}
}
