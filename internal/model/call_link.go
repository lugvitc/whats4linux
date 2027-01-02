package model

import (
	"errors"
	"regexp"
)

// Why a call link that WhatsApp knows cannot be used. The other errors of
// CallLinkService are ErrCallLinkInvalid, ErrOffline and ErrNotAllowed (another
// call goes on).
var (
	ErrCallFull        = errors.New("the call is full")
	ErrCallLinkRefused = errors.New("WhatsApp refused the call link")
	ErrCallLinkOver    = errors.New("the call of this link is over")
	// ErrCallUnclear (AdmitToCall): WhatsApp did not say whether it was done.
	// Asking again is up to the user, who sees in Call.Waiting who still waits.
	ErrCallUnclear = errors.New("WhatsApp did not confirm this")
)

// CallEndNotLetIn (Call.EndReason): we waited to be let into a call, and
// somebody in it declined, or it ended.
const CallEndNotLetIn = "not_let_in"

// CallLink is a call link taken apart.
type CallLink struct {
	Token string
	Video bool
}

const callLinkHost = "https://call.whatsapp.com/"

// The length is the only one that WhatsApp itself accepts.
var callLinkURL = regexp.MustCompile(`^https://call\.whatsapp\.com/(voice|video)/([A-Za-z0-9_-]{22})$`)

// ParseCallLink takes a link apart that somebody else wrote. Whatever is not
// exactly a call link is ErrCallLinkInvalid, and must not get to WhatsApp.
func ParseCallLink(raw string) (CallLink, error) {
	m := callLinkURL.FindStringSubmatch(raw)
	if m == nil {
		return CallLink{}, ErrCallLinkInvalid
	}
	return CallLink{Token: m[2], Video: m[1] == "video"}, nil
}

// ValidCallLink reports whether raw is a call link, as ParseCallLink takes it.
func ValidCallLink(raw string) bool {
	_, err := ParseCallLink(raw)
	return err == nil
}

// URL is the link as WhatsApp's own apps write it.
func (l CallLink) URL() string {
	kind := "voice/"
	if l.Video {
		kind = "video/"
	}
	return callLinkHost + kind + l.Token
}
