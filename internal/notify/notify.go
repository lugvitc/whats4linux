// Package notify shows native desktop notifications on Windows as toasts
// (with actions), and does nothing elsewhere: the GTK UI keeps using
// GNotification on the desktops that have a backend for it.
package notify

import (
	"net/url"
	"strings"
)

// Kind is what activating a notification asks the app to do.
type Kind string

const (
	Open        Kind = "open"         // present the app on the chat
	Reply       Kind = "reply"        // send Text to the chat
	AcceptCall  Kind = "call-answer"  // answer CallID
	DeclineCall Kind = "call-reject" // decline CallID
)

// Action is one activation of a notification.
type Action struct {
	Kind      Kind
	ChatID    string
	MessageID string
	CallID    string
	Text      string // Reply: the text typed into the toast
}

// Options describes one notification. Title and Body are already sanitized
// by the caller.
type Options struct {
	AppID      string // Windows AppUserModelID
	IconPath   string // the app's own icon (Action Center identity)
	Title      string
	Body       string
	AvatarPath string // chat picture, "" for none
	ChatID     string
	MessageID  string
	CallID     string // ringing call: Answer/Decline instead of Open/Reply
	Actions    bool   // message: Open/Reply buttons and the reply input
}

// actionHandler receives activations; it may run on any thread.
var actionHandler func(Action)

// SetActionHandler installs h, called on every activation.
func SetActionHandler(h func(Action)) { actionHandler = h }

// dispatch delivers a to the installed handler.
func dispatch(a Action) {
	if h := actionHandler; h != nil {
		h(a)
	}
}

// activationArgs encodes a for a toast launch/arguments attribute.
func activationArgs(a Action) string {
	v := url.Values{}
	v.Set("action", string(a.Kind))
	if a.ChatID != "" {
		v.Set("chat", a.ChatID)
	}
	if a.MessageID != "" {
		v.Set("msg", a.MessageID)
	}
	if a.CallID != "" {
		v.Set("call", a.CallID)
	}
	return v.Encode()
}

// parseActivation decodes toast activation arguments (and the reply text the
// toast collected) into an Action; ok is false for an unknown action or a
// missing target.
func parseActivation(args, replyText string) (Action, bool) {
	v, err := url.ParseQuery(args)
	if err != nil {
		return Action{}, false
	}
	a := Action{
		Kind:      Kind(v.Get("action")),
		ChatID:    v.Get("chat"),
		MessageID: v.Get("msg"),
		CallID:    v.Get("call"),
	}
	switch a.Kind {
	case Open:
		return a, a.ChatID != ""
	case Reply:
		a.Text = strings.TrimSpace(replyText)
		return a, a.ChatID != "" && a.Text != ""
	case AcceptCall, DeclineCall:
		return a, a.CallID != ""
	}
	return Action{}, false
}
