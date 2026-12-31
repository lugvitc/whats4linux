package gtkui

import (
	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// The card's lines about the speaker and the microphone of a call; that no
// microphone works says callMicLine.
func init() {
	registerCallLine(CallLine{ID: "speaker-error", Order: 10, Text: callSpeakerText})
	registerCallLine(CallLine{ID: "device-lost", Order: 11, Text: callLostText})
}

func callSpeakerText(_ *Host, c model.Call) (text string, warn bool) {
	if !c.SpeakerError {
		return "", false
	}
	return i18n.T("No speaker works: you can't hear the others"), true
}

// callLostText is about devices that went away while others took over. Both at
// once are a headset.
func callLostText(_ *Host, c model.Call) (text string, warn bool) {
	input, output := c.InputLost && !c.MicError, c.OutputLost && !c.SpeakerError
	switch {
	case input && output:
		return i18n.T("Your headset went away. Using the system's default."), false
	case input:
		return i18n.T("Your microphone went away. Using the system's default."), false
	case output:
		return i18n.T("Your speaker went away. Using the system's default."), false
	}
	return "", false
}
