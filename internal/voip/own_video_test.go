package voip

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/misc"
)

// wantOwn checks the picture of our own camera: the value of its one pixel, or
// -1 for none.
func wantOwn(t *testing.T, m *Manager, want int) uint64 {
	t.Helper()
	f, seq := m.OwnFrame()
	switch {
	case want < 0 && (seq != 0 || f.Data != nil || f.Width != 0):
		t.Fatalf("picture %d (%v) of our camera, want none", seq, f)
	case want >= 0 && (seq == 0 || len(f.Data) != 4 || int(f.Data[0]) != want):
		t.Fatalf("picture %d (%v) of our camera, want %d", seq, f, want)
	}
	return seq
}

// ownTestDecoder waits for the i-th decoder.
func ownTestDecoder(t *testing.T, d *groupTestDecoders, i int) *fakeVideoDecoder {
	t.Helper()
	voipTestWait(t, "a decoder", func() bool { n, _ := d.counts(); return n > i })
	return d.at(i)
}

func TestOwnFrame(t *testing.T) {
	d := groupTestDecoder(t)
	s := voipTestInstall(t)
	m, _ := cameraTestConnected(t, s, true)
	wantOwn(t, m, -1)
	s.camera(t, 0).push(string(keyUnit))
	dec := ownTestDecoder(t, d, 0)
	wantOwn(t, m, -1)
	dec.onPicture(groupTestPicture(7))
	first := wantOwn(t, m, 7)
	dec.onPicture(groupTestPicture(8))
	if second := wantOwn(t, m, 8); second <= first {
		t.Fatalf("number %d after %d", second, first)
	}
	if f, seq := m.Frame(); seq != 0 || f.Data != nil {
		t.Fatal("our picture is shown as theirs")
	}

	// The last picture does not outlive the camera, nor does a late one.
	wantResult(t, "off", setCamera(m, false), nil)
	wantOwn(t, m, -1)
	if _, running := d.counts(); running != 0 {
		t.Fatalf("%d decoders still run", running)
	}
	dec.onPicture(groupTestPicture(9))
	wantOwn(t, m, -1)

	voipTestTheirVideo(m)
	on := setCamera(m, true)
	voipTestWait(t, "camera open", func() bool { n, _ := s.opens(); return n == 2 })
	s.camera(t, 1).push(string(keyUnit))
	wantResult(t, "on", on, nil)
	wantOwn(t, m, -1)
	ownTestDecoder(t, d, 1).onPicture(groupTestPicture(3))
	if again := wantOwn(t, m, 3); again <= first {
		t.Fatalf("number %d after %d", again, first)
	}
}

// What the first camera showed is gone as soon as another one is chosen.
func TestOwnFrameOtherCamera(t *testing.T) {
	d := groupTestDecoder(t)
	s := voipTestInstall(t)
	m, _ := cameraTestConnected(t, s, true)
	s.camera(t, 0).push(string(keyUnit))
	old := ownTestDecoder(t, d, 0)
	old.onPicture(groupTestPicture(1))
	wantOwn(t, m, 1)
	m.SetCameraDevice("two")
	wantOwn(t, m, -1)
	old.onPicture(groupTestPicture(2))
	wantOwn(t, m, -1)
	voipTestWait(t, "the other camera", func() bool { n, _ := s.opens(); return n == 2 })
	s.camera(t, 1).push(string(keyUnit))
	ownTestDecoder(t, d, 1).onPicture(groupTestPicture(4))
	wantOwn(t, m, 4)
}

// The call ends: nothing is left of our picture for the next one.
func TestOwnFrameCallEnds(t *testing.T) {
	d := groupTestDecoder(t)
	s := voipTestInstall(t)
	m, call := cameraTestConnected(t, s, true)
	s.camera(t, 0).push(string(keyUnit))
	dec := ownTestDecoder(t, d, 0)
	dec.onPicture(groupTestPicture(1))
	wantOwn(t, m, 1)
	m.endCall(call)
	wantOwn(t, m, -1)
	voipTestWait(t, "the decoder to stop", func() bool { _, running := d.counts(); return running == 0 })
	dec.onPicture(groupTestPicture(2))
	wantOwn(t, m, -1)
	wantOwn(t, nil, -1)
}

// Our shared screen is no picture of us, and showing it in itself would go on
// for ever.
func TestOwnFrameNotOfScreen(t *testing.T) {
	d := groupTestDecoder(t)
	s := screenTestInstall(t)
	m, _ := cameraTestConnected(t, s.voipTestSeams, true)
	s.camera(t, 0).push(string(keyUnit))
	ownTestDecoder(t, d, 0).onPicture(groupTestPicture(1))
	wantOwn(t, m, 1)
	shared := setScreen(m, true)
	voipTestWait(t, "the screen", func() bool { n, _ := s.opens(); return n == 2 })
	s.camera(t, 1).push(string(keyUnit))
	wantResult(t, "share", shared, nil)
	s.camera(t, 1).push(string(keyUnit))
	wantOwn(t, m, -1)
	if n, running := d.counts(); n != 1 || running != 0 {
		t.Fatalf("%d decoders, %d running", n, running)
	}
	wantResult(t, "stop", setScreen(m, false), nil)
	voipTestWait(t, "the camera again", func() bool { n, _ := s.opens(); return n == 3 })
	s.camera(t, 2).push(string(keyUnit))
	ownTestDecoder(t, d, 1).onPicture(groupTestPicture(5))
	wantOwn(t, m, 5)
}

// Without a decoder we do not see ourselves, but the others still do, and
// neither camera counts as broken.
func TestOwnFrameNoDecoder(t *testing.T) {
	d := groupTestDecoder(t)
	d.err = errors.New("no ffmpeg")
	s := voipTestInstall(t)
	m, _ := cameraTestConnected(t, s, true)
	s.camera(t, 0).push(string(keyUnit))
	s.camera(t, 0).push("next")
	voipTestWait(t, "all sent", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.sent) == 3
	})
	voipTestWait(t, "a try to decode", func() bool {
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.errs > 0
	})
	wantOwn(t, m, -1)
	wantCamera(t, m, true, false)
	if m.Info().VideoError {
		t.Fatal("their video counts as broken")
	}
}

// A picture that nothing new follows, as the decoder died or the camera got
// stuck, must not stand there like a live one.
func TestOwnFrameStandsStill(t *testing.T) {
	old := ownQuiet
	t.Cleanup(func() { ownQuiet = old })
	ownQuiet = 50 * time.Millisecond
	d := groupTestDecoder(t)
	s := voipTestInstall(t)
	m, _ := cameraTestConnected(t, s, true)
	s.camera(t, 0).push(string(keyUnit))
	dec := ownTestDecoder(t, d, 0)
	dec.onPicture(groupTestPicture(1))
	voipTestWait(t, "the picture to go", func() bool { _, seq := m.OwnFrame(); return seq == 0 })
	wantOwn(t, m, -1)
	wantCamera(t, m, true, false) // it still films for the others
	ownQuiet = time.Minute
	dec.onPicture(groupTestPicture(2))
	wantOwn(t, m, 2)
}

// From a camera (a synthetic one) to pixels, all with the real FFmpeg.
func TestOwnFrameReal(t *testing.T) {
	encoder, err := misc.H264Encoder(t.Context())
	if err != nil {
		t.Skipf("no H.264 encoder: %v", err)
	}
	s := voipTestInstall(t)
	openCameraFn = func(ctx context.Context, _ string) (cameraCapture, error) {
		return startCapture(ctx, []string{"-re", "-f", "lavfi", "-i", "color=c=red:size=640x480:rate=30"}, encoder)
	}
	m, call := cameraTestCall(t, s, "incoming", true)
	if err := m.Answer(""); err != nil {
		t.Fatal(err)
	}
	m.mediaFlows(call)
	var f VideoFrame
	voipTestWait(t, "our picture", func() bool {
		var seq uint64
		f, seq = m.OwnFrame()
		return seq > 2
	})
	if f.Width != cameraWidth || f.Height != cameraHeight || len(f.Data) != f.Width*f.Height*4 {
		t.Fatalf("%dx%d, %d bytes", f.Width, f.Height, len(f.Data))
	}
	mid := (f.Height/2*f.Width + f.Width/2) * 4
	if p := f.Data[mid : mid+4]; p[0] < 200 || p[1] > 40 || p[2] > 40 || p[3] != 255 {
		t.Fatalf("the middle is %v, want red", p)
	}
	began := time.Now()
	wantResult(t, "off", setCamera(m, false), nil)
	if d := time.Since(began); d > 2*time.Second {
		t.Fatalf("off took %v", d)
	}
	wantOwn(t, m, -1)
}
