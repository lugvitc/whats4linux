package voip

import (
	"fmt"
	"log"
	"sync/atomic"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
)

// A headset that is unplugged during a call takes its microphone and its
// speaker away. The audio library keeps a device that was chosen by its ID where
// it is, and most sound servers do not even report that it is gone: the
// callbacks just stop. So the devices of a call are looked at all the time, and
// replaced when they are silent for too long.
const (
	deviceLook = 250 * time.Millisecond

	// How many looks in a row a device may be without a callback. The largest
	// buffers that were seen are 170 ms long.
	quietMax    = 6  // 1.5 s
	quietSoon   = 2  // it said that it stopped, or its other half is gone
	quietStart  = 16 // it did not run yet; Bluetooth takes a while
	retryAfter  = 20 // no device works: try again every 5 s
	provenAfter = 40 // a device that ran for 10 s may be opened again when it dies
)

// deviceReleaseMax: some drivers hang when a device that is gone is closed.
const deviceReleaseMax = 2 * time.Second

// heartbeat counts the callbacks of a device.
type heartbeat struct {
	beats   atomic.Uint64
	stopped atomic.Bool
}

func (h *heartbeat) beat() {
	h.beats.Add(1)
	if h.stopped.Load() {
		h.stopped.Store(false)
	}
}

// stop is called when the device says that it stopped, by itself or because we
// close it, and on a thread of the device: nothing may be done here.
func (h *heartbeat) stop() { h.stopped.Store(true) }

func (h *heartbeat) pulse() (beats uint64, stopped bool) { return h.beats.Load(), h.stopped.Load() }

// beating is implemented by devices that can be looked at.
type beating interface {
	pulse() (beats uint64, stopped bool)
}

// release closes a device, but does not wait for one that hangs.
func release(closeIt func()) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		closeIt()
	}()
	select {
	case <-done:
	case <-time.After(deviceReleaseMax):
		log.Print("voip: a sound device hangs while it is closed")
	}
}

type deviceVerdict int

const (
	deviceFine    deviceVerdict = iota
	deviceWorks                 // after there was none
	deviceDead                  // it ran, or is not the system's default
	deviceUseless               // the system's default, but it does not run
	deviceRetry                 // there is none, and it is time to look for one
)

// deviceWatch looks at the microphone or at the speaker of a call.
type deviceWatch struct {
	dev   any
	beats uint64
	good  int // looks with new callbacks
	quiet int // looks in a row without
	wait  int // looks without a device
	// stopped: the device said so, and there was no callback since.
	stopped bool
	again   bool // the chosen device was opened again already
}

// ran: the first callbacks can come from the library filling its buffers.
func (w *deviceWatch) ran() bool { return w.good >= 2 }

// falters: it ran, and seems to be about to die.
func (w *deviceWatch) falters() bool {
	return w.ran() && (w.quiet >= quietSoon || w.stopped && w.quiet > 0)
}

// look judges dev, nil if there is none. byDefault says that it is the system's
// default, failed that no device worked lately.
func (w *deviceWatch) look(dev any, byDefault, failed bool) deviceVerdict {
	if dev != w.dev {
		*w = deviceWatch{dev: dev, again: w.again}
	}
	if dev == nil {
		if !failed {
			return deviceFine // it is being opened
		}
		if w.wait++; w.wait < retryAfter {
			return deviceFine
		}
		w.wait, w.again = 0, false
		return deviceRetry
	}
	heart, ok := dev.(beating)
	if !ok {
		return deviceFine
	}
	beats, stopped := heart.pulse()
	w.stopped = stopped
	if beats != w.beats {
		w.beats, w.quiet = beats, 0
		if w.good++; w.good == provenAfter {
			w.again = false
		}
		if failed && w.ran() {
			return deviceWorks
		}
		return deviceFine
	}
	w.quiet++
	limit := quietStart
	if w.ran() {
		limit = quietMax
	}
	if stopped {
		limit = quietSoon
	}
	switch {
	case w.quiet < limit:
		return deviceFine
	case byDefault && !w.ran():
		return deviceUseless
	}
	return deviceDead
}

// next says how to replace the device that was found dead. The one that the
// user chose gets a second chance: a Bluetooth headset is gone for a moment when
// it changes to the mode for calls.
func (w *deviceWatch) next() deviceSwitch {
	if w.again || !w.ran() {
		return switchToDefault
	}
	w.again = true
	return switchRenew
}

// deviceSwitch is why a device is opened.
type deviceSwitch int

const (
	switchChosen    deviceSwitch = iota // the call starts, or the user picked one
	switchRenew                         // instead of a dead one
	switchToDefault                     // the same, but the chosen one is of no use
)

// openDevice opens the device with the given ID, or the system's default when
// that one is not there any more: then lost is true.
func openDevice[D any](open func(string) (D, error), id string, why deviceSwitch) (dev D, lost bool, err error) {
	if id == "" {
		dev, err = open("")
		return dev, false, err
	}
	if why != switchToDefault {
		if dev, err = open(id); err == nil {
			return dev, false, nil
		}
		log.Printf("voip: the chosen device does not open, using the system's default: %v", err)
	}
	dev, defaultErr := open("")
	return dev, defaultErr == nil, defaultErr
}

func (m *Manager) watchDevicesLocked(call *meowcaller.Call) {
	if m.audioOver == nil {
		m.audioOver = make(chan struct{})
		go m.watchDevices(call, m.audioOver)
	}
}

// clearAudioLocked forgets what became of the devices of the call that ends.
func (m *Manager) clearAudioLocked() {
	if m.audioOver != nil {
		close(m.audioOver)
		m.audioOver = nil
	}
	m.echo = nil
	m.speakerFailed, m.inputLost, m.outputLost = false, false, false
}

// watchDevices replaces the devices of call that die, until it is over.
func (m *Manager) watchDevices(call *meowcaller.Call, over <-chan struct{}) {
	tick := time.NewTicker(deviceLook)
	defer tick.Stop()
	var mic, speaker deviceWatch
	for {
		select {
		case <-over:
			return
		case <-tick.C:
			m.lookAtDevices(call, &mic, &speaker)
		}
	}
}

func (m *Manager) lookAtDevices(call *meowcaller.Call, mic, speaker *deviceWatch) {
	m.mu.Lock()
	if m.call != call {
		m.mu.Unlock()
		return
	}
	source, sink := m.mic, m.speaker
	micVerdict := mic.look(source, m.inputID == "" || m.inputLost, m.micFailed)
	speakerVerdict := speaker.look(sink, m.outputID == "" || m.outputLost, m.speakerFailed)
	changed := false
	if micVerdict == deviceWorks {
		m.micFailed, changed = false, true
	}
	if speakerVerdict == deviceWorks {
		m.speakerFailed, changed = false, true
	}
	m.mu.Unlock()

	// A headset has both. They are replaced together, so that the user is told
	// about the headset and not about two devices.
	if speakerVerdict == deviceDead && mic.falters() {
		micVerdict = deviceDead
	} else if micVerdict == deviceDead && speaker.falters() {
		speakerVerdict = deviceDead
	}
	changed = m.replaceMic(call, source, mic, micVerdict) || changed
	changed = m.replaceSpeaker(call, sink, speaker, speakerVerdict) || changed
	if changed {
		m.notify()
	}
}

func (m *Manager) replaceMic(call *meowcaller.Call, dead meowcaller.AudioSource, w *deviceWatch, v deviceVerdict) (changed bool) {
	why := switchRenew
	switch v {
	case deviceDead:
		why = w.next()
		log.Print("voip: the microphone stopped, opening it again")
	case deviceUseless:
		log.Print("voip: the microphone does not run")
		return m.dropMic(call, dead)
	case deviceRetry:
	default:
		return false
	}
	changed, err := m.switchMic(call, why, dead)
	if err != nil {
		log.Printf("voip: microphone: %v", err)
	}
	return changed
}

func (m *Manager) replaceSpeaker(call *meowcaller.Call, dead meowcaller.AudioSink, w *deviceWatch, v deviceVerdict) (changed bool) {
	why := switchRenew
	switch v {
	case deviceDead:
		why = w.next()
		log.Print("voip: the speaker stopped, opening it again")
	case deviceUseless:
		log.Print("voip: the speaker does not run")
		return m.dropSpeaker(call, dead)
	case deviceRetry:
	default:
		return false
	}
	changed, err := m.switchSpeaker(call, why, dead)
	if err != nil {
		log.Printf("voip: speaker: %v", err)
	}
	return changed
}

// dropMic takes a microphone away that gives nothing: the player waits for it,
// and without packets from us the call would end.
func (m *Manager) dropMic(call *meowcaller.Call, mic meowcaller.AudioSource) (changed bool) {
	m.micMu.Lock()
	defer m.micMu.Unlock()
	m.mu.Lock()
	if m.call != call || m.mic != mic {
		m.mu.Unlock()
		return false
	}
	changed = !m.micFailed
	m.mic, m.micFailed = nil, true
	m.mu.Unlock()
	_ = mic.Close()
	return changed
}

func (m *Manager) dropSpeaker(call *meowcaller.Call, speaker meowcaller.AudioSink) (changed bool) {
	m.speakerMu.Lock()
	defer m.speakerMu.Unlock()
	m.mu.Lock()
	if m.call != call || m.speaker != speaker {
		m.mu.Unlock()
		return false
	}
	changed = !m.speakerFailed
	m.speaker, m.speakerFailed = nil, true
	m.mu.Unlock()
	call.Receive(nil)
	_ = speaker.Close()
	return changed
}

// stillFailed: a device that opened after none worked has to prove itself first.
func stillFailed(failed bool, dev any) bool {
	_, ok := dev.(beating)
	return failed && ok
}

// hasAudioLocked reports whether the microphone and the speaker belong to call:
// from when it was answered or placed until it is over.
func (m *Manager) hasAudioLocked(call *meowcaller.Call) bool {
	return m.call == call && m.media == call && !callEndedFn(call)
}

// switchMic opens the microphone for call. dead is the one that it replaces for
// any other reason than switchChosen. Without a new one a dead one is taken away,
// any other goes on. changed says that there is news for the user.
func (m *Manager) switchMic(call *meowcaller.Call, why deviceSwitch, dead meowcaller.AudioSource) (changed bool, err error) {
	m.micMu.Lock()
	defer m.micMu.Unlock()
	m.mu.Lock()
	if !m.hasAudioLocked(call) {
		m.mu.Unlock()
		return false, nil
	}
	if why != switchChosen {
		if m.mic != dead { // the user picked another one meanwhile
			m.mu.Unlock()
			return false, nil
		}
		m.mic = nil
	}
	id := m.inputID
	m.mu.Unlock()
	if why != switchChosen && dead != nil {
		_ = dead.Close() // the player goes on with silence
	}

	mic, lost, err := openDevice(openMicFn, id, why)
	if err != nil {
		m.mu.Lock()
		silent := m.call == call && m.mic == nil // else the one before goes on
		changed = silent && !m.micFailed
		m.micFailed = m.micFailed || silent
		m.mu.Unlock()
		return changed, fmt.Errorf("open microphone: %w", err)
	}
	// Serialise the player swap with SetMuted so the muted flag and the
	// player state cannot disagree, and the new player is paused before
	// the engine can see it.
	m.audioMu.Lock()
	defer m.audioMu.Unlock()
	m.mu.Lock()
	if !m.hasAudioLocked(call) {
		m.mu.Unlock()
		_ = mic.Close()
		return false, nil
	}
	oldMic, oldPlayer := m.mic, m.player
	muted := m.muted
	m.mic, m.player = nil, nil
	m.mu.Unlock()
	if oldPlayer != nil {
		oldPlayer.Stop()
	}
	if oldMic != nil {
		_ = oldMic.Close()
	}
	m.cancelEcho(call, mic)
	if ms, ok := mic.(muteableSource); ok {
		ms.SetMuted(muted)
	}
	player := meowcaller.NewPlayer()
	player.Play(mic)
	if muted {
		player.Pause()
	}
	m.mu.Lock()
	if !m.hasAudioLocked(call) {
		m.mu.Unlock()
		player.Stop()
		_ = mic.Close()
		return false, nil
	}
	m.mic, m.player, m.inputLost, m.micFailed = mic, player, lost, stillFailed(m.micFailed, mic)
	call.Subscribe(player) // Subscribe after Pause: a muted mic never plays
	m.mu.Unlock()
	return true, nil
}

// switchSpeaker is switchMic for the speaker.
func (m *Manager) switchSpeaker(call *meowcaller.Call, why deviceSwitch, dead meowcaller.AudioSink) (changed bool, err error) {
	m.speakerMu.Lock()
	defer m.speakerMu.Unlock()
	m.mu.Lock()
	if !m.hasAudioLocked(call) {
		m.mu.Unlock()
		return false, nil
	}
	if why != switchChosen {
		if m.speaker != dead { // the user picked another one meanwhile
			m.mu.Unlock()
			return false, nil
		}
		m.speaker = nil
	}
	id := m.outputID
	m.mu.Unlock()
	if why != switchChosen && dead != nil {
		call.Receive(nil)
		_ = dead.Close()
	}

	speaker, lost, err := openDevice(openSpeakerFn, id, why)
	if err != nil {
		m.mu.Lock()
		silent := m.call == call && m.speaker == nil // else the one before goes on
		changed = silent && !m.speakerFailed
		m.speakerFailed = m.speakerFailed || silent
		m.mu.Unlock()
		return changed, fmt.Errorf("open speaker: %w", err)
	}
	m.mu.Lock()
	if !m.hasAudioLocked(call) {
		m.mu.Unlock()
		_ = speaker.Close()
		return false, nil
	}
	old := m.speaker
	m.speaker, m.outputLost, m.speakerFailed = speaker, lost, stillFailed(m.speakerFailed, speaker)
	m.mu.Unlock()
	call.Receive(speaker)
	if old != nil {
		_ = old.Close()
	}
	m.cancelEcho(call, speaker)
	m.mu.Lock()
	ended := m.speaker != speaker // the call ended meanwhile (endCall took it)
	m.mu.Unlock()
	if ended {
		call.Receive(nil)
		return false, nil
	}
	return true, nil
}

// shownDevicesLocked returns the IDs of the devices that are used: when the
// chosen one is lost, the system's default.
func (m *Manager) shownDevicesLocked() (input, output string) {
	input, output = m.inputID, m.outputID
	if m.inputLost {
		input = ""
	}
	if m.outputLost {
		output = ""
	}
	return input, output
}

// audioInfoLocked adds the state of the devices to info.
func (m *Manager) audioInfoLocked(info Info) Info {
	info.InputID, info.OutputID = m.shownDevicesLocked()
	info.SpeakerError = m.speakerFailed
	info.InputLost = m.inputLost && !m.micFailed
	info.OutputLost = m.outputLost && !m.speakerFailed
	return info
}
