package voip

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	meowcaller "github.com/purpshell/meowcaller"

	"github.com/lugvitc/whats4linux/internal/misc"
)

var (
	deltaUnit    = []byte{0, 0, 0, 1, 0x41, 1}
	settingsUnit = []byte{0, 0, 0, 1, 0x67, 1, 0, 0, 0, 1, 0x68, 2}
)

func TestClassifyUnit(t *testing.T) {
	for _, tc := range []struct {
		au   []byte
		want unitKind
	}{
		{nil, unitDelta},
		{[]byte{1, 2, 3}, unitDelta},
		{[]byte{0, 0, 1}, unitDelta}, // a start code and nothing after it
		{deltaUnit, unitDelta},
		{keyUnit, unitKey},
		{settingsUnit, unitSettings},
		{slices.Concat(settingsUnit, keyUnit), unitKey},
		{[]byte{0, 0, 1, 9, 0xf0, 0, 0, 1, 0x65, 1}, unitKey},
		{slices.Concat([]byte{0, 0, 0, 1, 6, 5}, deltaUnit), unitDelta},
	} {
		if got := classifyUnit(tc.au); got != tc.want {
			t.Errorf("% x: %v, want %v", tc.au, got, tc.want)
		}
	}
}

// queueTestFill pushes a unit per letter: K keyframe, S parameter sets, P
// delta. Each carries its position so that the test can name what is left.
func queueTestFill(q *unitQueue, now time.Time, kinds string) (refused int) {
	for i, k := range kinds {
		au := map[rune][]byte{'K': keyUnit, 'S': settingsUnit, 'P': deltaUnit}[k]
		if !q.push(au, i, now) {
			refused++
		}
	}
	return refused
}

func queueTestRest(q *unitQueue) string {
	var out []string
	for {
		u, ok := q.pop()
		if !ok {
			return strings.Join(out, " ")
		}
		out = append(out, fmt.Sprintf("%c%d", "PSK"[u.kind], u.orientation))
	}
}

// When ffmpeg falls behind, only whole stretches up to a keyframe may be
// missing: every delta frame that is kept follows the frame it was made for.
func TestUnitQueueDropsToKeyframe(t *testing.T) {
	full := strings.Repeat("P", videoQueueUnits)
	now := time.Now()
	for _, tc := range []struct{ name, push, want string }{
		{"nothing lost", "KPPKP", "K0 P1 P2 K3 P4"},
		{"to the newest keyframe", "K" + full[:27] + "KPP", "K28 P29 P30"},
		{"parameter sets before it stay", "S" + full[:26] + "SKPP", "S27 K28 P29 P30"},
		{"a keyframe replaces all", full + "K", fmt.Sprintf("K%d", videoQueueUnits)},
		{"a keyframe keeps parameter sets", "S" + full[1:] + "K", fmt.Sprintf("S0 K%d", videoQueueUnits)},
	} {
		q := newUnitQueue()
		queueTestFill(&q, now, tc.push)
		got := queueTestRest(&q)
		if got != tc.want {
			t.Errorf("%s: left %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestUnitQueueWaitsForKeyframe(t *testing.T) {
	q := newUnitQueue()
	now := time.Now()
	queueTestFill(&q, now, "K"+strings.Repeat("P", videoQueueUnits-1))
	// Full, and no keyframe to jump to: what is queued stays, new deltas go.
	if n := queueTestFill(&q, now, "PPP"); n != 3 {
		t.Fatalf("%d of 3 refused", n)
	}
	for range 10 {
		q.pop()
	}
	// There is room again, but the chain of delta frames is broken.
	if q.push(deltaUnit, 0, now.Add(keyframeWait/2)) {
		t.Fatal("delta frame taken after a gap")
	}
	// Parameter sets always pass, and a keyframe ends the wait.
	if !q.push(settingsUnit, 0, now) || !q.push(keyUnit, 0, now) || !q.push(deltaUnit, 0, now) {
		t.Fatal("refused after a keyframe")
	}
	// Without a keyframe, damaged pictures are better than none.
	q = newUnitQueue()
	queueTestFill(&q, now, "K"+strings.Repeat("P", videoQueueUnits))
	q.pop()
	if !q.push(deltaUnit, 0, now.Add(keyframeWait)) {
		t.Fatal("still waiting for a keyframe after keyframeWait")
	}
	// A full queue makes room for parameter sets.
	q = newUnitQueue()
	queueTestFill(&q, now, "K"+strings.Repeat("P", videoQueueUnits-1)+"S")
	if rest := queueTestRest(&q); !strings.HasSuffix(rest, fmt.Sprintf("S%d", videoQueueUnits)) {
		t.Fatalf("parameter sets lost: %s", rest)
	}
}

func TestUnitQueueBounds(t *testing.T) {
	q := newUnitQueue()
	now := time.Now()
	big := append(slices.Clone(keyUnit), make([]byte, videoQueueBytes/3)...)
	for range 10 {
		q.push(big, 0, now)
		q.push(append(slices.Clone(deltaUnit), make([]byte, videoQueueBytes/3)...), 0, now)
		q.push(append(slices.Clone(settingsUnit), make([]byte, videoQueueBytes/3)...), 0, now)
		if q.bytes > videoQueueBytes || len(q.units) > videoQueueUnits {
			t.Fatalf("%d units, %d bytes", len(q.units), q.bytes)
		}
	}
	if q.push(nil, 0, now) || q.push(make([]byte, videoQueueBytes+1), 0, now) {
		t.Fatal("empty or oversized unit taken")
	}
	queueTestRest(&q)
	if q.bytes != 0 {
		t.Fatalf("%d bytes counted in an empty queue", q.bytes)
	}
}

func TestOrientationFollowsItsPicture(t *testing.T) {
	var q orientationQueue
	if q.received() != 0 {
		t.Fatal("not upright without a unit")
	}
	for i := 0; i < 200; i += 2 { // up to two units at once inside ffmpeg
		q.sent(i % 4)
		q.sent((i + 1) % 4)
		for j := i; j < i+2; j++ {
			if got := q.received(); got != j%4 {
				t.Fatalf("picture %d turned %d, want %d", j, got, j%4)
			}
		}
	}
}

// Units without a picture must not shift the orientation of all later
// pictures, nor make the queue grow.
func TestOrientationCatchesUp(t *testing.T) {
	var q orientationQueue
	for range 1000 { // a third of the units is damaged
		q.sent(1)
		q.sent(1)
		q.sent(1)
		q.received()
		q.received()
	}
	if len(q.units) > maxUnitsInside {
		t.Fatalf("%d units remembered", len(q.units))
	}
	for range 2 * orientationReads { // healthy again
		q.sent(1)
		q.received()
	}
	q.sent(2) // the phone is turned
	if got := q.received(); got != 2 {
		t.Fatalf("the next picture is turned %d", got)
	}
	// More pictures than units: the last orientation holds.
	for range 10 {
		if got := q.received(); got != 2 {
			t.Fatalf("turned %d", got)
		}
	}
}

func TestWatchdog(t *testing.T) {
	var w watchdog
	now := time.Now()
	w.reset(now)
	for i := range 10 * stuckUnits { // many units at once are no reason yet
		if w.fed(now.Add(stuckAfter - 1)) {
			t.Fatalf("stuck after %d units in less than %v", i, stuckAfter)
		}
	}
	if !w.fed(now.Add(stuckAfter)) {
		t.Fatal("not noticed")
	}
	w.reset(now)
	if w.fed(now.Add(time.Hour)) { // the peer sent nothing for long
		t.Fatal("one unit after a pause counts as stuck")
	}
}

func TestBoxedSize(t *testing.T) {
	for _, tc := range [][2]int{{0, 0}, {1, 1}, {7, 5}, {8, 6}, {8, 1}, {3, 6}} {
		box := make([]byte, 8*6*4)
		for y := range tc[1] {
			for x := range tc[0] {
				box[(y*8+x)*4+3] = 255 // black, but opaque
			}
		}
		if w, h := boxedSize(box, 8, 6); w != tc[0] || h != tc[1] {
			t.Errorf("%v: found %dx%d", tc, w, h)
		}
	}
}

func TestUprightFrame(t *testing.T) {
	const w, h, stride = 3, 2, 5 * 4
	pix := bytes.Repeat([]byte{99}, stride*h) // 99: padding, must not show
	at := func(x, y int) [4]byte { return [4]byte{byte(x), byte(y), 7, 255} }
	for y := range h {
		for x := range w {
			p := at(x, y)
			copy(pix[y*stride+x*4:], p[:])
		}
	}
	for turns, want := range map[int][][][4]byte{
		0:  {{at(0, 0), at(1, 0), at(2, 0)}, {at(0, 1), at(1, 1), at(2, 1)}},
		1:  {{at(0, 1), at(0, 0)}, {at(1, 1), at(1, 0)}, {at(2, 1), at(2, 0)}},
		2:  {{at(2, 1), at(1, 1), at(0, 1)}, {at(2, 0), at(1, 0), at(0, 0)}},
		3:  {{at(2, 0), at(2, 1)}, {at(1, 0), at(1, 1)}, {at(0, 0), at(0, 1)}},
		-1: {{at(2, 0), at(2, 1)}, {at(1, 0), at(1, 1)}, {at(0, 0), at(0, 1)}},
		5:  {{at(0, 1), at(0, 0)}, {at(1, 1), at(1, 0)}, {at(2, 1), at(2, 0)}},
	} {
		f := uprightFrame(decodedPicture{pix: pix, stride: stride, w: w, h: h, orientation: turns})
		if f.Width != len(want[0]) || f.Height != len(want) || len(f.Data) != w*h*4 {
			t.Fatalf("%d turns: %dx%d", turns, f.Width, f.Height)
		}
		for y, row := range want {
			for x, p := range row {
				if got := [4]byte(f.Data[(y*f.Width+x)*4:]); got != p {
					t.Errorf("%d turns: pixel %d,%d is %v, want %v", turns, x, y, got, p)
				}
			}
		}
		// The frame must not change when the decoder reuses its buffer.
		before := bytes.Clone(f.Data)
		clear(pix)
		if !bytes.Equal(before, f.Data) {
			t.Fatal("frame shares the decoder's buffer")
		}
		for y := range h {
			for x := range w {
				p := at(x, y)
				copy(pix[y*stride+x*4:], p[:])
			}
		}
	}
}

// A new decoder can only begin with a keyframe or parameter sets.
func TestReceiverStartsAtKeyframe(t *testing.T) {
	prev := newVideoDecoderFn
	t.Cleanup(func() { newVideoDecoderFn = prev })
	started := 0
	newVideoDecoderFn = func(func(decodedPicture)) (videoDecoder, error) { started++; return &fakeVideoDecoder{}, nil }
	r := newVideoReceiver(func(VideoFrame) {}, func() { t.Error("trouble") })
	defer r.Close()
	_ = r.WriteVideo(deltaUnit)
	if started != 0 {
		t.Fatal("started with a delta frame")
	}
	_ = r.WriteVideo(settingsUnit)
	_ = r.WriteVideo(deltaUnit)
	if started != 1 {
		t.Fatalf("started %d decoders", started)
	}
}

// A stream that kills every decoder must not start processes in a loop, and
// the user is told; a decoder that works resets all that.
func TestReceiverBacksOff(t *testing.T) {
	prev := newVideoDecoderFn
	t.Cleanup(func() { newVideoDecoderFn = prev })
	for name, broken := range map[string]func() (videoDecoder, error){
		"cannot start": func() (videoDecoder, error) { return nil, errors.New("ffmpeg is missing") },
		"dies":         func() (videoDecoder, error) { return &fakeVideoDecoder{writeErr: errors.New("broken pipe")}, nil },
	} {
		synctest.Test(t, func(t *testing.T) {
			var starts []time.Time
			var good *fakeVideoDecoder
			works := false
			newVideoDecoderFn = func(onPicture func(decodedPicture)) (videoDecoder, error) {
				starts = append(starts, time.Now())
				if works {
					good = &fakeVideoDecoder{onPicture: onPicture}
					return good, nil
				}
				return broken()
			}
			troubles, frames := 0, 0
			r := newVideoReceiver(func(VideoFrame) { frames++ }, func() { troubles++ })
			feed := func(d time.Duration) {
				for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(33 * time.Millisecond) {
					if err := r.WriteVideo(keyUnit); err != nil {
						t.Fatal(err)
					}
				}
			}
			feed(10 * time.Minute)
			if n := len(starts); n > 27 || n < 15 || troubles != n {
				t.Fatalf("%s: %d decoders started in ten minutes, %d reports", name, n, troubles)
			}
			for i := 1; i < len(starts); i++ {
				if d := starts[i].Sub(starts[i-1]); d < decoderRetryMin || d > decoderRetryMax+time.Second {
					t.Fatalf("%s: attempt %d after %v", name, i, d)
				}
			}
			// A decoder that shows pictures and dies soon is still suspicious ...
			works = true
			for good == nil {
				feed(33 * time.Millisecond)
			}
			raw := make([]byte, videoDecodeW*videoDecodeH*4)
			good.emit(raw)
			fail := func() (after time.Duration) {
				n, dead := len(starts), good
				dead.mu.Lock()
				dead.writeErr = errors.New("broken pipe")
				dead.mu.Unlock()
				at := time.Now()
				for len(starts) == n {
					feed(33 * time.Millisecond)
				}
				if !dead.closed {
					t.Fatalf("%s: dead decoder not closed", name)
				}
				return starts[n].Sub(at)
			}
			troubles = 0
			if d := fail(); d < decoderRetryMax {
				t.Fatalf("%s: young decoder replaced after %v", name, d)
			}
			// ... one that ran for a while is replaced at once.
			good.emit(raw)
			feed(decoderProven)
			if d := fail(); d > decoderRetryMin+time.Second {
				t.Fatalf("%s: proven decoder replaced after %v", name, d)
			}
			if troubles != 0 || frames != 2 {
				t.Fatalf("%s: %d reports, %d frames", name, troubles, frames)
			}
			_ = r.Close()
		})
	}
}

// The user learns that the peer's video cannot be shown, until it can.
func TestVideoErrorInInfo(t *testing.T) {
	voipTestInstall(t)
	prev := newVideoDecoderFn
	t.Cleanup(func() { newVideoDecoderFn = prev })
	dec := &fakeVideoDecoder{}
	missing := true
	newVideoDecoderFn = func(onPicture func(decodedPicture)) (videoDecoder, error) {
		if missing {
			return nil, exec.ErrNotFound
		}
		dec.onPicture = onPicture
		return dec, nil
	}
	m, call, _ := voipTestRinging(t)
	m.mu.Lock()
	m.call = nil
	m.mu.Unlock()
	if err := m.adopt(call, "incoming", "a@s.whatsapp.net"); err != nil {
		t.Fatal(err)
	}
	told := make(chan bool, 16)
	m.SetOnChange(func(i Info) { told <- i.VideoError })
	want := func(v bool) {
		t.Helper()
		for {
			select {
			case got := <-told:
				if got == v {
					if m.Info().VideoError != v {
						t.Fatalf("Info disagrees with the notification %v", v)
					}
					return
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("no notification with VideoError=%v", v)
			}
		}
	}
	_ = m.videoSink.WriteVideo(keyUnit)
	want(true)
	missing = false
	m.videoSink.mu.Lock()
	m.videoSink.retryAt = time.Time{}
	m.videoSink.mu.Unlock()
	_ = m.videoSink.WriteVideo(keyUnit)
	dec.emit(make([]byte, videoDecodeW*videoDecodeH*4))
	want(false)
	if _, seq := m.Frame(); seq != 1 {
		t.Fatalf("frame %d", seq)
	}
	// Not of interest any more once the peer turns the camera off.
	m.videoTrouble(call)
	want(true)
	m.mu.Lock()
	m.media = call
	m.mu.Unlock()
	m.onVideoState(call, meowcaller.VideoState{Raw: 6})
	want(false)
	m.videoTrouble(&meowcaller.Call{}) // another call's decoder
	if m.Info().VideoError {
		t.Fatal("trouble of another call")
	}
}

// decodeTestStream encodes a synthetic video into access units.
func decodeTestStream(t *testing.T, size string, frames, keyint int) [][]byte {
	t.Helper()
	encoder, err := misc.H264Encoder(context.Background())
	if err != nil {
		t.Skipf("no H.264 encoder: %v", err)
	}
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-f", "lavfi", "-i", "testsrc2=rate=30:size=" + size,
		"-frames:v", fmt.Sprint(frames), "-c:v", encoder, "-pix_fmt", "yuv420p", "-g", fmt.Sprint(keyint), "-bf", "0"}
	if encoder == "libx264" {
		args = append(args, "-preset", "ultrafast", "-tune", "zerolatency")
	}
	out, err := exec.Command("ffmpeg", append(args, "-bsf:v", "h264_metadata=aud=insert", "-f", "h264", "pipe:1")...).Output()
	if err != nil {
		t.Fatalf("encode %s: %v", size, err)
	}
	p := &annexBReader{r: bytes.NewReader(out)}
	var units [][]byte
	for {
		au, err := p.nextAU()
		if err != nil {
			break
		}
		units = append(units, au)
	}
	if len(units) != frames {
		t.Fatalf("%s: %d access units for %d frames", size, len(units), frames)
	}
	return units
}

// frameCollector gathers what a receiver emits.
type frameCollector struct {
	mu     sync.Mutex
	frames []VideoFrame
}

func (c *frameCollector) add(f VideoFrame) {
	c.mu.Lock()
	c.frames = append(c.frames, f)
	c.mu.Unlock()
}
func (c *frameCollector) all() []VideoFrame {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.frames)
}

// The real decoder follows a peer that changes the size and the format of its
// video in the middle of the call, without letterbox pixels in the frames.
func TestDecoderFollowsSizeChanges(t *testing.T) {
	var c frameCollector
	r := newVideoReceiver(c.add, func() { t.Error("trouble") })
	defer r.Close()
	total := 0
	for _, tc := range []struct {
		size  string
		turns int // as RTP metadata
		w, h  int
	}{
		{"320x180", 0, 320, 180}, // never scaled up
		{"1280x720", 0, 640, 360},
		{"720x1280", 0, 270, 480},
		{"640x480", 0, 640, 480},
		{"640x480", 1, 480, 640}, // a phone held upright: turned after decoding
		{"178x100", 0, 178, 100},
	} {
		units := decodeTestStream(t, tc.size, 12, 30)
		r.SetOrientation(tc.turns)
		for _, au := range units {
			_ = r.WriteVideo(au)
			time.Sleep(5 * time.Millisecond)
		}
		total += len(units)
		// Every access unit has given its picture, without waiting for more.
		voipTestWait(t, tc.size, func() bool { return len(c.all()) == total })
		f := c.all()[total-1]
		if f.Width != tc.w || f.Height != tc.h || len(f.Data) != tc.w*tc.h*4 {
			t.Fatalf("%s turned %d: %dx%d, %d bytes, want %dx%d", tc.size, tc.turns, f.Width, f.Height, len(f.Data), tc.w, tc.h)
		}
		for i := 3; i < len(f.Data); i += 4 {
			if f.Data[i] != 255 {
				t.Fatalf("%s: padding in the frame at pixel %d", tc.size, i/4)
			}
		}
	}
}

// Bursts after a pause lose nothing and leave nothing behind in ffmpeg.
func TestDecoderKeepsUp(t *testing.T) {
	units := decodeTestStream(t, "640x480", 90, 30)
	var c frameCollector
	r := newVideoReceiver(c.add, func() { t.Error("trouble") })
	defer r.Close()
	for i, au := range units {
		if i%20 == 19 {
			time.Sleep(150 * time.Millisecond) // the network hangs, then all comes at once
		} else if i%20 < 14 {
			time.Sleep(10 * time.Millisecond)
		}
		_ = r.WriteVideo(au)
	}
	voipTestWait(t, "all pictures", func() bool { return len(c.all()) == len(units) })
}

// Whatever a hostile peer sends, the receiver neither panics nor blocks, and
// Close ends ffmpeg.
func TestDecoderSurvivesGarbage(t *testing.T) {
	good := decodeTestStream(t, "320x240", 10, 5)
	r := newVideoReceiver(func(VideoFrame) {}, func() {})
	began := time.Now()
	for i := range 300 {
		au := bytes.Clone(good[i%len(good)])
		for j := i % 7; j < len(au); j += 11 {
			au[j] ^= byte(i*j + 1)
		}
		if i%3 == 0 {
			au = slices.Concat(good[0][:min(60, len(good[0]))], au)
		}
		_ = r.WriteVideo(au)
	}
	if d := time.Since(began); d > 2*time.Second {
		t.Fatalf("the call's receive loop was held up for %v", d)
	}
	r.mu.Lock()
	dec, _ := r.dec.(*ffmpegDecoder)
	r.mu.Unlock()
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if dec != nil && dec.cmd.ProcessState == nil {
		t.Fatal("ffmpeg still runs after Close")
	}
}

// The size of a picture is up to the peer; the memory for it is not.
func TestDecoderRefusesHugePictures(t *testing.T) {
	units := decodeTestStream(t, "2560x1440", 5, 5)
	var c frameCollector
	r := newVideoReceiver(c.add, func() {})
	defer r.Close()
	for _, au := range units {
		_ = r.WriteVideo(au)
	}
	// A normal stream behind it still decodes, by this or the next decoder.
	small := decodeTestStream(t, "320x240", 30, 5)
	deadline := time.Now().Add(20 * time.Second)
	for i := 0; len(c.all()) == 0; i++ {
		if time.Now().After(deadline) {
			t.Fatal("no picture after the oversized ones")
		}
		_ = r.WriteVideo(small[i%len(small)])
		time.Sleep(20 * time.Millisecond)
	}
	if f := c.all()[0]; f.Width != 320 || f.Height != 240 {
		t.Fatalf("an oversized picture came through as %dx%d", f.Width, f.Height)
	}
}

func TestDecoderWithoutFFmpeg(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("ffmpeg is also searched next to the program")
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := newFFmpegDecoder(func(decodedPicture) {}); !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("err %v", err)
	}
}

func BenchmarkUprightFrame(b *testing.B) {
	box := make([]byte, videoBoxW*videoBoxH*4)
	for turns := range 4 {
		b.Run(fmt.Sprint(turns), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				uprightFrame(decodedPicture{pix: box, stride: videoBoxW * 4, w: videoBoxW, h: videoBoxH, orientation: turns})
			}
		})
	}
}
