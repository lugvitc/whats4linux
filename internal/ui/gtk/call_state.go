package gtkui

// Voice call state helpers (M6 T5, React CallOverlay.tsx and
// useActiveCall): what the call overlay shows, which buttons it offers,
// the audio device rows, and when an incoming call rings or notifies.
// Pure functions.

import (
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// callVisible reports whether the overlay shows c (any state but idle).
func callVisible(c model.Call) bool {
	return c.State != "" && c.State != model.CallStateIdle
}

// callRinging reports whether c is an incoming call ringing us.
func callRinging(c model.Call) bool {
	return c.State == model.CallStateRinging && c.Direction == model.CallIncoming
}

// callInProgress reports whether c still runs (visible and not ended): a
// new call cannot start meanwhile.
func callInProgress(c model.Call) bool {
	return callVisible(c) && c.State != model.CallStateEnded
}

// callStatusText is the overlay's status line: "Incoming call" while an
// incoming call rings, else the state's name (an unknown state is shown
// with "_" as spaces, capitalised, like React).
func callStatusText(c model.Call) string {
	if s := callGroupStatus(c); s != "" {
		return s
	}
	if callRinging(c) {
		if c.Video {
			return i18n.T("Incoming video call")
		}
		return i18n.T("Incoming call")
	}
	switch c.State {
	case model.CallStateCalling:
		return i18n.T("Calling")
	case model.CallStateRinging:
		return i18n.T("Ringing")
	case model.CallStateConnecting:
		return i18n.T("Connecting")
	case model.CallStateActive:
		return i18n.T("Active")
	case model.CallStateEnded:
		return i18n.T("Ended")
	case model.CallStateWaitingRoom:
		return i18n.T("Waiting to be let in")
	}
	s := strings.ReplaceAll(c.State, "_", " ")
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 {
		return ""
	}
	return string(unicode.ToUpper(r)) + s[n:]
}

// callDisplayName names the other party: the chat's name, else the name
// the call carries, else "+<digits>" of a phone-number JID, else
// "Unknown". A group call is named after its group, else after all who are in
// it.
func callDisplayName(c model.Call, chatName string) string {
	if g := c.Group; g != nil {
		if g.Link {
			return callLinkName(c, chatName)
		}
		c.Group = nil
		if g.JID == "" {
			name := callDisplayName(c, chatName)
			c.Group = g
			return callWithOthers(c, name)
		}
		c.PeerJID, c.ChatJID = "", "" // the caller's number is not its name
		if strings.TrimSpace(chatName) == "" && strings.TrimSpace(c.Name) == "" {
			if g.VoiceChat {
				return i18n.T("Voice chat")
			}
			return i18n.T("Group call")
		}
	}
	if s := strings.TrimSpace(chatName); s != "" {
		return s
	}
	if s := strings.TrimSpace(c.Name); s != "" {
		return s
	}
	for _, jid := range []string{c.PeerJID, c.ChatJID} {
		if d, ok := callPhoneDigits(jid); ok {
			return "+" + d
		}
	}
	return i18n.T("Unknown")
}

// callPhoneDigits is the phone number of a phone-number user JID
// ("<digits>[:device]@s.whatsapp.net", 5..15 digits).
func callPhoneDigits(jid string) (string, bool) {
	user, server, ok := strings.Cut(jid, "@")
	if !ok || server != "s.whatsapp.net" {
		return "", false
	}
	user, _, _ = strings.Cut(user, ":")
	if len(user) < 5 || len(user) > 15 {
		return "", false
	}
	for _, r := range user {
		if r < '0' || r > '9' {
			return "", false
		}
	}
	return user, true
}

// callSameUser reports whether JIDs a and b name the same user (device
// suffixes ignored).
func callSameUser(a, b string) bool {
	split := func(j string) (string, string) {
		user, server, _ := strings.Cut(j, "@")
		user, _, _ = strings.Cut(user, ":")
		return user, server
	}
	ua, sa := split(a)
	ub, sb := split(b)
	return ua != "" && ua == ub && sa == sb
}

// callButton is one of the overlay's action buttons.
type callButton int

const (
	callAnswer callButton = iota
	callReject
	callHangUp
	callAnswerSecond // Call.Second (call_waiting.go)
	callRejectSecond
)

// callButtons lists the overlay's buttons: Answer and Reject while an
// incoming call rings, none once it ended (or without a call), else Hang
// up.
func callButtons(c model.Call) []callButton {
	switch {
	case callRinging(c):
		return []callButton{callAnswer, callReject}
	case !callInProgress(c):
		return nil
	}
	return []callButton{callHangUp}
}

// callMuteVisible reports whether the overlay offers the mute button: a
// call that has been answered/placed and has not ended.
func callMuteVisible(c model.Call) bool {
	return callInProgress(c) && !callRinging(c)
}

// callMuteLabel is the mute button's label for c.
func callMuteLabel(c model.Call) string {
	if c.Muted {
		return i18n.T("Unmute")
	}
	return i18n.T("Mute")
}

// callHasVideo reports whether c's video area shows: a video call that
// has been answered or is being connected.
func callHasVideo(c model.Call) bool {
	return c.Video && (c.State == model.CallStateConnecting || c.State == model.CallStateActive)
}

// callDeviceRow is one entry of an audio device list.
type callDeviceRow struct {
	ID, Label string
	Active    bool
}

// callDeviceRows is a device list as shown: "System default" (ID "")
// first, then each device once, in order; exactly one row is active (the
// selected one, else the default). Names are made single-line, valid
// UTF-8; a blank name reads "Unknown device".
func callDeviceRows(list []model.AudioDevice, selected string) []callDeviceRow {
	rows := []callDeviceRow{{ID: "", Label: i18n.T("System default")}}
	seen := map[string]bool{"": true}
	for _, d := range list {
		if seen[d.ID] {
			continue
		}
		seen[d.ID] = true
		label := strings.Join(strings.Fields(strings.ToValidUTF8(d.Name, "�")), " ")
		if label == "" {
			label = i18n.T("Unknown device")
		}
		rows = append(rows, callDeviceRow{ID: d.ID, Label: label})
	}
	active := 0
	for i, r := range rows {
		if r.ID == selected {
			active = i
		}
	}
	rows[active].Active = true
	return rows
}

// callShouldNotify reports whether c deserves a desktop notification: an
// incoming call rings, call notifications are on and the window is not
// in front of the user.
func callShouldNotify(c model.Call, s model.Settings, windowActive bool) bool {
	return callRinging(c) && s.CallNotifications && !windowActive
}

// callShouldRing reports whether the ringtone plays for c.
func callShouldRing(c model.Call, s model.Settings) bool {
	return callRinging(c) && s.IncomingCallSounds
}

// callDurationText formats an active call's duration: "m:ss", or
// "h:mm:ss" from one hour.
func callDurationText(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	s := int64(d / time.Second)
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s%3600/60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}
