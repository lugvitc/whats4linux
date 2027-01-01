package voip

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
	"github.com/purpshell/meowcaller/signaling"
	"go.mau.fi/whatsmeow/types"
)

// groupTestDecoders records the decoders the people's pictures go to.
type groupTestDecoders struct {
	mu   sync.Mutex
	list []*fakeVideoDecoder
	err  error
	errs int // how often err was returned
}

func (d *groupTestDecoders) at(i int) *fakeVideoDecoder {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.list[i]
}

func (d *groupTestDecoders) counts() (started, running int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, x := range d.list {
		x.mu.Lock()
		if !x.closed {
			running++
		}
		x.mu.Unlock()
	}
	return len(d.list), running
}

func groupTestDecoder(t *testing.T) *groupTestDecoders {
	d := &groupTestDecoders{}
	prev := newVideoDecoderFn
	t.Cleanup(func() { newVideoDecoderFn = prev })
	newVideoDecoderFn = func(f func(decodedPicture)) (videoDecoder, error) {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.err != nil {
			d.errs++
			return nil, d.err
		}
		x := &fakeVideoDecoder{onPicture: f}
		d.list = append(d.list, x)
		return x, nil
	}
	return d
}

func groupTestUnit(jid string, au []byte) meowcaller.ParticipantVideoFrame {
	j, _ := types.ParseJID(jid)
	dev := j
	dev.Device = 3
	return meowcaller.ParticipantVideoFrame{Sender: j, Device: dev, Orientation: -1, AccessUnit: au}
}

func groupTestPicture(v byte) decodedPicture {
	return decodedPicture{pix: []byte{v, v, v, 255}, stride: 4, w: 1, h: 1}
}

func groupTestVideoCall(t *testing.T, who ...string) (*groupTestSeams, *Manager, *meowcaller.Call) {
	t.Helper()
	s := groupTestInstall(t)
	s.video = true
	m := groupTestManager()
	return s, m, s.ring(t, m, who...)
}

func groupTestCameras(m *Manager) []string {
	var out []string
	for _, p := range m.Info().Group.People {
		if p.Video {
			out = append(out, p.JID)
		}
	}
	return out
}

// Everybody has a picture of their own: one decoder cannot take two streams.
func TestGroupPictures(t *testing.T) {
	d := groupTestDecoder(t)
	_, m, call := groupTestVideoCall(t, groupTestAna, "connected", groupTestBen, "connected", groupTestCem, "receipt")
	if i := m.Info(); !i.Video || i.VideoActive {
		t.Fatalf("%+v", i)
	}
	m.onPersonVideo(call, groupTestUnit(groupTestAna, keyUnit))
	m.onPersonVideo(call, groupTestUnit(groupTestBen, keyUnit))
	m.onPersonVideo(call, groupTestUnit(groupTestAna, deltaUnit))
	if n, _ := d.counts(); n != 2 {
		t.Fatalf("%d decoders", n)
	}
	if got := groupTestCameras(m); !slices.Equal(got, []string{groupTestAna, groupTestBen}) || !m.Info().VideoActive {
		t.Fatalf("cameras on: %v", got)
	}
	if _, seq := m.PersonFrame(groupTestAna); seq != 0 {
		t.Fatal("a picture before one was decoded")
	}
	d.at(0).onPicture(groupTestPicture(1))
	d.at(1).onPicture(groupTestPicture(2))
	fa, sa := m.PersonFrame(groupTestAna)
	fb, sb := m.PersonFrame(groupTestBen)
	if sa == 0 || sb == 0 || sa == sb || fa.Data[0] != 1 || fb.Data[0] != 2 {
		t.Fatalf("%v %d, %v %d", fa, sa, fb, sb)
	}
	d.at(0).onPicture(groupTestPicture(3))
	if f, s := m.PersonFrame(groupTestAna); s <= sa || f.Data[0] != 3 {
		t.Fatalf("%v %d", f, s)
	}
	if _, seq := m.PersonFrame(groupTestCem); seq != 0 {
		t.Fatal("a picture of somebody without a camera")
	}
	// The picture of the whole call stays empty: it would show them in turn.
	if _, seq := m.Frame(); seq != 0 {
		t.Fatal("a mixed picture")
	}
	m.endCall(call)
	if _, running := d.counts(); running != 0 {
		t.Fatalf("%d decoders left running", running)
	}
	if _, seq := m.PersonFrame(groupTestAna); seq != 0 {
		t.Fatal("a picture of an ended call")
	}
	var none *Manager
	if _, seq := none.PersonFrame(groupTestAna); seq != 0 {
		t.Fatal("a picture without a manager")
	}
	// Late pictures of the ended call start nothing.
	m.onPersonVideo(call, groupTestUnit(groupTestAna, keyUnit))
	if n, _ := d.counts(); n != 2 {
		t.Fatal("a decoder for an ended call")
	}
}

// The turn of each person's phone counts for that person only, and an unknown
// one for nothing.
func TestGroupPictureOrientation(t *testing.T) {
	d := groupTestDecoder(t)
	_, m, call := groupTestVideoCall(t, groupTestAna, "connected", groupTestBen, "connected")
	turned := groupTestUnit(groupTestAna, keyUnit)
	turned.Orientation = 1
	m.onPersonVideo(call, turned)
	m.onPersonVideo(call, groupTestUnit(groupTestBen, keyUnit))
	if a, b := d.at(0).orientations, d.at(1).orientations; !slices.Equal(a, []int{displayRotation(1)}) || !slices.Equal(b, []int{0}) {
		t.Fatalf("%v %v", a, b)
	}
}

// The server does not say who turned their camera off: their pictures stop.
func TestGroupPictureEndsWithTheCamera(t *testing.T) {
	d := groupTestDecoder(t)
	_, m, call := groupTestVideoCall(t, groupTestAna, "connected", groupTestBen, "connected")
	personQuiet = 80 * time.Millisecond
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	m.onPersonVideo(call, groupTestUnit(groupTestBen, keyUnit))
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			case <-time.After(5 * time.Millisecond):
				m.onPersonVideo(call, groupTestUnit(groupTestAna, keyUnit))
			}
		}
	}()
	voipTestWait(t, "only Ana's camera", func() bool { return slices.Equal(groupTestCameras(m), []string{groupTestAna}) })
	if _, running := d.counts(); running != 1 {
		t.Fatalf("%d decoders run", running)
	}
	close(stop)
	wg.Wait()
	voipTestWait(t, "no camera", func() bool { return len(groupTestCameras(m)) == 0 && !m.Info().VideoActive })
	// It can come back.
	m.onPersonVideo(call, groupTestUnit(groupTestBen, keyUnit))
	if got := groupTestCameras(m); !slices.Equal(got, []string{groupTestBen}) {
		t.Fatalf("%v", got)
	}
}

func TestGroupPictureEndsWithThePerson(t *testing.T) {
	d := groupTestDecoder(t)
	_, m, call := groupTestVideoCall(t, groupTestAna, "connected", groupTestBen, "connected")
	m.onPersonVideo(call, groupTestUnit(groupTestAna, keyUnit))
	m.onPersonVideo(call, groupTestUnit(groupTestBen, keyUnit))
	m.onGroupState(call, groupTestState(2, groupTestAna, "terminated", groupTestBen, "connected"))
	if _, running := d.counts(); running != 1 {
		t.Fatalf("%d decoders run", running)
	}
	if got := groupTestCameras(m); !slices.Equal(got, []string{groupTestBen}) {
		t.Fatalf("%v", got)
	}
	m.onGroupState(call, groupTestState(3, groupTestCem, "connected"))
	if _, running := d.counts(); running != 0 {
		t.Fatalf("%d decoders run", running)
	}
}

// Every decoder is a process: only so many run at once, however many cameras
// are on. When one goes off, the next person gets its place.
func TestGroupPicturesAreLimited(t *testing.T) {
	d := groupTestDecoder(t)
	var who []string
	var all []string
	for i := range groupPictures + 2 {
		j := types.NewJID("20000000000000"+string(rune('0'+i)), types.HiddenUserServer).String()
		all = append(all, j)
		who = append(who, j, "connected")
	}
	_, m, call := groupTestVideoCall(t, who...)
	for _, j := range all {
		m.onPersonVideo(call, groupTestUnit(j, keyUnit))
	}
	if n, _ := d.counts(); n != groupPictures {
		t.Fatalf("%d decoders", n)
	}
	// All cameras are reported, though.
	if got := groupTestCameras(m); len(got) != len(all) {
		t.Fatalf("%d cameras on, want %d", len(got), len(all))
	}
	who[1] = "terminated"
	m.onGroupState(call, groupTestState(2, who...))
	m.onPersonVideo(call, groupTestUnit(all[len(all)-1], keyUnit))
	if n, running := d.counts(); n != groupPictures+1 || running != groupPictures {
		t.Fatalf("%d started, %d run", n, running)
	}
}

// One person whose pictures cannot be shown says nothing about the others.
func TestGroupPictureTrouble(t *testing.T) {
	d := groupTestDecoder(t)
	d.err = errors.New("no ffmpeg")
	_, m, call := groupTestVideoCall(t, groupTestAna, "connected", groupTestBen, "connected")
	m.onPersonVideo(call, groupTestUnit(groupTestAna, keyUnit))
	voipTestWait(t, "the trouble", func() bool { return m.Info().Group.People[0].VideoError })
	d.mu.Lock()
	d.err = nil
	d.mu.Unlock()
	m.onPersonVideo(call, groupTestUnit(groupTestBen, keyUnit))
	if p := m.Info().Group.People; p[1].VideoError || !p[1].Video || m.Info().VideoError {
		t.Fatalf("%+v", p)
	}
	// It works again after a while.
	m.mu.Lock()
	rx := m.group.video[groupTestAna].rx
	m.mu.Unlock()
	rx.mu.Lock()
	rx.retryAt = time.Time{}
	rx.mu.Unlock()
	m.onPersonVideo(call, groupTestUnit(groupTestAna, keyUnit))
	d.at(1).onPicture(groupTestPicture(1))
	voipTestWait(t, "the picture", func() bool { return !m.Info().Group.People[0].VideoError })
}

// Pictures in a voice call make it a video call, also in the history; our own
// camera stays off.
func TestGroupVoiceCallGetsVideo(t *testing.T) {
	groupTestDecoder(t)
	s := groupTestInstall(t)
	m := groupTestManager()
	h := &groupHistoryStub{}
	m.SetHistory(h)
	call := s.ring(t, m, groupTestAna, "connected")
	if m.Info().Video {
		t.Fatal("a video call")
	}
	m.onPersonVideo(call, groupTestUnit(groupTestAna, keyUnit))
	m.onPersonVideo(call, groupTestUnit(groupTestAna, deltaUnit))
	if i := m.Info(); !i.Video || i.CameraOn {
		t.Fatalf("%+v", i)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !slices.Equal(h.videos, []bool{true}) {
		t.Fatalf("history %v", h.videos)
	}
	if n, _ := s.opens(); n != 0 {
		t.Fatal("our camera opened")
	}
}

// Pictures of a call between two take the old way; what the server says about
// "the" video of a group call says nothing about anybody in it.
func TestVideoStatesOfOneAndMany(t *testing.T) {
	d := groupTestDecoder(t)
	s := groupTestInstall(t)
	m := groupTestManager()
	one := &meowcaller.Call{}
	m.onIncoming(one)
	m.onPersonVideo(one, groupTestUnit(groupTestAna, keyUnit))
	if n, _ := d.counts(); n != 0 {
		t.Fatal("a second decoder for a call between two")
	}
	if _, seq := m.PersonFrame(groupTestAna); seq != 0 {
		t.Fatal("a picture")
	}
	m.endCall(one)

	s.video = true
	call := s.ring(t, m, groupTestAna, "connected", groupTestBen, "connected")
	m.onPersonVideo(call, groupTestUnit(groupTestAna, keyUnit))
	m.onVideoState(call, meowcaller.VideoState{Active: false})
	if got := groupTestCameras(m); !slices.Equal(got, []string{groupTestAna}) || !m.Info().Video || !m.Info().VideoActive {
		t.Fatalf("%v %+v", got, m.Info())
	}
}

// A phone number in the pictures finds the person listed by their other ID.
func TestGroupPictureFindsThePerson(t *testing.T) {
	groupTestDecoder(t)
	_, m, call := groupTestVideoCall(t, groupTestAna, "connected")
	st := groupTestState(2, groupTestAna, "connected")
	st.Participants[0].PN = types.NewJID("15550100", types.DefaultUserServer)
	m.onGroupState(call, st)
	m.onPersonVideo(call, groupTestUnit("15550100@s.whatsapp.net", keyUnit))
	if got := groupTestCameras(m); !slices.Equal(got, []string{groupTestAna}) {
		t.Fatalf("%v", got)
	}
}

// A camera without a decoder that goes off is forgotten too, also when its
// owner is not in the server's list (yet).
func TestGroupCameraWithoutAPlaceGoesOff(t *testing.T) {
	groupTestDecoder(t)
	_, m, call := groupTestVideoCall(t, groupTestAna, "connected")
	personQuiet = 60 * time.Millisecond
	m.mu.Lock()
	for i := range groupPictures { // all places taken
		id := types.NewJID("30000000000000"+string(rune('0'+i)), types.HiddenUserServer).String()
		m.group.video[id] = &personVideo{rx: newVideoReceiver(func(VideoFrame) {}, func() {}), last: time.Now().Add(time.Hour)}
	}
	m.mu.Unlock()
	m.onPersonVideo(call, groupTestUnit(groupTestAna, keyUnit))
	if got := groupTestCameras(m); !slices.Equal(got, []string{groupTestAna}) {
		t.Fatalf("%v", got)
	}
	voipTestWait(t, "the camera to go off", func() bool { return len(groupTestCameras(m)) == 0 })
	m.onPersonVideo(call, groupTestUnit(groupTestBen, keyUnit)) // not in the list
	m.mu.Lock()
	_, on := m.group.more[groupTestBen]
	m.mu.Unlock()
	if !on {
		t.Fatal("not noticed")
	}
}

// The clocks of an ended call do nothing, even when they were about to ring.
func TestEndedGroupCallIsQuiet(t *testing.T) {
	groupTestDecoder(t)
	s, m, call := groupTestVideoCall(t, groupTestAna, "receipt")
	personQuiet, groupAloneAfter = 30*time.Millisecond, 10*time.Millisecond
	if err := m.Answer(""); err != nil {
		t.Fatal(err)
	}
	m.onPersonVideo(call, groupTestUnit(groupTestAna, keyUnit))
	m.mu.Lock() // both ring while the call ends
	time.Sleep(3 * groupAloneAfter)
	old := m.clearLocked()
	m.mu.Unlock()
	old.close()
	time.Sleep(5 * groupAloneAfter)
	if s.hangups() != 0 {
		t.Fatal("hung up an ended call")
	}
	if m.Info().Group != nil {
		t.Fatal("still a group call")
	}
}

// Whose pictures are decoded is known to the listener: it cannot show others.
// Somebody whose pictures cannot be decoded gives way, once, to who had no
// place yet.
func TestGroupPicturesGoToWhoCanBeShown(t *testing.T) {
	d := groupTestDecoder(t)
	var who, all []string
	for i := range groupPictures + 2 {
		j := types.NewJID(fmt.Sprintf("20000000000000%d", i), types.HiddenUserServer).String()
		all, who = append(all, j), append(who, j, "connected")
	}
	_, m, call := groupTestVideoCall(t, who...)
	person := func(i int) Person { return m.Info().Group.People[i] }
	waits := func() (out []int) {
		for i, p := range m.Info().Group.People {
			if p.VideoWaits {
				out = append(out, i)
			}
		}
		return out
	}
	for _, j := range all[:groupPictures-1] {
		m.onPersonVideo(call, groupTestUnit(j, keyUnit))
	}
	d.mu.Lock()
	d.err = errors.New("cannot be decoded")
	d.mu.Unlock()
	broken, next, last := groupPictures-1, groupPictures, groupPictures+1
	m.onPersonVideo(call, groupTestUnit(all[broken], keyUnit))
	voipTestWait(t, "the trouble", func() bool { return person(broken).VideoError })
	if got := waits(); got != nil {
		t.Fatalf("waiting: %v", got)
	}

	// The next one fails too; the first does not push them out again.
	m.onPersonVideo(call, groupTestUnit(all[next], keyUnit))
	voipTestWait(t, "the next trouble", func() bool { return person(next).VideoError })
	m.onPersonVideo(call, groupTestUnit(all[broken], keyUnit))
	if got := waits(); !slices.Equal(got, []int{broken}) || !person(broken).VideoError || !person(broken).Video {
		t.Fatalf("waiting: %v, %+v", got, person(broken))
	}

	d.mu.Lock()
	d.err = nil
	d.mu.Unlock()
	m.onPersonVideo(call, groupTestUnit(all[last], keyUnit))
	if got := waits(); !slices.Equal(got, []int{broken, next}) || person(last).VideoError || !person(last).Video {
		t.Fatalf("waiting: %v, %+v", got, person(last))
	}
	if _, running := d.counts(); running != groupPictures {
		t.Fatalf("%d decoders run", running)
	}
	// With a place free they are tried again.
	who[1] = "terminated"
	m.onGroupState(call, groupTestState(2, who...))
	m.onPersonVideo(call, groupTestUnit(all[broken], keyUnit))
	if got := waits(); !slices.Equal(got, []int{next}) || person(broken).VideoError {
		t.Fatalf("waiting: %v, %+v", got, person(broken))
	}
}

// The library announces our video on every acceptance of a request, also on one
// that nobody made. Then the others are told that our camera is off.
func TestGroupIsToldThatOurCameraIsOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := groupTestInstall(t)
		m := groupTestManager()
		believe := func() { // the library: that our camera is on
			synctest.Wait() // or a check still on its way corrects it
			s.voipTestSeams.mu.Lock()
			s.sending = true
			s.voipTestSeams.mu.Unlock()
		}
		told := func(want int, after string) {
			t.Helper()
			synctest.Wait()
			if got := s.told(); len(got) != want {
				t.Fatalf("after %s: told %v, want %d", after, got, want)
			}
		}
		call := s.ring(t, m, groupTestAna, "connected")
		if err := m.Answer(""); err != nil {
			t.Fatal(err)
		}
		believe()
		m.mediaFlows(call) // corrects it as well
		told(1, "the first sound")
		believe()
		m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateDisabled})
		told(1, "a state that announces nothing")
		m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateUpgradeAccept})
		told(2, "the acceptance")
		if m.Info().CameraOn {
			t.Fatal("the camera went on")
		}
	})
}
