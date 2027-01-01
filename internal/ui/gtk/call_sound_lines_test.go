package gtkui

import (
	"testing"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

func TestCallSoundLines(t *testing.T) {
	line := func(id string, c model.Call) (string, bool) {
		for _, l := range extensions.callLines {
			if l.ID == id {
				return l.Text(nil, c)
			}
		}
		t.Fatalf("no line %q", id)
		return "", false
	}
	for _, tc := range []struct {
		c     model.Call
		error string
		lost  string
	}{
		{c: model.Call{}},
		{c: model.Call{SpeakerError: true}, error: "No speaker works: you can't hear the others"},
		{c: model.Call{InputLost: true}, lost: "Your microphone went away. Using the system's default."},
		{c: model.Call{OutputLost: true}, lost: "Your speaker went away. Using the system's default."},
		{c: model.Call{InputLost: true, OutputLost: true}, lost: "Your headset went away. Using the system's default."},
		// Of two contradicting texts about one device the worse one is true.
		{c: model.Call{OutputLost: true, SpeakerError: true}, error: "No speaker works: you can't hear the others"},
		{c: model.Call{InputLost: true, MicError: true}},
		{c: model.Call{InputLost: true, OutputLost: true, MicError: true}, lost: "Your speaker went away. Using the system's default."},
	} {
		if text, warn := line("speaker-error", tc.c); text != tc.error || warn != (text != "") {
			t.Errorf("%+v: error %q, warning %v; want %q", tc.c, text, warn, tc.error)
		}
		if text, warn := line("device-lost", tc.c); text != tc.lost || warn {
			t.Errorf("%+v: lost %q, warning %v; want %q", tc.c, text, warn, tc.lost)
		}
		if tc.error+tc.lost == "" {
			continue
		}
		before := i18n.Current()
		if err := i18n.SetLanguage("sv"); err != nil {
			t.Fatal(err)
		}
		a, _ := line("speaker-error", tc.c)
		b, _ := line("device-lost", tc.c)
		if a+b == tc.error+tc.lost {
			t.Errorf("no Swedish for %q", a+b)
		}
		if err := i18n.SetLanguage(before); err != nil {
			t.Fatal(err)
		}
	}
}
