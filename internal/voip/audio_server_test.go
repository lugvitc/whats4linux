//go:build linux

package voip

import (
	"math"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
)

// TestSoundServer plays and records on a real PipeWire or PulseAudio, which has to
// be one for tests that has no hardware. So that it never runs on the one of the
// user, W4L_SOUND_SERVER_TEST has to name the runtime directory it runs in. A
// sink called "fake" has to be there, and pactl and parec.
func TestSoundServer(t *testing.T) {
	dir := os.Getenv("W4L_SOUND_SERVER_TEST")
	if dir == "" || dir != os.Getenv("XDG_RUNTIME_DIR") || strings.HasPrefix(dir, "/run/") {
		t.Skip("needs a sound server for tests")
	}
	pactl := func(args ...string) string {
		out, err := exec.Command("pactl", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("pactl %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if !strings.Contains(pactl("list", "short", "sinks"), "fake") {
		t.Fatal("this is another sound server")
	}
	// What the default speaker plays is all that the default microphone hears.
	before := pactl("get-default-source")
	pactl("set-default-sink", "fake")
	pactl("set-default-source", "fake.monitor")
	loaded := []string{
		pactl("load-module", "module-null-sink", "sink_name=headset"),
		pactl("load-module", "module-null-sink", "sink_name=headsetmic", "media.class=Audio/Source/Virtual"),
	}
	unplug := func() {
		for _, id := range loaded {
			pactl("unload-module", id)
		}
		loaded = nil
	}
	t.Cleanup(func() { unplug(); pactl("set-default-source", before) })
	time.Sleep(300 * time.Millisecond)

	voipTestInstall(t)
	openMicFn, openSpeakerFn = openMic, openSpeaker
	hangupFn = func(*meowcaller.Call) error { t.Error("hung up"); return nil }
	devs, err := ListAudioDevices()
	if err != nil {
		t.Fatal(err)
	}
	find := func(list []AudioDevice) string {
		i := slices.IndexFunc(list, func(d AudioDevice) bool { return strings.Contains(d.Name, "headset") })
		if i < 0 {
			t.Fatalf("no headset in %+v", list)
		}
		return list[i].ID
	}
	in, out := find(devs.Inputs), find(devs.Outputs)
	m, call, _ := voipTestRinging(t)
	_ = m.SetInput(in)
	_ = m.SetOutput(out)
	m.startAudio(call, false)

	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	sent := make(chan float64, 1000)
	go serverTestTalk(m, stop)
	go serverTestSend(m, stop, sent)

	level := func(sink string) float64 {
		cmd := exec.Command("timeout", "1.5", "parec", "-d", sink+".monitor", "--format=float32le", "--rate=16000", "--channels=1", "--latency-msec=50")
		raw, _ := cmd.Output() // timeout ends it
		x := appendSamples(nil, raw)
		if len(x) < 8000 {
			t.Fatalf("%d samples from %s", len(x), sink)
		}
		return 10 * math.Log10(echoTestPower(x[len(x)-8000:])+1e-12)
	}
	time.Sleep(time.Second)
	if on, off := level("headset"), level("fake"); on < -40 || off > -80 {
		t.Fatalf("the headset plays at %.0f dB, the default at %.0f dB", on, off)
	}
	i := m.Info()
	if i.InputID != in || i.OutputID != out || i.InputLost || i.OutputLost {
		t.Fatalf("%+v", i)
	}

	unplug()
	start := time.Now()
	voipTestWait(t, "the default devices", func() bool { i = m.Info(); return i.InputLost && i.OutputLost })
	t.Logf("switched after %v", time.Since(start))
	if i.InputID != "" || i.OutputID != "" || i.MicError || i.SpeakerError {
		t.Fatalf("%+v", i)
	}
	time.Sleep(3 * time.Second) // it learns the room
	for len(sent) > 0 {
		<-sent
	}
	played := level("fake")
	if played < -40 {
		t.Fatalf("the default plays at %.0f dB", played)
	}
	sum, n := 0.0, 0
	for len(sent) > 0 {
		sum += <-sent
		n++
	}
	if n < 15 {
		t.Fatalf("%d frames of the microphone in 1.5 s", n)
	}
	echo := 10 * math.Log10(sum/float64(n)+1e-12)
	t.Logf("the speaker plays at %.1f dB, of which %.1f dB are sent", played, echo)
	if os.Getenv("W4L_ECHO_CANCEL") != "0" && echo > played-20 {
		t.Error("the others hear themselves")
	}

	// Hanging up closes them at once.
	start = time.Now()
	m.endCall(call)
	if d := time.Since(start); d > time.Second {
		t.Errorf("hanging up took %v", d)
	}
}

// serverTestTalk is the other side: it gives the speaker frames as the call
// library would.
func serverTestTalk(m *Manager, stop <-chan struct{}) {
	tick := time.NewTicker(60 * time.Millisecond)
	defer tick.Stop()
	n, low := 0, 0.0
	seed := uint32(1)
	for {
		select {
		case <-stop:
			return
		case <-tick.C:
		}
		frame := make([]float32, meowcaller.FrameSamples)
		for i := range frame {
			seed = seed*1664525 + 1013904223
			loud := 0.05 + 0.4*math.Abs(math.Sin(float64(n)/3000))
			low += 0.4 * (float64(int32(seed))/math.MaxInt32*loud - low)
			frame[i] = float32(low)
			n++
		}
		m.mu.Lock()
		speaker := m.speaker
		m.mu.Unlock()
		if speaker != nil {
			_ = speaker.WriteFrame(frame)
		}
	}
}

// serverTestSend reads the microphone and says how loud each frame is.
func serverTestSend(m *Manager, stop <-chan struct{}, sent chan<- float64) {
	for {
		select {
		case <-stop:
			return
		default:
		}
		m.mu.Lock()
		mic := m.mic
		m.mu.Unlock()
		if mic == nil {
			time.Sleep(10 * time.Millisecond)
			continue
		}
		if f, err := mic.ReadFrame(); err == nil {
			select {
			case sent <- echoTestPower(f):
			default:
			}
		}
	}
}
