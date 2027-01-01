package voip

import (
	"encoding/binary"
	"math"
	"os"

	meowcaller "github.com/purpshell/meowcaller"

	"github.com/lugvitc/whats4linux/internal/voip/echo"
)

// echoUser is implemented by the devices whose sound the canceller works with:
// the speaker tells it what it plays, the microphone has it take that out.
type echoUser interface {
	useEcho(c *echo.Canceller)
}

// echoHush is how much longer than the microphone itself the canceller can give
// out what was said before an unmute: it waits for a full block, is one late,
// and smears a sound over the next one.
const echoHush = echo.Delay + 2*echo.Block

// echoWanted: W4L_ECHO_CANCEL=0 is for people whose sound server does it already.
func echoWanted() bool { return os.Getenv("W4L_ECHO_CANCEL") != "0" }

// cancelEcho gives a device that was just opened the canceller of call, which
// then has to learn again how the speaker sounds in the microphone.
func (m *Manager) cancelEcho(call *meowcaller.Call, dev any) {
	user, ok := dev.(echoUser)
	if !ok || !echoWanted() {
		return
	}
	m.mu.Lock()
	if m.call != call {
		m.mu.Unlock()
		return
	}
	if m.echo == nil {
		m.echo = echo.New()
	}
	canceller := m.echo
	m.mu.Unlock()
	canceller.Reset()
	user.useEcho(canceller)
}

// appendSamples decodes the bytes of a device.
func appendSamples(dst []float32, raw []byte) []float32 {
	for ; len(raw) >= 4; raw = raw[4:] {
		dst = append(dst, math.Float32frombits(binary.LittleEndian.Uint32(raw)))
	}
	return dst
}
