package api

import (
	"sync"
	"testing"

	messageStore "github.com/lugvitc/whats4linux/internal/store"
)

type recordedEvent struct {
	name    string
	payload any
}

func TestEmitWithoutSinkIsNoop(t *testing.T) {
	a := New()
	a.emit("wa:chat_list_refresh", nil) // must not panic
	(&Api{}).emit("wa:status", "logged_in")
}

func TestSetEventSinkReceivesAndResets(t *testing.T) {
	a := New()
	var got []recordedEvent
	a.SetEventSink(func(name string, payload any) {
		got = append(got, recordedEvent{name, payload})
	})
	a.emit("wa:qr", "code-1")
	a.emit("wa:chat_list_refresh", nil)
	if len(got) != 2 || got[0].name != "wa:qr" || got[0].payload != "code-1" ||
		got[1].name != "wa:chat_list_refresh" || got[1].payload != nil {
		t.Fatalf("events %+v", got)
	}

	a.SetEventSink(nil)
	a.emit("wa:status", "x")
	if len(got) != 2 {
		t.Fatalf("event delivered after sink reset: %+v", got)
	}
}

func TestEmitConcurrentWithSetEventSink(t *testing.T) {
	a := New()
	var mu sync.Mutex
	n := 0
	sink := func(string, any) { mu.Lock(); n++; mu.Unlock() }
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(2)
		go func() { defer wg.Done(); a.SetEventSink(sink) }()
		go func() { defer wg.Done(); a.emit("wa:status", "x") }()
	}
	wg.Wait()
	a.emit("wa:status", "x")
	mu.Lock()
	defer mu.Unlock()
	if n == 0 {
		t.Fatal("sink never called")
	}
}

func TestSetNotificationsEmitsWithoutTray(t *testing.T) {
	a := newMediaTestAPI(t) // isolates misc.ConfigDir
	messageStore.LoadSettings()
	t.Cleanup(func() { _ = messageStore.CloseSettings() })
	var got []recordedEvent
	a.SetEventSink(func(name string, payload any) { got = append(got, recordedEvent{name, payload}) })
	if err := a.SetNotificationsEnabled(false); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].name != "wa:notifications_toggled" || got[0].payload != false {
		t.Fatalf("events %+v", got)
	}
}

func TestTrayWindowCommandsAreAccepted(t *testing.T) {
	a := New()
	for _, cmd := range []string{trayCmdShow, trayCmdHide, trayCmdQuit} {
		reply, handled := a.trayCommandHandler(cmd)
		if !handled || reply != "" {
			t.Errorf("%s: reply=%q handled=%v", cmd, reply, handled)
		}
	}
	if _, handled := a.trayCommandHandler("bogus"); handled {
		t.Error("unknown tray command reported as handled")
	}
}
