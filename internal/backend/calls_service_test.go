package backend

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/voip"
)

// m6pTestAudio replaces the device enumeration for the rest of the test.
func m6pTestAudio(t *testing.T, f func() (voip.AudioDevices, error)) {
	t.Helper()
	orig := listAudioDevices
	listAudioDevices = f
	t.Cleanup(func() {
		listAudioDevices = orig
		// The enumeration is shared process-wide: the next test must not
		// join one this test left running.
		deadline := time.Now().Add(5 * time.Second)
		for {
			audioFlight.mu.Lock()
			idle := audioFlight.cur == nil
			audioFlight.mu.Unlock()
			if idle || time.Now().After(deadline) {
				return
			}
			time.Sleep(time.Millisecond)
		}
	})
}

var m6pTestDevices = voip.AudioDevices{
	Inputs: []voip.AudioDevice{{ID: "", Name: "Default", Kind: "input", Default: true},
		{ID: "mic-1", Name: "USB Mic", Kind: "input"}},
	Outputs: []voip.AudioDevice{{ID: "", Name: "Default", Kind: "output", Default: true},
		{ID: "spk-1", Name: "Speakers \xff", Kind: "output", Default: true}, {ID: "hdmi", Name: "HDMI", Kind: "output"}},
}

func TestListAudioDevices(t *testing.T) {
	m6pTestAudio(t, func() (voip.AudioDevices, error) { return m6pTestDevices, nil })
	b, _ := newTestBackend(t) // works before login
	d, err := b.ListAudioDevices(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Inputs) != 2 || len(d.Outputs) != 3 || d.Inputs[0].ID != "" || !d.Inputs[0].Default ||
		d.Outputs[1].Name != "Speakers �" || d.Outputs[2].ID != "hdmi" || d.InputID != "" || d.OutputID != "" {
		t.Fatalf("devices %+v", d)
	}

	// With a call manager, its selection is reported.
	v := &voip.Manager{}
	b.cur().voip = v
	if err := v.SetInput("mic-1"); err != nil {
		t.Fatal(err)
	}
	if err := v.SetOutput("hdmi"); err != nil {
		t.Fatal(err)
	}
	d, err = b.ListAudioDevices(context.Background())
	if err != nil || d.InputID != "mic-1" || d.OutputID != "hdmi" {
		t.Fatalf("selection %+v %v", d, err)
	}
	b.cur().voip = nil

	// Enumeration errors are wrapped.
	boom := errors.New("no audio backend")
	m6pTestAudio(t, func() (voip.AudioDevices, error) { return voip.AudioDevices{}, boom })
	if _, err := b.ListAudioDevices(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("seam error: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := b.ListAudioDevices(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	_ = b.Close()
	if _, err := b.ListAudioDevices(context.Background()); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
}

func TestListAudioDevicesCancelWhileEnumerating(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{})
	m6pTestAudio(t, func() (voip.AudioDevices, error) {
		close(started)
		<-release
		return m6pTestDevices, nil
	})
	defer close(release)
	b, _ := newTestBackend(t)
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() {
		_, err := b.ListAudioDevices(ctx)
		errc <- err
	}()
	<-started
	cancel()
	select {
	case err := <-errc:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ListAudioDevices ignored the cancelled context")
	}

	// A deadline behaves the same.
	dctx, dcancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer dcancel()
	m6pTestAudio(t, func() (voip.AudioDevices, error) { <-release; return m6pTestDevices, nil })
	if _, err := b.ListAudioDevices(dctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("deadline: %v", err)
	}
}

func TestAudioDevicesFrom(t *testing.T) {
	d := audioDevicesFrom(voip.AudioDevices{InputID: "a", OutputID: "b"})
	if d.Inputs == nil || d.Outputs == nil || len(d.Inputs)+len(d.Outputs) != 0 || d.InputID != "a" || d.OutputID != "b" {
		t.Fatalf("empty %+v", d)
	}
	got := audioDevicesFrom(m6pTestDevices)
	want := model.AudioDevices{
		Inputs: []model.AudioDevice{{ID: "", Name: "Default", Default: true}, {ID: "mic-1", Name: "USB Mic"}},
		Outputs: []model.AudioDevice{{ID: "", Name: "Default", Default: true}, {ID: "spk-1", Name: "Speakers �", Default: true},
			{ID: "hdmi", Name: "HDMI"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	got.Inputs[0].Name = "mutated"
	if m6pTestDevices.Inputs[0].Name != "Default" {
		t.Fatal("input shared")
	}
}

func TestCallServiceAssertion(t *testing.T) {
	var b any = &Backend{}
	cs, ok := b.(model.CallService)
	if !ok {
		t.Fatal("not a CallService")
	}
	if cs.CurrentCall().State != model.CallStateIdle {
		t.Fatal("idle state")
	}
}
