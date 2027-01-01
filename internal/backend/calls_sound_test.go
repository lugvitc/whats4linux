package backend

import (
	"testing"

	"github.com/lugvitc/whats4linux/internal/voip"
)

func TestCallFromSoundState(t *testing.T) {
	b, _ := newTestBackend(t)
	for i := range 8 {
		speaker, in, out := i&1 != 0, i&2 != 0, i&4 != 0
		c := b.callFrom(voip.Info{Peer: dm, ChatJID: dm, SpeakerError: speaker, InputLost: in, OutputLost: out})
		if c.SpeakerError != speaker || c.InputLost != in || c.OutputLost != out || c.MicError {
			t.Errorf("speaker error %v, lost %v %v became %+v", speaker, in, out, c)
		}
	}
}
