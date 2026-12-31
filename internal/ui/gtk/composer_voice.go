package gtkui

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/misc"
	"github.com/lugvitc/whats4linux/internal/model"
)

var iconComposerClock = iconDef{24, "M12 2a10 10 0 1 0 0 20a10 10 0 0 0 0-20ZM12 4a8 8 0 1 1 0 16a8 8 0 0 1 0-16ZM11 6h2v5.6l4 4-1.4 1.4-4.6-4.6Z"}

func composerAction(icon iconDef, label string, clicked func()) *gtk.Button {
	b := gtk.NewButton()
	b.SetVAlign(gtk.AlignCenter)
	b.AddCSSClass("composer-action")
	b.SetTooltipText(label)
	setAccessibleLabel(b, label)
	b.SetChild(newIcon(icon, 24, "composer-icon"))
	b.SetCursorFromName("pointer")
	b.ConnectClicked(clicked)
	return b
}

type voiceRecording struct {
	chat           string
	bar            *gtk.Box
	cancel         context.CancelFunc
	finish         chan struct{}
	stopTimer      func()
	finishing      bool
	paused         atomic.Bool
	previewPath    string
	previewMu      sync.Mutex
	preview        *mediaStream
	previewLoading bool
	level          atomic.Uint32
	samples        atomic.Uint64
	switchDevice   chan string
	selected       func(string, error)
	deviceNames    map[string]string
}

// voiceMenuOpening sets the recording-source menu's revealer to slide
// in over motionBase.
func voiceMenuOpening(r *gtk.Revealer) {
	r.SetTransitionType(gtk.RevealerTransitionTypeSlideUp)
	r.SetTransitionDuration(motionBase)
}

// voiceMenuClosing sets it to slide out, faster than it came.
func voiceMenuClosing(r *gtk.Revealer) {
	r.SetTransitionType(gtk.RevealerTransitionTypeSlideDown)
	r.SetTransitionDuration(motionExit(motionBase))
}

func (k *composer) newMicDeviceButton() *gtk.MenuButton {
	b := gtk.NewMenuButton()
	b.AddCSSClass("voice-source")
	content := gtk.NewBox(gtk.OrientationHorizontal, 4)
	content.Append(newIcon(iconMic, 16, ""))
	k.micPickerLabel = gtk.NewLabel(i18n.T("Default microphone"))
	k.micPickerLabel.SetEllipsize(pango.EllipsizeEnd) // only when the bar has no room for the name
	content.Append(k.micPickerLabel)
	content.Append(newIcon(iconChevronDown, 14, ""))
	b.SetChild(content)
	b.SetTooltipText(i18n.T("Recording source"))
	setAccessibleLabel(b, i18n.T("Recording source"))
	pop := guardPopover(gtk.NewPopover())
	pop.SetAutohide(false)
	pop.AddCSSClass("voice-source-popover")
	pop.SetHasArrow(false)
	panel := gtk.NewBox(gtk.OrientationVertical, 2)
	panel.AddCSSClass("voice-source-panel")
	list := gtk.NewBox(gtk.OrientationVertical, 0)
	list.AddCSSClass("voice-source-list")
	panel.Append(list)
	revealer := gtk.NewRevealer()
	voiceMenuOpening(revealer)
	revealer.SetSizeRequest(250, -1)
	k.micReveal = revealer
	revealer.SetChild(panel)
	pop.SetChild(revealer)
	b.SetPopover(pop)
	opensUpwards(b)
	var generation uint64
	closing := false
	revealer.NotifyProperty("child-revealed", func() {
		if closing && !revealer.ChildRevealed() {
			closing = false
			if pop.Mapped() {
				pop.Popdown()
			}
		}
	})
	closeMenu := func() {
		if !pop.Mapped() || !revealer.RevealChild() {
			return
		}
		closing = true
		voiceMenuClosing(revealer)
		revealer.SetRevealChild(false)
	}
	click := gtk.NewGestureClick()
	click.SetPropagationPhase(gtk.PhaseCapture)
	click.ConnectPressed(func(int, float64, float64) {
		if pop.Mapped() {
			click.SetState(gtk.EventSequenceClaimed)
			closeMenu()
		}
	})
	b.AddController(click)
	if win := k.c.host().Window(); win != nil {
		outside := gtk.NewGestureClick()
		outside.SetPropagationPhase(gtk.PhaseCapture)
		outside.ConnectPressed(func(int, float64, float64) { closeMenu() })
		win.AddController(outside)
		keys := gtk.NewEventControllerKey()
		keys.SetPropagationPhase(gtk.PhaseCapture)
		keys.ConnectKeyPressed(func(keyval, _ uint, _ gdk.ModifierType) bool {
			if pop.Mapped() && keyval == gdk.KEY_Escape {
				closeMenu()
				return true
			}
			return false
		})
		win.AddController(keys)
	}
	pop.ConnectMap(func() {
		generation++
		closing = false
		thisLoad := generation
		voiceMenuOpening(revealer)
		afterMain(0, func() {
			if pop.Mapped() && thisLoad == generation {
				revealer.SetRevealChild(true)
			}
		})
		for child := list.FirstChild(); child != nil; child = list.FirstChild() {
			list.Remove(child)
		}
		loading := gtk.NewLabel(i18n.T("Loading devices…"))
		list.Append(loading)
		go func() {
			devices, err := listVoiceSources() // composer_voice_row.go
			hostPost(k.c.host())(func() {
				if !pop.Mapped() || thisLoad != generation {
					return
				}
				list.Remove(loading)
				if err != nil {
					list.Append(gtk.NewLabel(i18n.T("Couldn't list audio devices")))
					return
				}
				for _, dev := range devices.Inputs {
					id := dev.ID
					if r := k.recorder; r != nil {
						r.deviceNames[id] = dev.Name
					}
					row := voiceSourceRow(dev.Name, id == k.micDevice) // composer_voice_row.go
					row.ConnectClicked(func() {
						if r := k.recorder; r != nil {
							select {
							case r.switchDevice <- id:
							default:
							}
						}
						closeMenu()
					})
					list.Append(row)
				}
			})
		}()
	})
	pop.ConnectClosed(func() {
		closing = false
		revealer.SetRevealChild(false)
	})
	return b
}

func recordVoice(ctx context.Context, finish <-chan struct{}, deviceID string, r *voiceRecording) (stagedItem, error) {
	frames := make(chan []byte, 64)
	recording, cancel := context.WithCancel(ctx)
	stop, err := startVoiceCapture(recording, deviceID, r, frames, r.selected)
	if err != nil {
		cancel()
		return stagedItem{}, err
	}
	defer func() { cancel(); stop() }()
	return captureVoiceWithPreview(recording, finish, frames, r)
}

// Only a user click on Send asks ffmpeg to finalize the Ogg stream.
// Cancellation, failure or a device disconnect never sends a partial note.
func captureVoice(ctx context.Context, finish <-chan struct{}, frames <-chan []byte, input ...string) (stagedItem, error) {
	return captureVoiceWithPreview(ctx, finish, frames, nil, input...)
}

func captureVoiceWithPreview(ctx context.Context, finish <-chan struct{}, frames <-chan []byte, r *voiceRecording, input ...string) (stagedItem, error) {
	var preview *os.File
	if r != nil {
		previewPath, err := writeOutbox(nil, ".wav")
		if err != nil {
			return stagedItem{}, err
		}
		r.previewMu.Lock()
		r.previewPath = previewPath
		r.previewMu.Unlock()
		defer func() {
			r.previewMu.Lock()
			if r.previewPath == previewPath {
				r.previewPath = ""
			}
			r.previewMu.Unlock()
			removeOutboxFile(previewPath)
		}()
		preview, err = os.OpenFile(previewPath, os.O_WRONLY|os.O_TRUNC, 0600)
		if err != nil {
			return stagedItem{}, err
		}
		defer preview.Close()
		if _, err := preview.Write(make([]byte, 44)); err != nil {
			return stagedItem{}, err
		}
	}
	path, err := writeOutbox(nil, ".ogg")
	if err != nil {
		return stagedItem{}, err
	}
	keep := false
	defer func() {
		if !keep {
			os.Remove(path)
		}
	}()
	if frames != nil {
		input = []string{"-f", "s16le", "-ar", "48000", "-ac", "1", "-i", "pipe:0"}
	}
	args := append([]string{"-hide_banner", "-loglevel", "error", "-y"}, input...)
	args = append(args, "-vn", "-ac", "1", "-ar", "16000", "-c:a", "libopus", "-b:a", "32k", "-application", "voip", "-f", "ogg", path)
	cmd := misc.FFmpegCommand(ctx, args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return stagedItem{}, err
	}
	defer stdin.Close()
	if err = cmd.Start(); err != nil {
		return stagedItem{}, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
record:
	for {
		select {
		case err = <-done:
			return stagedItem{}, fmt.Errorf("audio input stopped: %v", err)
		case frame := <-frames:
			if preview != nil {
				r.previewMu.Lock()
				_, err := preview.Write(frame)
				r.previewMu.Unlock()
				if err != nil {
					_ = cmd.Process.Kill()
					<-done
					return stagedItem{}, err
				}
			}
			if _, err := stdin.Write(frame); err != nil {
				_ = cmd.Process.Kill()
				<-done
				return stagedItem{}, err
			}
		case <-finish:
			if frames != nil {
				stdin.Close() // EOF finalizes the PCM stream
			} else {
				_, _ = io.WriteString(stdin, "q\n")
			}
			break record
		}
	}
	select {
	case err = <-done:
		if err != nil {
			return stagedItem{}, err
		}
	case <-time.After(4 * time.Second):
		_ = cmd.Process.Kill()
		<-done
		return stagedItem{}, context.DeadlineExceeded
	}
	st, err := os.Stat(path)
	if err != nil || st.Size() < 200 {
		return stagedItem{}, fmt.Errorf("empty recording")
	}
	keep = true
	return stagedItem{Temp: true, Name: "Voice message.ogg", Size: st.Size(), Att: model.Attachment{Kind: model.KindAudio, Path: path, Voice: true, Mime: "audio/ogg"}}, nil
}

func updateVoiceWAV(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	data := uint32(max(0, st.Size()-44))
	header := make([]byte, 44)
	copy(header, "RIFF")
	binary.LittleEndian.PutUint32(header[4:], data+36)
	copy(header[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(header[16:], 16)
	binary.LittleEndian.PutUint16(header[20:], 1)
	binary.LittleEndian.PutUint16(header[22:], 1)
	binary.LittleEndian.PutUint32(header[24:], 48000)
	binary.LittleEndian.PutUint32(header[28:], 96000)
	binary.LittleEndian.PutUint16(header[32:], 2)
	binary.LittleEndian.PutUint16(header[34:], 16)
	copy(header[36:], "data")
	binary.LittleEndian.PutUint32(header[40:], data)
	_, err = f.WriteAt(header, 0)
	return err
}

func (k *composer) startRecording() {
	h := k.c.host()
	ctl := attachCtlOf(h)
	if k.chat.ID == "" || k.recorder != nil || k.held || k.locked || k.batch != nil || !k.mic.Visible() {
		return
	}
	if e := editBarOf(h); e != nil && e.activeFor(k.chat.ID) {
		return
	}
	if ctl == nil || ctl.service() == nil || h.chat == nil {
		h.Toast(i18n.T("Voice recording is unavailable"))
		return
	}
	ctx, cancel := context.WithCancel(ctxOf(k.c))
	r := &voiceRecording{chat: k.chat.ID, bar: gtk.NewBox(gtk.OrientationHorizontal, 4), cancel: cancel, finish: make(chan struct{}), switchDevice: make(chan string, 1), deviceNames: make(map[string]string)}
	r.selected = func(id string, err error) {
		hostPost(h)(func() {
			if k.recorder != r {
				return
			}
			if err != nil {
				h.Toast(i18n.T("Could not switch recording source"))
				return
			}
			k.micDevice = id
			k.micPickerLabel.SetText(i18n.T("Default microphone"))
			if id != "" {
				k.micPickerLabel.SetText(r.deviceNames[id])
			}
		})
	}
	r.bar.AddCSSClass("voice-recording-bar")
	r.bar.SetHExpand(true)
	post := hostPost(h)
	k.recorder = r
	k.typing.stop()
	discard := composerAction(iconSidePanelClose, i18n.T("Discard recording"), func() { k.cancelRecording(); k.focus() })
	r.bar.Append(k.micPicker)
	spacer := gtk.NewBox(gtk.OrientationHorizontal, 0)
	spacer.SetHExpand(true)
	r.bar.Append(spacer)
	r.bar.Append(discard)
	var play *gtk.Button
	setPreviewPlaying := func(playing bool) {
		icon, label := iconPlay, i18n.T("Play recording preview")
		if playing {
			icon, label = iconPause, i18n.T("Pause recording preview")
		}
		play.SetChild(newIcon(icon, 24, "composer-icon"))
		play.SetTooltipText(label)
		setAccessibleLabel(play, label)
	}
	play = composerAction(iconPlay, i18n.T("Play recording preview"), func() {
		if !r.paused.Load() {
			return
		}
		if r.preview != nil {
			if r.preview.Playing() {
				r.preview.Pause()
				setPreviewPlaying(false)
				return
			}
			if !r.preview.Ended() && r.preview.Error() == nil {
				claimPlayback(r.preview)
				r.preview.Play()
				setPreviewPlaying(true)
				return
			}
			r.preview.Release()
			r.preview = nil
		}
		if r.previewLoading {
			return
		}
		r.previewLoading = true
		go func() {
			r.previewMu.Lock()
			path := r.previewPath
			var err error
			if path == "" {
				err = os.ErrNotExist
			} else {
				err = updateVoiceWAV(path)
			}
			r.previewMu.Unlock()
			post(func() {
				r.previewLoading = false
				if k.recorder != r || !r.paused.Load() || r.preview != nil {
					return
				}
				// The recording may have been cancelled (or sent) while
				// updateVoiceWAV ran: the preview file is then deleted
				// and a stream on it would play nothing / error.
				r.previewMu.Lock()
				stillThere := r.previewPath == path
				r.previewMu.Unlock()
				if !stillThere {
					return
				}
				if err != nil {
					h.Toast(i18n.T("Could not preview recording"))
					return
				}
				s := newMediaStream(path, false, false)
				r.preview = s
				s.OnChange(func() {
					if r.preview == s {
						setPreviewPlaying(s.Playing())
					}
				})
				claimPlayback(s)
				s.Play()
				setPreviewPlaying(true)
			})
		}()
	})
	play.SetSensitive(false)
	r.bar.Append(play)
	wave := gtk.NewLabel("")
	wave.AddCSSClass("voice-waveform")
	r.bar.Append(wave)
	elapsed := gtk.NewLabel("0:00")
	elapsed.AddCSSClass("voice-elapsed")
	r.bar.Append(elapsed)
	var mic *gtk.Button
	mic = composerAction(iconPause, i18n.T("Pause recording"), func() {
		paused := !r.paused.Load()
		r.paused.Store(paused)
		play.SetSensitive(paused)
		if paused {
			mic.SetTooltipText(i18n.T("Resume recording"))
			setAccessibleLabel(mic, i18n.T("Resume recording"))
			mic.SetChild(newIcon(iconMic, 24, "composer-icon"))
		} else {
			mic.SetTooltipText(i18n.T("Pause recording"))
			setAccessibleLabel(mic, i18n.T("Pause recording"))
			mic.SetChild(newIcon(iconPause, 24, "composer-icon"))
			if r.preview != nil {
				r.preview.Pause()
				r.preview.Release()
				r.preview = nil
			}
			setPreviewPlaying(false)
		}
	})
	mic.AddCSSClass("voice-recording-mic")
	r.bar.Append(mic)
	k.controls.SetVisible(false)
	k.row.Prepend(r.bar)
	k.sync()
	discard.GrabFocus()
	var tick func()
	history := []rune("▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁")
	wave.SetText(string(history))
	var lastSamples uint64
	tick = func() {
		samples := r.samples.Load()
		seconds := int(samples / 48000)
		elapsed.SetText(fmt.Sprintf("%d:%02d", seconds/60, seconds%60))
		if samples != lastSamples {
			level := min(7, int(r.level.Load())/4096)
			history = append(history[1:], []rune("▁▂▃▄▅▆▇█")[level])
			wave.SetText(string(history))
			lastSamples = samples
		}
		r.stopTimer = afterMain(100*time.Millisecond, tick)
	}
	tick()
	deviceID, svc := k.micDevice, ctl.service()
	go func() {
		item, err := recordVoice(ctx, r.finish, deviceID, r)
		if err == nil {
			item.describe(ctx, svc)
		}
		post(func() {
			if k.recorder != r {
				ctl.drop(tempOf(item))
				return
			}
			k.cancelRecording()
			k.focus()
			if err != nil {
				h.Toast(i18n.T("Could not record voice message. Check your microphone and FFmpeg."))
				return
			}
			if !r.finishing || k.locked || k.held || k.chat.ID != r.chat || h.chat.ctl.chatID() != r.chat || !k.row.Mapped() {
				ctl.drop(tempOf(item))
				return
			}
			opts := h.chat.sendOptionsOf(r.chat)
			h.chat.ctl.queueUploads(ctl, []batchFile{{item: item}}, opts)
			if !opts.IsZero() {
				h.MarkSent(r.chat)
			}
		})
	}()
}

func (k *composer) finishRecording() {
	if r := k.recorder; r != nil && !r.finishing {
		r.finishing = true
		r.stopTimer()
		close(r.finish)
		k.sync()
	}
}

func (k *composer) cancelRecording() {
	r := k.recorder
	if r == nil {
		return
	}
	k.recorder = nil
	r.cancel()
	if r.preview != nil {
		r.preview.mf.Pause()
		r.preview.Release()
		r.preview = nil
	}
	r.previewMu.Lock()
	previewPath := r.previewPath
	r.previewPath = ""
	r.previewMu.Unlock()
	if previewPath != "" {
		removeOutboxFile(previewPath)
	}
	r.stopTimer()
	r.bar.Remove(k.micPicker)
	k.row.Remove(r.bar)
	k.controls.SetVisible(true)
	k.sync()
}
