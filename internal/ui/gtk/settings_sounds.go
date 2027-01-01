package gtkui

// Message sounds (React NotificationsSettingsScreen.tsx "Incoming sounds"
// and "Outgoing sounds"): the incoming chime plays for every message the
// backend announces (EventNotify, notify.go; the banner itself follows
// "Message notifications"), the outgoing blip once the server accepted a
// message we sent (EventMessageStatus with StatusSent, which only our own
// sends produce: text, attachments, polls and contact cards). Both follow the
// settings live, are throttled to one per second per kind, and stay silent
// while the desktop is in do-not-disturb mode. The player is T5's
// (call_sound.go): one stream per kind, reused while chimes follow each
// other and released soon after the last one.

import (
	"time"

	"github.com/diamondburned/gotk4/pkg/gio/v2"

	"github.com/lugvitc/whats4linux/internal/model"
)

func init() { registerEventHandler(model.EventMessageStatus, "outgoing-sound", outgoingSound) }

// notifyPrefInterval is the shortest gap between two sounds of a kind: a
// burst of messages (or an offline sync's summaries) chimes once.
const notifyPrefInterval = time.Second

// notifyPrefThrottle lets a sound kind through at most once per
// notifyPrefInterval. Main thread only (the zero value is ready).
type notifyPrefThrottle struct {
	last map[soundKind]time.Time
}

// allow reports whether k may play at now, and records it when it may.
// A clock that went backwards lets the sound through.
func (t *notifyPrefThrottle) allow(k soundKind, now time.Time) bool {
	if last, ok := t.last[k]; ok && !now.Before(last) && now.Sub(last) < notifyPrefInterval {
		return false
	}
	if t.last == nil {
		t.last = map[soundKind]time.Time{}
	}
	t.last[k] = now
	return true
}

// Seams (tests replace them).
var (
	notifyPrefPlay = playSound // plays a sound once
	notifyPrefNow  = time.Now
	notifyPrefDND  = notifyPrefDesktopDND
)

var notifyPrefSounds notifyPrefThrottle

// notifyPrefSound plays k (soundIncoming or soundOutgoing) unless it
// played less than a second ago or the desktop is in do-not-disturb
// mode. The caller checks the setting. Main thread.
func notifyPrefSound(h *Host, k soundKind) {
	if soundsMuted(h) || notifyPrefDND() || !notifyPrefSounds.allow(k, notifyPrefNow()) {
		return
	}
	kind, path := selectedSound(h.Prefs(), k)
	notifyPrefPlay(h, kind, path)
}

// The built-in sounds by their names in the settings. SoundPresetClassic, and a
// name that is not here, is the sound that is asked for itself.
var (
	soundRings = map[string]soundKind{
		model.SoundPresetPhone:      soundRingPhone,
		model.SoundPresetPhoneQuiet: soundRingPhoneQuiet,
		model.SoundPresetPhoneLow:   soundRingPhoneLow,
		model.SoundPresetPhoneLoud:  soundRingPhoneLoud,
		model.SoundPresetPhoneBooth: soundRingPhoneBooth,
	}
	soundMessages = map[string]soundKind{
		model.SoundPresetSoft:         soundIncomingSoft,
		model.SoundPresetSingleChime:  soundIncomingSingleChime,
		model.SoundPresetConfirmation: soundIncomingConfirmation,
		model.SoundPresetBong:         soundIncomingBong,
	}
)

// selectedSound is what the user chose to hear for k (soundRing or
// soundIncoming; any other sound is itself), with the path when it is a file of
// theirs.
func selectedSound(s model.Settings, k soundKind) (soundKind, string) {
	name, file, own, built := "", "", k, map[string]soundKind(nil)
	switch k {
	case soundRing:
		name, file, own, built = s.IncomingCallRingtone, s.IncomingCallSoundFile, soundRingCustom, soundRings
	case soundIncoming:
		name, file, own, built = s.IncomingMessageSound, s.IncomingMessageSoundFile, soundIncomingCustom, soundMessages
	}
	if name == model.SoundPresetCustom && file != "" {
		return own, customSoundPath(file)
	}
	if b, ok := built[name]; ok {
		return b, ""
	}
	return k, ""
}

// notifyPrefGNOME is GNOME's notification settings (nil when the schema
// is not installed); looked up once.
var (
	notifyPrefGNOME       *gio.Settings
	notifyPrefGNOMELooked bool
)

// notifyPrefDesktopDND reports GNOME's do-not-disturb switch
// (org.gnome.desktop.notifications show-banners off). Other desktops have
// no common setting: they never count as do-not-disturb here (their
// notification daemons still hide the banners). Main thread.
func notifyPrefDesktopDND() bool {
	if !notifyPrefGNOMELooked {
		notifyPrefGNOMELooked = true
		const schema = "org.gnome.desktop.notifications"
		if src := gio.SettingsSchemaSourceGetDefault(); src != nil {
			if s := src.Lookup(schema, true); s != nil && s.HasKey("show-banners") {
				notifyPrefGNOME = gio.NewSettings(schema)
			}
		}
	}
	return notifyPrefGNOME != nil && !notifyPrefGNOME.Boolean("show-banners")
}

// outgoingSound plays the outgoing sound for a message the server
// accepted (ev.NewStatus == StatusSent) when "Outgoing sounds" is on.
// Delivery and read ticks, and failures, stay silent. Main thread.
func outgoingSound(h *Host, ev model.Event) {
	if ev.NewStatus == model.StatusSent && len(ev.MessageIDs) > 0 && h.Prefs().OutgoingSounds {
		notifyPrefSound(h, soundOutgoing)
	}
}
