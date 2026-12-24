package voip

import (
	"encoding/binary"
	"io"
	"math"
	"math/rand/v2"
	"testing"
	"testing/synctest"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
)

const micTestFrame = 60 * time.Millisecond

// micTestTalker feeds a micSource: every sample is the number of
// milliseconds since start at which it was spoken, plus one, so that
// a frame shows how old it is and silence is zero.
type micTestTalker struct {
	src   *micSource
	start time.Time
	next  int // samples spoken so far
}

func (k *micTestTalker) speak(samples int) {
	buf := make([]byte, samples*4)
	for i := range samples {
		ms := float32(k.next)/16 + 1
		binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(ms))
		k.next++
	}
	k.src.capture(buf)
}

// run delivers everything spoken until the end, in buffers that arrive
// every period, each up to jitter late.
func (k *micTestTalker) run(period, jitter time.Duration, end time.Duration) {
	rng := rand.New(rand.NewPCG(1, 2))
	for at := period; at <= end; at += period {
		late := time.Duration(0)
		if jitter > 0 {
			late = time.Duration(rng.Int64N(int64(jitter)))
		}
		time.Sleep(time.Until(k.start.Add(at + late)))
		k.speak(int(at.Milliseconds()*16) - k.next)
	}
}

// micTestPlay reads like meowcaller's send loop: one frame per tick, waiting
// when none is there. It returns the first sample of each frame and how old
// the frame's newest sample was when it was read.
func micTestPlay(src *micSource, start time.Time, end time.Duration) (first []float32, age []time.Duration) {
	tick := time.NewTicker(micTestFrame)
	defer tick.Stop()
	for time.Since(start) < end {
		<-tick.C
		f, err := src.ReadFrame()
		if err != nil {
			return first, age
		}
		first = append(first, f[0])
		spoken := time.Duration(f[len(f)-1]-1) * time.Millisecond
		age = append(age, time.Since(start)-spoken)
	}
	return first, age
}

// No word may get lost however the sound server cuts the recording into
// buffers, and the queue must not add up delay over a call.
func TestMicBurstsLoseNothing(t *testing.T) {
	for _, tc := range []struct {
		name           string
		period, jitter time.Duration
	}{
		{"miniaudio default", 10 * time.Millisecond, 0},
		{"20 ms with jitter", 20 * time.Millisecond, 45 * time.Millisecond},
		{"one frame", 60 * time.Millisecond, 0},
		{"PipeWire 4096", 85 * time.Millisecond, 0},
		{"128 ms", 128 * time.Millisecond, 0},
		{"128 ms with jitter", 128 * time.Millisecond, 20 * time.Millisecond},
		{"PipeWire 8192", 170 * time.Millisecond, 0},
	} {
		synctest.Test(t, func(t *testing.T) {
			const length = 2 * time.Minute
			src := newMicSource()
			k := &micTestTalker{src: src, start: time.Now()}
			go k.run(tc.period, tc.jitter, length)
			time.Sleep(7 * time.Millisecond) // the two clocks are not in step
			first, age := micTestPlay(src, k.start, length-time.Second)
			lost := 0
			for i := 1; i < len(first); i++ {
				if d := first[i] - first[i-1]; d != 60 {
					lost++
				}
			}
			// The first frames settle the queue once.
			if want := int(length/micTestFrame) - 25; lost > 1 || len(first) < want {
				t.Errorf("%s: %d gaps in %d frames (want at least %d)", tc.name, lost, len(first), want)
			}
			worst := time.Duration(0)
			for _, a := range age[len(age)/2:] {
				worst = max(worst, a)
			}
			if limit := tc.period + tc.jitter + 2*micTestFrame; worst > limit {
				t.Errorf("%s: sound up to %v old, want at most %v", tc.name, worst, limit)
			}
			t.Logf("%-20s %d frames, %d gaps, at most %v old", tc.name, len(first), lost, worst)
			time.Sleep(time.Minute) // let the talker finish
		})
	}
}

// What was recorded while the call still connected, or during a stall, must
// not delay the rest of the call.
func TestMicBacklogIsDropped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := newMicSource()
		k := &micTestTalker{src: src, start: time.Now()}
		go k.run(10*time.Millisecond, 0, time.Minute)
		time.Sleep(20 * time.Second) // connecting
		synctest.Wait()
		_, age := micTestPlay(src, k.start, 30*time.Second)
		if age[0] > 2*micTestFrame || age[len(age)-1] > 2*micTestFrame {
			t.Fatalf("after connecting: first frame %v old, later %v", age[0], age[len(age)-1])
		}
		time.Sleep(2 * time.Second) // the sender hangs
		synctest.Wait()
		_, age = micTestPlay(src, k.start, 40*time.Second)
		if age[0] > 2*micTestFrame {
			t.Fatalf("after a stall: %v old", age[0])
		}
		// A stall too short to be noticed is trimmed within seconds.
		time.Sleep(150 * time.Millisecond)
		_, age = micTestPlay(src, k.start, 50*time.Second)
		if last := age[len(age)-1]; last > 2*micTestFrame {
			t.Fatalf("after a short stall: still %v old", last)
		}
		time.Sleep(time.Minute)
	})
}

func TestMicQueueIsBounded(t *testing.T) {
	src := newMicSource()
	k := &micTestTalker{src: src, start: time.Now()}
	for range 100 {
		k.speak(meowcaller.FrameSamples + 1)
	}
	if len(src.frames) != micQueueFrames {
		t.Fatalf("%d frames queued", len(src.frames))
	}
	// The newest frames are kept, in order.
	oldest := (<-src.frames)[0]
	if want := float32((100-micQueueFrames)*60 + 1); oldest != want {
		t.Fatalf("oldest queued frame spoken at %v, want %v", oldest, want)
	}
}

func micTestSilent(f []float32) bool {
	for _, s := range f {
		if s != 0 {
			return false
		}
	}
	return len(f) == meowcaller.FrameSamples
}

// Muting: nothing spoken from then on, or still queued, may be read; nothing
// spoken while muted comes out after unmuting.
func TestMicMuteLeaksNothing(t *testing.T) {
	src := newMicSource()
	k := &micTestTalker{src: src, start: time.Now()}
	k.speak(3*meowcaller.FrameSamples + 500)
	src.SetMuted(true)
	src.SetMuted(true) // no second wake-up frame
	if n := len(src.frames); n != 1 {
		t.Fatalf("%d frames queued after muting, want one of silence", n)
	}
	if f := <-src.frames; !micTestSilent(f) {
		t.Fatal("speech from before the mute was still queued")
	}
	k.speak(2 * meowcaller.FrameSamples)
	for range 2 {
		if f := <-src.frames; !micTestSilent(f) {
			t.Fatal("speech leaked while muted")
		}
	}
	k.speak(meowcaller.FrameSamples + 700)
	src.SetMuted(false)
	if n := len(src.frames); n != 0 {
		t.Fatalf("%d frames kept over the unmute", n)
	}
	unmuted := float32(k.next)/16 + 1
	// The buffer that arrives next was partly spoken before the unmute.
	k.speak(3 * meowcaller.FrameSamples)
	for i := range 3 {
		for _, v := range <-src.frames {
			if v != 0 && v < unmuted+60 {
				t.Fatalf("frame %d holds speech of %v ms, unmuted at %v", i, v, unmuted)
			}
			if v == 0 && i > 0 {
				t.Fatalf("frame %d is still silent", i)
			}
		}
	}
}

func TestMicMuteWakesReader(t *testing.T) {
	src := newMicSource()
	got := make(chan []float32, 1)
	go func() {
		f, _ := src.ReadFrame()
		got <- f
	}()
	time.Sleep(10 * time.Millisecond) // let ReadFrame block on the empty queue
	src.SetMuted(true)
	select {
	case f := <-got:
		if !micTestSilent(f) {
			t.Fatal("woken with something else than silence")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ReadFrame stayed blocked after mute")
	}
}

// Close frees a blocked reader, as when another microphone is picked while
// this one delivers nothing.
func TestMicCloseWakesReader(t *testing.T) {
	src := newMicSource()
	got := make(chan error, 1)
	go func() {
		_, err := src.ReadFrame()
		got <- err
	}()
	time.Sleep(10 * time.Millisecond)
	src.once.Do(func() { close(src.done) }) // what Close does first; the rest needs a device
	select {
	case err := <-got:
		if err != io.EOF {
			t.Fatalf("err %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ReadFrame stayed blocked after Close")
	}
	src.capture(make([]byte, 100*meowcaller.FrameSamples)) // a late callback does not block
}

// Reading, capturing and muting at once, for the race detector: a frame read
// after SetMuted(true) returned is silent.
func TestMicMuteRace(t *testing.T) {
	src := newMicSource()
	k := &micTestTalker{src: src, start: time.Now()}
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
				k.speak(700)
			}
		}
	}()
	for range 200 {
		src.SetMuted(true)
		for range 3 {
			if f, _ := src.ReadFrame(); !micTestSilent(f) {
				t.Error("speech after mute")
			}
		}
		src.SetMuted(false)
		_, _ = src.ReadFrame()
	}
	close(stop)
	<-done
}
