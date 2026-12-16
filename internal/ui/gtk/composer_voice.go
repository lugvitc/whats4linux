package gtkui

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/gen2brain/malgo"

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
	chat      string
	bar       *gtk.Box
	cancel    context.CancelFunc
	finish    chan struct{}
	stopTimer func()
	finishing bool
}

// Use the OS default microphone on Windows and macOS. FFmpeg receives
// PCM on stdin, so no platform-specific device names need to be parsed.
func recordVoice(ctx context.Context, finish <-chan struct{}) (stagedItem, error) {
	if linuxDesktop {
		return captureVoice(ctx, finish, nil, "-f", "pulse", "-i", "default")
	}
	audio, err := malgo.InitContext(nil, malgo.ContextConfig{}, nil)
	if err != nil {
		return stagedItem{}, err
	}
	defer audio.Free()
	defer audio.Uninit()
	cfg := malgo.DefaultDeviceConfig(malgo.Capture)
	cfg.Capture.Format = malgo.FormatS16
	cfg.Capture.Channels = 1
	cfg.SampleRate = 48000
	// The device owns the sample buffer. Don't block its audio thread on
	// the encoder, and fail the recording if it falls behind.
	frames := make(chan []byte, 64)
	recording, cancel := context.WithCancel(ctx)
	defer cancel()
	dev, err := malgo.InitDevice(audio.Context, cfg, malgo.DeviceCallbacks{
		Data: func(_, in []byte, _ uint32) {
			select {
			case frames <- bytes.Clone(in):
			default:
				cancel()
			}
		},
		Stop: func() { cancel() },
	})
	if err != nil {
		return stagedItem{}, err
	}
	defer dev.Uninit()
	if err := dev.Start(); err != nil {
		return stagedItem{}, err
	}
	return captureVoice(recording, finish, frames)
}

// Only a user click on Send asks ffmpeg to finalize the Ogg stream.
// Cancellation, failure or a device disconnect never sends a partial note.
func captureVoice(ctx context.Context, finish <-chan struct{}, frames <-chan []byte, input ...string) (stagedItem, error) {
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
	args = append(args, "-vn", "-ac", "1", "-ar", "48000", "-c:a", "libopus", "-b:a", "32k", "-application", "voip", "-f", "ogg", path)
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

func (k *composer) startRecording() {
	h := k.c.host()
	ctl := attachCtlOf(h)
	if k.chat.ID == "" || k.recorder != nil || k.held || k.locked || k.batchSend != nil || !k.mic.Visible() {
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
	r := &voiceRecording{chat: k.chat.ID, bar: gtk.NewBox(gtk.OrientationHorizontal, 10), cancel: cancel, finish: make(chan struct{})}
	k.recorder = r
	k.typing.stop()
	discard := composerAction(iconSidePanelClose, i18n.T("Discard recording"), func() { k.cancelRecording(); k.focus() })
	r.bar.Append(discard)
	elapsed := gtk.NewLabel("●  0:00")
	elapsed.AddCSSClass("voice-elapsed")
	elapsed.SetHExpand(true)
	r.bar.Append(elapsed)
	k.controls.SetVisible(false)
	k.row.Prepend(r.bar)
	k.sync()
	discard.GrabFocus()
	started := time.Now()
	var tick func()
	tick = func() {
		seconds := int(time.Since(started).Seconds())
		elapsed.SetText(fmt.Sprintf("●  %d:%02d", seconds/60, seconds%60))
		r.stopTimer = afterMain(time.Second, tick)
	}
	tick()
	post := hostPost(h)
	go func() {
		item, err := recordVoice(ctx, r.finish)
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
	r.stopTimer()
	k.row.Remove(r.bar)
	k.controls.SetVisible(true)
	k.sync()
}
