package voip

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
)

func annexBNAUL(nalType byte, payload ...byte) []byte {
	out := []byte{0, 0, 0, 1, nalType}
	return append(out, payload...)
}

func TestAnnexBReaderSplitsAccessUnits(t *testing.T) {
	frame1 := append(annexBNAUL(0x09, 0x10), annexBNAUL(0x67, 0x64, 0x00)...)
	frame1 = append(frame1, annexBNAUL(0x68, 0xee)...)
	frame1 = append(frame1, annexBNAUL(0x65, 1, 2, 3)...)
	frame2 := append(annexBNAUL(0x09, 0x10), annexBNAUL(0x41, 4, 5)...)
	frame3 := append(annexBNAUL(0x09, 0x10), annexBNAUL(0x41, 6)...)
	stream := append(append(append([]byte(nil), frame1...), frame2...), frame3...)

	// One-byte reads catch start codes split across Fill boundaries.
	p := &annexBReader{r: iotest.OneByteReader(bytes.NewReader(stream))}
	var got [][]byte
	for {
		au, err := p.nextAU()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, au)
	}
	if len(got) != 3 {
		t.Fatalf("access units %d, want 3", len(got))
	}
	// Every AU must carry its AUD, SPS/PPS (when present) and slice NAL.
	for i, want := range [][][]byte{
		{annexBNAUL(0x09, 0x10), annexBNAUL(0x67, 0x64, 0x00), annexBNAUL(0x68, 0xee), annexBNAUL(0x65, 1, 2, 3)},
		{annexBNAUL(0x09, 0x10), annexBNAUL(0x41, 4, 5)},
		{annexBNAUL(0x09, 0x10), annexBNAUL(0x41, 6)},
	} {
		for _, nal := range want {
			if !bytes.Contains(got[i], nal) {
				t.Fatalf("AU %d missing NAL %x: %x", i, nal, got[i])
			}
		}
	}
	if bytes.Contains(got[0], []byte{0x41}) || bytes.Contains(got[1], []byte{0x65}) {
		t.Fatalf("access units mixed frames: %x / %x", got[0], got[1])
	}
}

func TestAnnexBReaderThreeByteStartCodes(t *testing.T) {
	stream := []byte{
		0, 0, 1, 0x09, 0x10,
		0, 0, 1, 0x67, 0x42,
		0, 0, 1, 0x65, 0xaa,
		0, 0, 1, 0x09, 0x10,
		0, 0, 1, 0x41, 0xbb,
	}
	p := &annexBReader{r: bytes.NewReader(stream)}
	au1, err := p.nextAU()
	if err != nil {
		t.Fatal(err)
	}
	au2, err := p.nextAU()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(au1, []byte{0x65, 0xaa}) || bytes.Contains(au1, []byte{0x41, 0xbb}) {
		t.Fatalf("AU1 = %x", au1)
	}
	if !bytes.Contains(au2, []byte{0x41, 0xbb}) {
		t.Fatalf("AU2 = %x", au2)
	}
}

func TestFFmpegCameraCapture(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg unavailable")
	}
	if dev := linuxCameraDevice(); dev != "" {
		if _, err := os.Stat(dev); err != nil {
			t.Skipf("camera device %s unavailable", dev)
		}
	}
	cam, err := openCamera()
	if err != nil {
		t.Skipf("camera unavailable: %v", err)
	}
	defer cam.Close()
	select {
	case au, ok := <-cam.Frames():
		if !ok {
			t.Skipf("camera ended immediately: %v", cam.Err())
		}
		if !bytes.Contains(au, []byte{0, 0, 0, 1, 0x67}) && !bytes.Contains(au, []byte{0, 0, 1, 0x67}) {
			t.Fatalf("first access unit has no SPS: %x", au[:min(len(au), 32)])
		}
	case <-time.After(8 * time.Second):
		t.Fatal("camera produced no H.264 access unit")
	}
}

func TestCameraFFmpegArgs(t *testing.T) {
	args, err := cameraFFmpegArgs()
	if err != nil {
		t.Skipf("camera input unsupported on this OS: %v", err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"libx264", "-tune zerolatency", "aud=1", "repeat-headers=1", "bframes=0", "-f h264 pipe:1"} {
		if !strings.Contains(joined, want) {
			t.Errorf("camera args missing %q: %v", want, args)
		}
	}
}

func TestManagerLocalVideoSendsFramesAndStopsOnEnd(t *testing.T) {
	s := voipTestInstall(t)
	m, call, _ := voipTestRinging(t)
	s.sending = true
	m.mu.Lock()
	m.media = call
	m.mu.Unlock()

	m.startLocalVideo(call, false)
	voipTestWait(t, "camera opened", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.cameras) == 1
	})
	s.mu.Lock()
	cam := s.cameras[0]
	s.mu.Unlock()
	cam.push([]byte("frame-1"))
	cam.push([]byte("frame-2"))
	voipTestWait(t, "frames sent", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.sent) == 2
	})
	s.mu.Lock()
	got := [][]byte{s.sent[0], s.sent[1]}
	dur := s.sentDur[0]
	s.mu.Unlock()
	if string(got[0]) != "frame-1" || string(got[1]) != "frame-2" {
		t.Fatalf("sent %q %q", got[0], got[1])
	}
	if dur != cameraFrameDur {
		t.Fatalf("frame duration %v, want %v", dur, cameraFrameDur)
	}
	// A second start while active must not open another camera.
	m.startLocalVideo(call, false)
	s.mu.Lock()
	if len(s.cameras) != 1 {
		t.Fatalf("cameras %d after duplicate start", len(s.cameras))
	}
	s.mu.Unlock()
	m.endCall(call)
	if !cam.isClosed() {
		t.Fatal("camera not closed when call ended")
	}
}

func TestCameraFailureClearsSessionAndAllowsRestart(t *testing.T) {
	s := voipTestInstall(t)
	m, call, _ := voipTestRinging(t)
	s.sending = true
	m.mu.Lock()
	m.media = call
	m.mu.Unlock()
	m.startLocalVideo(call, false)
	voipTestWait(t, "camera opened", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.cameras) == 1
	})
	s.mu.Lock()
	cam := s.cameras[0]
	s.mu.Unlock()
	cam.fail(errors.New("camera unplugged"))
	voipTestWait(t, "dead camera detached", func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.camera == nil
	})
	if !cam.isClosed() {
		t.Fatal("dead camera capture not closed")
	}
	// A dead session must not permanently block starting the camera again.
	m.startLocalVideo(call, false)
	voipTestWait(t, "camera restarted", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.cameras) == 2
	})
	m.mu.Lock()
	second := m.camera
	m.mu.Unlock()
	if second == nil {
		t.Fatal("restarted camera session not installed")
	}
	m.endCall(call)
}

func TestLocalVideoNeedsStartedMediaAndSendingFlag(t *testing.T) {
	s := voipTestInstall(t)
	m, call, _ := voipTestRinging(t)
	// Ringing: no media yet.
	m.startLocalVideo(call, false)
	// Answered voice call: not sending video.
	m.mu.Lock()
	m.media = call
	m.mu.Unlock()
	m.startLocalVideo(call, false)
	s.mu.Lock()
	count := len(s.cameras)
	s.mu.Unlock()
	if count != 0 {
		t.Fatalf("camera opened unexpectedly: %d", count)
	}
}

func TestLocalVideoUpgradeEnablesAndCancelsCamera(t *testing.T) {
	s := voipTestInstall(t)
	m, call, _ := voipTestRinging(t)
	m.mu.Lock()
	m.media = call
	m.video = true
	m.mu.Unlock()

	m.startLocalVideo(call, true)
	voipTestWait(t, "camera opened for upgrade", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.cameras) == 1 && s.enables == 1
	})
	s.mu.Lock()
	cam := s.cameras[0]
	sending := s.sending
	s.mu.Unlock()
	if !sending {
		t.Fatal("SetVideoEnabled(true) not called for upgrade")
	}
	// Cancelling the upgrade stops the camera and turns local video off.
	m.stopLocalVideo(call, true)
	s.mu.Lock()
	disables := s.disables
	s.mu.Unlock()
	if !cam.isClosed() {
		t.Fatal("camera kept running after upgrade cancel")
	}
	if disables != 1 {
		t.Fatalf("disables %d, want 1", disables)
	}
}

func TestLocalVideoUpgradeSkipsEnableWithoutCamera(t *testing.T) {
	s := voipTestInstall(t)
	s.cameraErr = errors.New("no camera")
	m, call, _ := voipTestRinging(t)
	m.mu.Lock()
	m.media = call
	m.video = true
	m.mu.Unlock()

	m.startLocalVideo(call, true)
	s.mu.Lock()
	enables, cameras := s.enables, len(s.cameras)
	s.mu.Unlock()
	if enables != 0 || cameras != 0 {
		t.Fatalf("without camera: enables %d cameras %d", enables, cameras)
	}
	// The call remains receive-only.
	m.mu.Lock()
	cam := m.camera
	m.mu.Unlock()
	if cam != nil {
		t.Fatal("camera session installed without camera")
	}
}

func TestLocalVideoStartsWhenMediaReadyBeforeAnswer(t *testing.T) {
	s := voipTestInstall(t)
	m, call, _ := voipTestRinging(t)
	s.sending = true
	m.mu.Lock()
	m.mediaReady = true
	m.mu.Unlock()
	// Media became ready while the call was still ringing; answered now.
	m.startAudio(call, false)
	voipTestWait(t, "camera opened after answer", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.cameras) == 1
	})
	m.endCall(call)
}

func TestLocalVideoRealCameraSendsAccessUnits(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("real camera test is Linux-only")
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg unavailable")
	}
	if _, err := os.Stat(linuxCameraDevice()); err != nil {
		t.Skip("camera device unavailable")
	}
	pOpen, pSend, pSending := openCameraFn, sendVideoFn, callSendingFn
	t.Cleanup(func() { openCameraFn, sendVideoFn, callSendingFn = pOpen, pSend, pSending })
	sent := make(chan []byte, 1)
	openCameraFn = openCamera
	callSendingFn = func(*meowcaller.Call) bool { return true }
	sendVideoFn = func(_ *meowcaller.Call, au []byte, _ time.Duration) error {
		select {
		case sent <- au:
		default:
		}
		return nil
	}
	m, call, _ := voipTestRinging(t)
	m.mu.Lock()
	m.media = call
	m.mu.Unlock()
	m.startLocalVideo(call, false)
	defer m.endCall(call)
	select {
	case au := <-sent:
		if !bytes.Contains(au, []byte{0, 0, 0, 1, 0x65}) && !bytes.Contains(au, []byte{0, 0, 0, 1, 0x41}) {
			t.Fatalf("sent access unit has no slice: %x", au[:min(len(au), 32)])
		}
	case <-time.After(8 * time.Second):
		t.Skip("camera sent no encoded access unit in time")
	}
}

func TestLocalVideoStopsWhenEnabledCallEnds(t *testing.T) {
	s := voipTestInstall(t)
	m, call, _ := voipTestRinging(t)
	s.sending = true
	m.mu.Lock()
	m.media = call
	m.mu.Unlock()
	m.startLocalVideo(call, false)
	voipTestWait(t, "camera opened", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.cameras) == 1
	})
	s.mu.Lock()
	cam := s.cameras[0]
	s.mu.Unlock()
	m.endCall(call)
	if !cam.isClosed() {
		t.Fatal("camera still open after end")
	}
	// A stale upgrade callback from the ended call must not reopen a camera.
	s.mu.Lock()
	s.sending = false
	s.mu.Unlock()
	m.startLocalVideo(call, true)
	s.mu.Lock()
	count := len(s.cameras)
	s.mu.Unlock()
	if count != 1 {
		t.Fatalf("camera reopened after end: %d", count)
	}
}
