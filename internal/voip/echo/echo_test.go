package echo

import (
	"math"
	"sync"
	"testing"
)

const testSeconds = 20

// The other side's voice, and the one at this microphone.
var (
	testFar  = sync.OnceValue(func() []float64 { return testVoice(1, testSeconds, 0.15) })
	testNear = sync.OnceValue(func() []float64 { return testVoice(2, testSeconds, 0.1) })
)

// testHiss is what every microphone has: -66 dB of full scale.
func testHiss() []float64 { return testNoise(4, testSeconds*testRate, 0.0005) }

// testERLE says by how many dB the echo in mic is lower in out.
func testERLE(mic, out []float64, from, to float64) float64 {
	return testDB(testPower(testPart(mic, from, to)) / testPower(testPart(out, from, to)))
}

var testRooms = []struct {
	name  string
	room  testRoom
	clip  float64
	noise float64
	play  int // samples in a buffer of the speaker, 0: 160
	rec   int
	erle  float64 // dB, from 2 s on
	talk  float64 // dB: how clear a voice stays that speaks at the same time
}{
	{name: "desk", room: testRoom{delay: 60, gain: 0.5, rt60: 0.05}, erle: 38, talk: 18},
	{name: "room", room: testRoom{delay: 120, gain: 0.5, rt60: 0.3}, erle: 34, talk: 17},
	{name: "room with a fan", room: testRoom{delay: 120, gain: 0.5, rt60: 0.3}, noise: 0.002, erle: 35, talk: 13},
	{name: "slow devices", room: testRoom{delay: 450, gain: 0.5, rt60: 0.3}, erle: 35, talk: 16},
	{name: "fast devices", room: testRoom{delay: 5, gain: 0.5, rt60: 0.3}, erle: 33, talk: 16},
	{name: "bathroom", room: testRoom{delay: 150, gain: 0.5, rt60: 0.6}, erle: 24, talk: 13},
	{name: "echo louder than the voice", room: testRoom{delay: 120, gain: 2, rt60: 0.3, drive: 1}, erle: 28, talk: 10},
	{name: "quiet echo", room: testRoom{delay: 120, gain: 0.05, rt60: 0.3}, erle: 27, talk: 19},
	{name: "distorting speaker", room: testRoom{delay: 120, gain: 0.5, rt60: 0.3, drive: 3}, erle: 16, talk: 14},
	{name: "clipping microphone", room: testRoom{delay: 120, gain: 2, rt60: 0.3}, clip: 0.5, erle: 17, talk: 4},
	{name: "clocks 50 ppm apart", room: testRoom{delay: 120, gain: 0.5, rt60: 0.3, ppm: 50}, erle: 20, talk: 12},
	{name: "clocks 200 ppm apart", room: testRoom{delay: 120, gain: 0.5, rt60: 0.3, ppm: 200}, erle: 11, talk: 9},
	{name: "small odd buffers", room: testRoom{delay: 120, gain: 0.5, rt60: 0.3}, play: 300, rec: 400, erle: 34, talk: 16},
	{name: "large buffers", room: testRoom{delay: 400, gain: 0.5, rt60: 0.3}, play: 2720, rec: 2720, erle: 34, talk: 16},
	{name: "very odd buffers", room: testRoom{delay: 120, gain: 0.5, rt60: 0.3}, play: 171, rec: 333, erle: 34, talk: 16},
}

func TestEcho(t *testing.T) {
	for _, tc := range testRooms {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tc.room.seed = 3
			play, rec := max(tc.play, Block), max(tc.rec, Block)
			mic := testAdd(tc.room.echo(testFar()), testHiss())
			if tc.noise > 0 {
				mic = testAdd(mic, testNoise(5, len(mic), tc.noise))
			}
			out := testRun(New(), testFar(), mic, tc.clip, play, rec)
			if tc.clip > 0 {
				mic = testClip(mic, tc.clip)
			}
			got := testERLE(mic, out, 2, testSeconds)
			t.Logf("echo lowered by %.1f dB, in the first two seconds by %.1f dB", got, testERLE(mic, out, 0, 2))
			if got < tc.erle {
				t.Errorf("echo is lowered by %.1f dB only, want %.0f", got, tc.erle)
			}

			// Somebody speaks here as well, from second 8 on.
			voice := make([]float64, len(mic))
			copy(voice[8*testRate:], testNear()[8*testRate:])
			out = testRun(New(), testFar(), testAdd(mic, voice), tc.clip, play, rec)
			clear, lost := testTalk(testPart(voice, 8, testSeconds), testPart(out, 8, testSeconds))
			t.Logf("double talk: clear by %.1f dB, %.1f dB lost", clear, lost)
			if clear < tc.talk || lost > 1.5 {
				t.Errorf("the voice is clear by %.1f dB and lost %.1f dB, want %.0f and less than 1.5", clear, lost, tc.talk)
			}
		})
	}
}

func testClip(x []float64, at float64) []float64 {
	out := make([]float64, len(x))
	for i, v := range x {
		out[i] = max(-at, min(at, v))
	}
	return out
}

// testTalk compares a voice with what came out of it, 50 ms at a time: how clear
// it is on average, and how much quieter it got.
func testTalk(voice, out []float64) (clear, lost float64) {
	sum, n := 0.0, 0.0
	for at := 0; at+800 <= len(voice); at += 800 {
		if v := voice[at : at+800]; testPower(v) > 1e-4 {
			sum += max(-5, min(35, testSNR(v, out[at:at+800])))
			n++
		}
	}
	return sum / n, testDB(testPower(voice) / testPower(out))
}

// Without an echo the voice must come through as it is.
func TestVoiceStaysAsItIs(t *testing.T) {
	near := testNear()
	silence := make([]float64, len(near))
	for _, tc := range []struct {
		name string
		far  []float64
		mic  []float64
		want float64
	}{
		{"nobody else speaks", silence, near, 40},
		{"nothing is played at all", nil, near, 40},
		{"with the usual hiss", silence, testAdd(near, testHiss()), 40},
		{"with headphones", testFar(), near, 23},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out := testRun(New(), tc.far, tc.mic, 0, Block, Block)
			got := testSNR(near, out)
			t.Logf("differs by %.1f dB less than the voice", got)
			if got < tc.want {
				t.Errorf("SNR %.1f dB, want %.0f", got, tc.want)
			}
			if d := testDB(testPower(out) / testPower(near)); math.Abs(d) > 0.2 {
				t.Errorf("the voice is louder by %.2f dB", d)
			}
		})
	}
}

func TestNoiseIsLowered(t *testing.T) {
	noise := testNoise(6, testSeconds*testRate, 0.004) // -48 dB
	out := testRun(New(), nil, noise, 0, Block, Block)
	if d := testERLE(noise, out, 3, testSeconds); d < 10.5 || d > 12.5 {
		t.Errorf("noise is lowered by %.1f dB, want about 12", d)
	}
	mic := testAdd(testNear(), noise)
	out = testRun(New(), nil, mic, 0, Block, Block)
	before, after := testSNR(testNear(), mic), testSNR(testNear(), out)
	t.Logf("voice over noise: %.1f dB, was %.1f dB", after, before)
	if after < before {
		t.Errorf("the voice is less clear than before: %.1f dB, was %.1f dB", after, before)
	}
}

// What changes while the call runs: the delay when a buffer runs dry, the room
// when somebody moves the laptop, the volume.
func TestEchoChanges(t *testing.T) {
	base := testRoom{delay: 120, gain: 0.5, rt60: 0.3, seed: 3}
	for _, tc := range []struct {
		name  string
		then  func(*testRoom)
		reset bool
		want  float64 // dB in the third and fourth second after it
	}{
		{name: "80 ms later", then: func(r *testRoom) { r.delay = 200 }, want: 17},
		{name: "83.7 ms later", then: func(r *testRoom) { r.delay = 203.7 }, want: 11},
		{name: "60 ms earlier", then: func(r *testRoom) { r.delay = 60 }, want: 17},
		{name: "300 ms later", then: func(r *testRoom) { r.delay = 420 }, want: 17},
		{name: "another room", then: func(r *testRoom) { r.seed = 8 }, want: 17},
		{name: "three times as loud", then: func(r *testRoom) { r.gain = 1.5 }, want: 22},
		{name: "another device", then: func(r *testRoom) { r.delay, r.seed = 300, 9 }, reset: true, want: 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			after := base
			tc.then(&after)
			before, then := testAdd(base.echo(testFar()), testHiss()), testAdd(after.echo(testFar()), testHiss())
			got := 0.0
			times := []int{6, 8, 10, 12} // it depends on what is said just then
			for _, s := range times {
				at, end := s*testRate, (s+4)*testRate
				mic := append(append([]float64(nil), before[:at]...), then[at:end]...)
				c, out := New(), []float64(nil)
				if tc.reset {
					testRun(c, testFar()[:at], mic[:at], 0, Block, Block)
					c.Reset()
					out = append(mic[:at:at], testRun(c, testFar()[at:end], mic[at:], 0, Block, Block)...)
				} else {
					out = testRun(c, testFar()[:end], mic, 0, Block, Block)
				}
				got += min(30, testERLE(mic, out, float64(s+2), float64(s+4))) / float64(len(times))
			}
			t.Logf("lowered by %.1f dB", got)
			if got < tc.want {
				t.Errorf("the echo is lowered by %.1f dB, want %.0f", got, tc.want)
			}
		})
	}
}

// Headphones are plugged in: what the filter learned must not become an echo of
// its own.
func TestEchoIsGone(t *testing.T) {
	mic := testRoom{delay: 120, gain: 0.5, rt60: 0.3, seed: 3}.echo(testFar())
	clear(mic[10*testRate:])
	mic = testAdd(mic, testHiss())
	out := testRun(New(), testFar(), mic, 0, Block, Block)
	if p := testDB(testPower(testPart(out, 11, testSeconds))); p > -70 {
		t.Errorf("%.0f dB of nothing", p)
	}
}

func TestDelayIsOneBlock(t *testing.T) {
	if n := len(New().Process(nil, make([]float32, Block-1))); n != 0 {
		t.Fatalf("%d samples of an unfinished block", n)
	}
	// Quiet enough to be below what counts as noise.
	mic := make([]float32, 4*Block)
	mic[Block+7] = 0.5
	c, out := New(), []float32{42}
	for _, v := range mic { // one by one
		out = c.Process(out, []float32{v})
	}
	if len(out) != 1+len(mic) || out[0] != 42 {
		t.Fatalf("%d samples from %d, after %v", len(out)-1, len(mic), out[0])
	}
	if got := out[1+Delay+Block+7]; math.Abs(float64(got)-0.5) > 1e-6 {
		t.Errorf("the click is %v, want 0.5 after %d samples", got, Delay)
	}
}

func TestBrokenInput(t *testing.T) {
	nan, inf := float32(math.NaN()), float32(math.Inf(1))
	far, near := testFloats(testFar()[:4*testRate], 0), testFloats(testNear()[:4*testRate], 0)
	bad := map[int]float32{5000: nan, 9000: inf, 13000: -inf, 17000: 1e30, 21000: math.MaxFloat32}
	for at, v := range bad {
		far[at], near[at+3000] = v, v
	}
	c := New()
	var out []float32
	for at := 0; at < len(near); at += Block {
		c.Played(far[at : at+Block])
		out = c.Process(out, near[at:at+Block])
	}
	if len(out) != len(near) {
		t.Fatalf("%d samples from %d", len(out), len(near))
	}
	for i, v := range out {
		if !(math.Abs(float64(v)) <= 1) {
			t.Fatalf("sample %d is %v", i, v)
		}
	}
	if testPower(testPart(testDoubles(out), 2, 4)) < 1e-4 {
		t.Error("nothing is heard after the broken sound")
	}
}

func testDoubles(x []float32) []float64 {
	out := make([]float64, len(x))
	for i, v := range x {
		out[i] = float64(v)
	}
	return out
}

func TestLimiter(t *testing.T) {
	loud := testVoice(5, 6, 0.7)
	out := testRun(New(), nil, loud, 0, Block, Block)
	for i, v := range out {
		if math.Abs(v) > limitLevel+0.02 {
			t.Fatalf("sample %d is %.2f", i, v)
		}
	}
	if lost := testDB(testPower(loud) / testPower(out)); lost > 3 {
		t.Errorf("%.1f dB quieter", lost)
	}
	var l limiter
	l.forget()
	x := [Block]float64{3}
	l.run(&x)
	if x[0] > limitLevel || l.gain > limitLevel/3 {
		t.Errorf("a peak of 3 is %.2f, gain %.2f", x[0], l.gain)
	}
	for range 600 {
		x = [Block]float64{0.5, 0.5}
		l.run(&x)
	}
	if l.gain != 1 || x[1] != 0.5 {
		t.Errorf("6 s later the gain is %v and 0.5 becomes %v", l.gain, x[1])
	}
}

// The microphone may pause (muted by the system, or a device that hangs) while
// the speaker plays on, and the other way round.
func TestPauses(t *testing.T) {
	far := testFar()
	mic := testAdd(testRoom{delay: 120, gain: 0.5, rt60: 0.3, seed: 3}.echo(far), testHiss())
	f, m := testFloats(far, 0), testFloats(mic, 0)
	at := 4 * testRate
	c := New()
	testRun(c, far[:at], mic[:at], 0, Block, Block)
	c.Played(f[at : at+3*testRate]) // more than is kept
	at += 3 * testRate
	out := testRun(c, far[at:at+5*testRate], mic[at:at+5*testRate], 0, Block, Block)
	if got := testERLE(mic[at:at+5*testRate], out, 2, 5); got < 15 {
		t.Errorf("after a pause of the microphone the echo is lowered by %.1f dB", got)
	}
	at += 5 * testRate
	for range 3 { // the speaker is quiet for 3 s
		c.Process(nil, m[:testRate])
	}
	out = testRun(c, far[at:], mic[at:], 0, Block, Block)
	if got := testERLE(mic[at:], out, 3, 8); got < 15 {
		t.Errorf("after a pause of the speaker the echo is lowered by %.1f dB", got)
	}
}

func TestNoAllocations(t *testing.T) {
	far := testFloats(testFar(), 0)
	c := New()
	out := make([]float32, 0, 2*Block)
	at := 0
	if n := testing.AllocsPerRun(300, func() {
		c.Played(far[at : at+Block])
		out = c.Process(out[:0], far[at:at+Block])
		at += Block
	}); n != 0 {
		t.Errorf("%v allocations for a block", n)
	}
}

// The devices have threads of their own.
func TestThreads(t *testing.T) {
	far := testFloats(testFar()[:2*testRate], 0)
	c := New()
	var wg sync.WaitGroup
	wg.Go(func() {
		for at := 0; at+300 <= len(far); at += 300 {
			c.Played(far[at : at+300])
		}
	})
	wg.Go(func() {
		for range 50 {
			c.Reset()
		}
	})
	n := 0
	for at := 0; at < len(far); at += 400 {
		n += len(c.Process(nil, far[at:at+400]))
	}
	wg.Wait()
	if n < len(far)-51*Block || n > len(far) {
		t.Errorf("%d samples from %d", n, len(far))
	}
}

func BenchmarkProcess(b *testing.B) {
	far := testFloats(testFar(), 0)
	c := New()
	out := make([]float32, 0, 2*Block)
	at := 0
	for b.Loop() {
		c.Played(far[at : at+Block])
		out = c.Process(out[:0], far[at:at+Block])
		at = (at + Block) % (len(far) - Block)
	}
	b.ReportMetric(100*b.Elapsed().Seconds()/float64(b.N)/0.01, "%core")
}
