package voip

import (
	"encoding/binary"
	"math"
	"math/rand/v2"
	"testing"

	meowcaller "github.com/purpshell/meowcaller"

	"github.com/lugvitc/whats4linux/internal/voip/echo"
)

// echoTestDevices are a microphone and a speaker on the same desk.
type echoTestDevices struct {
	mic     *micSource
	speaker *speakerSink
	air     []float32 // played, on its way to the microphone
}

func echoTestNew() *echoTestDevices {
	return &echoTestDevices{
		mic:     newMicSource(),
		speaker: &speakerSink{ring: newPCMRing(playoutSamples)},
		air:     make([]float32, 1600), // 100 ms
	}
}

func echoTestPower(x []float32) float64 {
	sum := 0.0
	for _, v := range x {
		sum += float64(v) * float64(v)
	}
	return sum / float64(len(x))
}

// run plays frames of something like speech and returns what the microphone
// recorded and what is sent of it. near is said into the microphone.
func (d *echoTestDevices) run(t *testing.T, frames int, near float32) (heard, sent []float32) {
	t.Helper()
	rng := rand.New(rand.NewPCG(uint64(frames), 1))
	low := 0.0
	for f := range frames {
		frame := make([]float32, meowcaller.FrameSamples)
		loud := 0.1 + 0.4*float64(f%5)/4
		for i := range frame {
			low += 0.4 * (rng.NormFloat64()*loud - low)
			frame[i] = float32(low)
		}
		if err := d.speaker.WriteFrame(frame); err != nil {
			t.Fatal(err)
		}
		const period = meowcaller.FrameSamples / 3
		for range 3 {
			out := make([]byte, period*4)
			d.speaker.fill(out)
			d.air = appendSamples(d.air, out)
			in := make([]byte, period*4)
			for i := range period {
				v := 0.5*d.air[i] + near
				heard = append(heard, v)
				binary.LittleEndian.PutUint32(in[i*4:], math.Float32bits(v))
			}
			d.air = d.air[period:]
			d.mic.capture(in)
		}
		for len(d.mic.frames) > 0 {
			got, err := d.mic.ReadFrame()
			if err != nil {
				t.Fatal(err)
			}
			sent = append(sent, got...)
		}
	}
	return heard, sent
}

func TestCallTakesOutTheEcho(t *testing.T) {
	d := echoTestNew()
	heard, sent := d.run(t, 10, 0)
	if a, b := echoTestPower(heard), echoTestPower(sent); math.Abs(a-b) > a/1000 {
		t.Fatalf("without a canceller the sound changed: %v, %v", a, b)
	}
	c := echo.New()
	d.mic.useEcho(c)
	d.speaker.useEcho(c)
	d.run(t, 60, 0)
	heard, sent = d.run(t, 60, 0)
	if db := 10 * math.Log10(echoTestPower(heard)/echoTestPower(sent)); db < 25 {
		t.Errorf("the echo is lowered by %.1f dB", db)
	}

	// Muted, not a sound leaves, but the room is not forgotten.
	d.mic.SetMuted(true)
	_, sent = d.run(t, 50, 0.1)
	if p := echoTestPower(sent); p != 0 {
		t.Errorf("sent something while muted: %v", p)
	}
	d.mic.SetMuted(false)
	heard, sent = d.run(t, 30, 0)
	if db := 10 * math.Log10(echoTestPower(heard)/echoTestPower(sent)); db < 20 {
		t.Errorf("after muting the echo is lowered by %.1f dB", db)
	}
}

// Another device sounds different: what was learned about the one before would
// add an echo instead of taking one out.
func TestNewDeviceIsLearnedAnew(t *testing.T) {
	m, call, _ := voipTestRinging(t)
	d := echoTestNew()
	m.cancelEcho(call, d.mic)
	m.cancelEcho(call, d.speaker)
	d.run(t, 60, 0)
	lowered := func() float64 {
		heard, sent := d.run(t, 3, 0)
		return 10 * math.Log10(echoTestPower(heard)/echoTestPower(sent))
	}
	if db := lowered(); db < 25 {
		t.Fatalf("the echo is lowered by %.1f dB", db)
	}
	m.cancelEcho(call, d.speaker)
	if db := lowered(); db > 20 {
		t.Errorf("the echo is lowered by %.1f dB at once: nothing was forgotten", db)
	}
}

// The canceller holds the last 10 ms back: they were said while muted.
func TestUnmuteSendsNothingFromBefore(t *testing.T) {
	d := echoTestNew()
	c := echo.New()
	d.mic.useEcho(c)
	say := func(samples int, v float32) {
		in := make([]byte, samples*4)
		for i := range samples {
			binary.LittleEndian.PutUint32(in[i*4:], math.Float32bits(v))
		}
		d.mic.capture(in)
	}
	d.mic.SetMuted(true)
	say(4*meowcaller.FrameSamples+100, 0.5) // not at the edge of a block
	d.mic.SetMuted(false)
	// The next buffer of the device was recorded before.
	say(micUnmuteHush, 0.5)
	say(meowcaller.FrameSamples, 0)
	if len(d.mic.frames) == 0 {
		t.Fatal("nothing to look at")
	}
	for len(d.mic.frames) > 0 {
		f, err := d.mic.ReadFrame()
		if err != nil {
			t.Fatal(err)
		}
		if p := echoTestPower(f); p != 0 {
			t.Errorf("%v of what was said before is sent", p)
		}
	}
}

// echoTestDev records which canceller a device was given.
type echoTestDev struct {
	voipTestDev
	echo *echo.Canceller
}

func (d *echoTestDev) useEcho(c *echo.Canceller) { d.echo = c }

func TestDevicesShareACanceller(t *testing.T) {
	for _, off := range []bool{false, true} {
		if off {
			t.Setenv("W4L_ECHO_CANCEL", "0")
		} else {
			t.Setenv("W4L_ECHO_CANCEL", "")
		}
		voipTestInstall(t)
		var devs []*echoTestDev
		open := func(id string) *echoTestDev {
			d := &echoTestDev{}
			devs = append(devs, d)
			return d
		}
		openMicFn = func(id string) (meowcaller.AudioSource, error) { return open(id), nil }
		openSpeakerFn = func(id string) (meowcaller.AudioSink, error) { return open(id), nil }
		var before *echo.Canceller
		for range 2 {
			m, call, _ := voipTestRinging(t)
			m.mu.Lock()
			m.media = call
			m.mu.Unlock()
			devs = nil
			for _, rewire := range []func(*meowcaller.Call) error{m.rewireMic, m.rewireSpeaker, m.rewireSpeaker} {
				if err := rewire(call); err != nil {
					t.Fatal(err)
				}
			}
			if off {
				if devs[0].echo != nil || devs[1].echo != nil {
					t.Error("cancels echo although it is turned off")
				}
				continue
			}
			if c := devs[0].echo; c == nil || c != devs[1].echo || c != devs[2].echo || c == before {
				t.Errorf("cancellers %p %p %p, before %p", devs[0].echo, devs[1].echo, devs[2].echo, before)
			}
			before = devs[0].echo
			m.cancelEcho(&meowcaller.Call{}, devs[0]) // another call
			m.endCall(call)
			late := &echoTestDev{}
			m.cancelEcho(call, late)
			if late.echo != nil || m.echo != nil {
				t.Error("a canceller after the call")
			}
		}
	}
}
