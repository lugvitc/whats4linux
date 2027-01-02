package gtkui

import (
	"context"
	"errors"
	"log"
	"time"
	"weak"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Audio files use a compact player. Voice notes share the bubble's
// background and show the sender beside playback controls.
// The stream starts on first play or seek, follows notifications only
// (no timer) and is released on row recycling or a chat switch.

func init() { registerAudioPart() }

// registerAudioPart registers the audio bubble part (init; tests call it
// after isolateExtensions).
func registerAudioPart() {
	registerBubblePart(BubblePartSpec{
		ID: "media.audio", Slot: SlotContent, Kinds: []model.MessageKind{model.KindAudio},
		Caption: CaptionHidden, UsesNames: true, New: newAudioPart,
	})
}

type audioPart struct {
	h *Host

	wrap      *gtk.Box // the part's widget: the strut over the player
	strut     *gtk.Box // gives the player its design width
	root      *gtk.Box // the player
	face      *gtk.Box
	avatar    *senderAvatar
	portrait  *gtk.Overlay
	speed     *gtk.Button
	mid       *gtk.Box
	details   *gtk.Box
	ctrl      *gtk.Overlay
	play      *gtk.Button
	playIcon  *gtk.DrawingArea
	pauseIcon *gtk.DrawingArea
	ov        *mediaOverlay
	seek      *gtk.Scale
	time      *gtk.Label
	mic       *gtk.DrawingArea
	open      *gtk.Button

	bound    bool
	chat     model.Chat
	msg      model.Message
	key      string
	stream   *mediaStream
	keep     *streamKeeper[*mediaStream]
	pending  float64 // seek fraction to apply once prepared (-1: none)
	failed   string  // path of a stream that could not play ("" = fine)
	sawEnd   bool
	lastFrac float64
	dragging bool    // a pointer holds the seek bar: no notification moves it
	dragTo   float64 // where the drag is now (-1: not moved)
}

func newAudioPart(h *Host) BubblePart {
	a := &audioPart{h: h, pending: -1, lastFrac: -1, dragTo: -1}
	a.keep = newStreamKeeper(func(s *mediaStream) { s.Release() })

	a.playIcon = newIcon(iconPlay, 24, "audio-play-icon")
	a.pauseIcon = newIcon(iconPause, 24, "audio-play-icon")
	a.pauseIcon.SetVisible(false)
	icons := gtk.NewBox(gtk.OrientationHorizontal, 0)
	icons.Append(a.playIcon)
	icons.Append(a.pauseIcon)
	a.play = gtk.NewButton()
	a.play.SetChild(icons)
	setPointerCursor(a.play, true)
	a.play.AddCSSClass("audio-play")
	a.play.SetVAlign(gtk.AlignCenter)
	a.setPlayLabel(false)
	a.play.ConnectClicked(a.toggle)
	a.speed = gtk.NewButton()
	a.speed.AddCSSClass("audio-speed")
	a.speed.SetTooltipText(i18n.T("Playback speed"))
	a.showSpeed()
	a.speed.ConnectClicked(a.cycleRate)
	a.speed.SetVAlign(gtk.AlignCenter)

	a.ov = newMediaOverlay(a.download, a.cancel)
	a.ctrl = gtk.NewOverlay()
	a.ctrl.AddCSSClass("audio-ctrl")
	a.ctrl.SetChild(a.play)
	a.ctrl.AddOverlay(a.ov.Root())
	a.ctrl.SetMeasureOverlay(a.ov.Root(), true)
	a.ctrl.SetVAlign(gtk.AlignCenter)

	a.seek = gtk.NewScaleWithRange(gtk.OrientationHorizontal, 0, 1, 0.001)
	a.seek.SetDrawValue(false)
	a.seek.SetHExpand(true)
	a.seek.AddCSSClass("audio-seek")
	setAccessibleLabel(a.seek, i18n.T("Playback position"))
	a.seek.ConnectChangeValue(func(_ gtk.ScrollType, v float64) bool {
		a.changeValue(v)
		return false // the scale moves its knob
	})
	// A drag only moves the knob; the stream seeks once on release.
	captureInput(a.seek, func(kind gdk.EventType) {
		switch kind {
		case gdk.ButtonPress, gdk.TouchBegin:
			a.dragStart()
		case gdk.ButtonRelease, gdk.TouchEnd, gdk.TouchCancel:
			a.dragEnd()
		}
	})

	a.time = gtk.NewLabel("--:--")
	a.time.AddCSSClass("audio-time")
	a.time.SetXAlign(0)
	a.open = newOpenExternallyButton(a.openExternally)

	a.mid = gtk.NewBox(gtk.OrientationVertical, 0)
	a.mid.SetHExpand(true)
	a.mid.SetVAlign(gtk.AlignCenter)
	a.mid.Append(a.seek)
	a.details = gtk.NewBox(gtk.OrientationHorizontal, 6)
	a.time.SetHExpand(true)
	a.details.Append(a.time)
	a.mid.Append(a.details)
	a.mid.Append(a.open)

	a.avatar = newSizedSenderAvatar(h.Context(), 54)
	a.portrait = gtk.NewOverlay()
	a.portrait.SetVAlign(gtk.AlignCenter)
	a.portrait.SetChild(a.avatar.root)
	a.mic = newIcon(iconMic, 16, "voice-mic")
	a.mic.SetHAlign(gtk.AlignEnd)
	a.mic.SetVAlign(gtk.AlignEnd)
	a.portrait.AddOverlay(a.mic)
	a.face = gtk.NewBox(gtk.OrientationHorizontal, 0)
	a.face.Append(a.portrait)
	a.face.Append(a.speed)

	a.root = gtk.NewBox(gtk.OrientationHorizontal, 8)
	a.root.AddCSSClass("audio-player")
	a.root.SetSizeRequest(-1, view.AudioH)
	a.root.Append(a.face)
	a.root.Append(a.ctrl)
	a.root.Append(a.mid)
	// The player is made for a width (audioDesignWidth) and gets a shorter
	// seek bar in a chat too narrow for it: its minimum is what its parts
	// need, and a strut above it, no pixel high, gives it its width where
	// there is room.
	a.strut = newDesignBox()
	a.wrap = gtk.NewBox(gtk.OrientationVertical, 0)
	a.wrap.SetHAlign(gtk.AlignStart)
	a.wrap.Append(a.strut)
	a.wrap.Append(a.root)
	wp := weak.Make(a)
	followUIScale(a.wrap, func(percent int) {
		if a := wp.Value(); a != nil {
			a.applyDesign(percent)
		}
	})
	return a
}

// audioDesignWidth is the width of the player's card at 100% UI scale: an
// audio file's (w-75 plus its padding) and a voice note's.
func audioDesignWidth(voice bool) int {
	if voice {
		return 318
	}
	return view.AudioW + 20
}

// applyDesign sets the width the player is made for at a UI scale of
// percent.
func (a *audioPart) applyDesign(percent int) {
	w := scaleSize(audioDesignWidth(a.root.HasCSSClass("voice")), percent)
	setDesignBox(a.strut, w, 0, 0)
	setDesignWidth(a.wrap, w)
}

// Root is the part's widget.
func (a *audioPart) Root() gtk.Widgetter { return a.wrap }

func (a *audioPart) sameBinding(prev, next BubbleBinding) bool {
	return prev.Host == next.Host &&
		prev.Chat.ID == next.Chat.ID &&
		prev.Chat.Kind == next.Chat.Kind &&
		prev.Msg.ID == next.Msg.ID &&
		prev.Msg.ChatID == next.Msg.ChatID &&
		prev.Msg.SenderID == next.Msg.SenderID &&
		prev.Msg.FromMe == next.Msg.FromMe &&
		prev.Msg.Kind == next.Msg.Kind &&
		// SelfJID() resolves async (loadSelf): a voice note bound before
		// it arrives shows the chat-ID fallback avatar; only a status
		// change can rebind it, so status is a (cheap) rebind trigger.
		prev.Msg.Status == next.Msg.Status &&
		prev.Msg.Deleted == next.Msg.Deleted &&
		prev.Msg.Media != nil && prev.Msg.Media == next.Msg.Media
}

// Bind shows b.Msg; a message without Media falls back to the placeholder
// text. A stream parked by the Unbind just before (same message) is kept.
func (a *audioPart) Bind(b BubbleBinding) bool {
	a.Unbind()
	md := b.Msg.Media
	if md == nil {
		a.keep.flush()
		return false
	}
	a.bound, a.chat, a.msg = true, b.Chat, b.Msg
	if a.chat.ID == "" {
		a.chat.ID = b.Msg.ChatID
	}
	a.key = a.chat.ID + "\x00" + stableID(a.h, a.msg.ID)
	if s, ok := a.keep.take(a.key); ok {
		if md.State == model.MediaReady {
			a.adopt(s)
		} else {
			s.Release()
		}
	}
	a.mic.SetVisible(md.Voice)
	a.face.SetVisible(md.Voice)
	if md.Voice {
		a.root.AddCSSClass("voice")
		if a.msg.FromMe {
			a.root.ReorderChildAfter(a.face, nil)
		} else {
			a.root.ReorderChildAfter(a.face, a.mid)
		}
		a.showSender()
	} else {
		a.avatar.set("", "")
		a.root.RemoveCSSClass("voice")
	}
	a.applyDesign(uiScalePercent)
	align := gtk.AlignStart
	if b.mediaW > 0 {
		align = gtk.AlignFill // all of an announcement's bubble
	}
	a.wrap.SetHAlign(align)
	a.ov.follow(uploadOf(a.h, a.msg.ID), a.refresh)
	playerPartsFor(a.h).audio[a] = struct{}{}
	a.refresh()
	return true
}

// showSender shows who sent the bound voice note.
func (a *audioPart) showSender() {
	sender, name := a.msg.SenderID, ""
	a.avatar.silhouette = silhouetteCircle
	if a.msg.FromMe {
		a.avatar.silhouette = silhouetteCircleOwn
		if me := a.h.SelfJID(); me != "" {
			sender = me
		}
		a.avatar.setLabel(i18n.T("You"))
	} else {
		if sender == "" && a.chat.Kind != model.ChatGroup {
			sender = a.chat.ID
		}
		var ok bool
		if name, ok = a.h.Name(sender); !ok {
			name = a.msg.SenderName
		}
		a.avatar.setLabel(senderName(name))
	}
	a.avatar.set(sender, name)
}

func (a *audioPart) pictureChanged(jid string) { a.avatar.pictureChanged(jid) }

// namesChanged shows the sender's new name; the player goes on.
func (a *audioPart) namesChanged() {
	if md := a.media(); md != nil && md.Voice {
		a.showSender()
	}
}

// Unbind parks the stream (a rebind of the same message takes it back,
// otherwise it is released at the next idle) and forgets the binding.
func (a *audioPart) Unbind() {
	if a.stream != nil {
		a.stream.OnChange(nil)
		a.keep.park(a.key, a.stream)
		a.stream = nil
	}
	if a.bound {
		delete(playerPartsFor(a.h).audio, a)
	}
	a.ov.follow(nil, nil)
	a.bound, a.chat, a.msg, a.key = false, model.Chat{}, model.Message{}, ""
	a.pending, a.failed, a.sawEnd, a.lastFrac = -1, "", false, -1
	a.dragging, a.dragTo = false, -1
	a.showSpeed()
}

// setPlayLabel names the play button for its state (tooltip and
// accessible label).
func (a *audioPart) setPlayLabel(playing bool) {
	label := i18n.T("Play")
	if playing {
		label = i18n.T("Pause")
	}
	if a.play.TooltipText() != label {
		a.play.SetTooltipText(label)
		setAccessibleLabel(a.play, label)
	}
}

// changeValue is a user change of the seek bar: while dragging only the
// knob moves (seek once on release); a key or click seeks at once.
func (a *audioPart) changeValue(v float64) {
	if a.dragging {
		a.dragTo = clampFraction(v)
		return
	}
	a.seekTo(v)
}

// dragStart: a pointer pressed the seek bar.
func (a *audioPart) dragStart() {
	if a.bound {
		a.dragging, a.dragTo = true, -1
	}
}

// dragEnd: the pointer let go; the stream seeks once to the knob.
func (a *audioPart) dragEnd() {
	if !a.dragging {
		return
	}
	to := a.dragTo
	a.dragging, a.dragTo = false, -1
	if to >= 0 {
		a.lastFrac = to
		a.seekTo(to)
	}
}

// adopt makes s the part's stream.
func (a *audioPart) adopt(s *mediaStream) {
	a.stream = s
	a.sawEnd = s.Ended()
	s.OnChange(a.refresh)
	a.showSpeed()
}

var audioSpeeds = []struct {
	rate  float64
	label string
}{{1, "1×"}, {1.5, "1.5×"}, {2, "2×"}}

func (a *audioPart) cycleRate() {
	if a.stream == nil || !a.stream.Playing() {
		return
	}
	next := (a.stream.speed + 1) % len(audioSpeeds)
	if !mediaFileSetRate(a.stream.mf, audioSpeeds[next].rate) {
		return
	}
	a.stream.speed = next
	a.showSpeed()
}

// showSpeed names the speed button after the speed of the stream, which a
// message that changes meanwhile (a reaction) does not touch.
func (a *audioPart) showSpeed() {
	label := audioSpeeds[0].label
	if a.stream != nil {
		label = audioSpeeds[a.stream.speed].label
	}
	a.speed.SetLabel(label)
	setAccessibleLabel(a.speed, i18n.Tf("Playback speed: %s", label))
}

func (a *audioPart) media() *model.Media {
	if !a.bound {
		return nil
	}
	return a.msg.Media
}

// refresh shows the state: download overlay or play/pause, seek position,
// time label, fallback.
func (a *audioPart) refresh() {
	md := a.media()
	if md == nil {
		return
	}
	s := a.stream
	if s != nil && s.Error() != nil {
		log.Printf("audio %s/%s: %v", a.chat.ID, a.msg.ID, s.Error())
		a.failed = s.Path()
		a.stream = nil
		s.Release()
		s = nil
	}
	if s != nil {
		if s.Ended() && !a.sawEnd {
			a.sawEnd = true // back to 0, paused (WhatsApp)
			s.Pause()
			s.Seek(0)
		} else if !s.Ended() {
			a.sawEnd = false
		}
		if a.pending >= 0 && s.Prepared() {
			s.Seek(a.pending)
			a.pending = -1
		}
	}
	ready := md.State == model.MediaReady
	ov, progress := a.ov.state(md)
	if a.ov.job != nil && s != nil && s.Playing() {
		if ov == view.OverlayRetry {
			s.Pause()
		} else {
			ov = view.OverlayNone // a ring would cover the pause button
		}
	}
	a.ov.Set(ov, progress)
	a.play.SetVisible(ready && a.failed == "")
	// The ring of an upload is larger than the button it covers.
	sending := a.ov.uploading()
	a.ctrl.SetMeasureOverlay(a.ov.Root(), !sending || a.ov.ov == view.OverlayRetry)
	a.play.SetSensitive(!sending)
	a.play.SetOpacity(map[bool]float64{true: 0, false: 1}[sending])
	a.open.SetVisible(ready && a.failed != "")
	a.seek.SetVisible(a.failed == "")
	a.time.SetVisible(a.failed == "")
	a.seek.SetSensitive(ready)

	pos, dur, playing := time.Duration(0), md.Duration, false
	if s != nil {
		var sdur time.Duration
		pos, sdur = s.Position()
		if sdur > 0 {
			dur = sdur
		}
		playing = s.Playing()
		if s.Ended() {
			pos = 0
		}
	}
	a.playIcon.SetVisible(!playing)
	a.pauseIcon.SetVisible(playing)
	a.setPlayLabel(playing)
	a.speed.SetVisible(md.Voice && playing)
	a.portrait.SetVisible(md.Voice && !playing)
	frac := 0.0
	if a.pending >= 0 {
		frac = a.pending
	} else if dur > 0 {
		frac = clampFraction(float64(pos) / float64(dur))
	}
	if frac != a.lastFrac && !a.dragging {
		a.lastFrac = frac
		a.seek.SetValue(frac)
	}
	if t := playerLabel(pos, dur, playing); a.time.Text() != t {
		a.time.SetText(t)
	}
}

// withStream runs f with the stream, opening it first (after FetchMedia
// confirmed the file). f does not run when the part was rebound to another
// message meanwhile.
func (a *audioPart) withStream(f func(s *mediaStream)) {
	if a.stream != nil {
		f(a.stream)
		a.refresh()
		return
	}
	md := a.media()
	if md == nil || md.State != model.MediaReady || a.failed != "" {
		return
	}
	a.fetchThen(f)
}

// fetchThen fetches the file (downloading it when needed) and then opens
// the stream and runs f, unless the part shows another message by then.
func (a *audioPart) fetchThen(f func(s *mediaStream)) {
	key := a.key
	open := func(path string) {
		if !a.bound || a.key != key || path == "" {
			return
		}
		if a.stream == nil {
			s := newPlayerStream(path, false, false)
			s.exclusive = true
			a.adopt(s)
			if s.Error() != nil {
				a.refresh()
				return
			}
		}
		f(a.stream)
		a.refresh()
	}
	d := mediaDownloadsFor(a.h)
	if !d.Available() {
		open(a.msg.Media.LocalPath)
		return
	}
	chatID, msgID := a.chat.ID, a.msg.ID
	d.Fetch(chatID, msgID, func(got model.Media, err error) {
		if err != nil {
			if !errors.Is(err, context.Canceled) {
				log.Printf("audio %s/%s: %v", chatID, msgID, err)
			}
			return
		}
		open(got.LocalPath)
	})
}

// toggle plays or pauses (one audio plays at a time).
func (a *audioPart) toggle() {
	if a.stream != nil && a.stream.Playing() {
		a.stream.Pause()
		return
	}
	a.withStream(startPlayback)
}

func startPlayback(s *mediaStream) {
	claimPlayback(s)
	s.Play()
}

// seekTo seeks to frac (user drag); before the stream is prepared the
// position is applied once it is.
func (a *audioPart) seekTo(frac float64) {
	frac = clampFraction(frac)
	a.withStream(func(s *mediaStream) {
		if s.Prepared() {
			s.Seek(frac)
			a.pending = -1
			return
		}
		a.pending = frac
	})
}

// download starts (or retries) the download; a first download plays the
// note once it is ready.
func (a *audioPart) download() {
	md := a.media()
	if md == nil {
		return
	}
	if md.State == model.MediaFailed {
		mediaDownloadsFor(a.h).Retry(a.chat.ID, a.msg.ID)
		return
	}
	a.fetchThen(startPlayback)
}

func (a *audioPart) cancel() {
	if a.bound {
		mediaDownloadsFor(a.h).Cancel(a.chat.ID, a.msg.ID)
	}
}

// openExternally launches the file that could not play here.
func (a *audioPart) openExternally() {
	if a.bound && a.failed != "" {
		launchMediaFile(a.h, a.chat, a.msg, a.failed)
	}
}

// prepareAt opens the stream without playing and seeks to frac
// (screenshot action).
func (a *audioPart) prepareAt(frac float64) { a.seekTo(frac) }
