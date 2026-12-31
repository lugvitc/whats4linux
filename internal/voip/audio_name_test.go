package voip

import (
	"testing"
	"unsafe"
)

// Sound servers remember mute and volume per application name. Calls must
// not share the name of the app's other sounds: a video muted in a chat
// silenced the next call.
func TestCallAudioHasItsOwnName(t *testing.T) {
	cfg, unpin := callAudioConfig()
	defer unpin()
	p := cfg.Pulse.PApplicationName
	if p == nil {
		t.Fatal("no application name: the call shares the app's")
	}
	b := unsafe.Slice(p, len(callAudioName)+1)
	if got := string(b[:len(b)-1]); got != "Whats4Linux calls" || b[len(b)-1] != 0 {
		t.Fatalf("application name %q, ends with %d", got, b[len(b)-1])
	}
}
