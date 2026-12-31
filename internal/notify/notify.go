// Package notify shows native desktop notifications (toasts with actions)
// on Windows, where GNotification has no backend. Elsewhere New returns nil
// and the GTK UI keeps using GNotification.
package notify

import (
	"net/url"
	"strings"
)

// Kind is what activating a toast asks the app to do.
type Kind string

const (
	Open        Kind = "open"        // present the app on the chat
	Reply       Kind = "reply"       // send Text to the chat
	AcceptCall  Kind = "call-answer" // answer CallID
	DeclineCall Kind = "call-reject" // decline CallID
	JoinCall    Kind = "call-join"   // join CallID, which does not ring

	CallBack      Kind = "call-back"       // call the chat
	CallBackVideo Kind = "call-back-video" // the same with video
)

// Action is one activation of a toast.
type Action struct {
	Kind      Kind
	Session   string // Options.Session of the toast
	ChatID    string
	MessageID string
	CallID    string
	Text      string // Reply: the text typed into the toast
}

// Options describes one toast. Title and Body are already sanitized by the
// caller.
type Options struct {
	ID         string // names the toast for Withdraw
	Session    string // returned with the activation: toasts outlive the process and the account
	Title      string
	Body       string
	AvatarPath string // chat picture, "" for none
	ChatID     string
	MessageID  string
	CallID     string // ringing call: Answer and Decline instead of Open and Reply
	Join       bool   // that call is a voice chat: Join instead of Answer
	Quiet      bool   // that call does not ring: only a button to join it, if any
	Take       string // the label instead of Answer, "" for that
	Reply      bool   // message: offer the reply input
	CallBack   Kind   // missed call: offer CallBack or CallBackVideo, "" for neither
}

// Toaster shows toasts. Its methods may be called from any goroutine and,
// except Close, return at once: one worker thread talks to the system.
type Toaster interface {
	// SetHandler installs h for activations; it runs on a system thread.
	// nil drops them.
	SetHandler(h func(Action))
	Show(o Options)
	// Withdraw takes back the toasts shown as id.
	Withdraw(id string)
	// Close drops the handler, takes back every toast and waits a moment
	// for that to happen. Later calls do nothing.
	Close()
}

// activationArgs encodes a for a toast launch/arguments attribute.
func activationArgs(a Action) string {
	v := url.Values{}
	v.Set("action", string(a.Kind))
	for key, value := range map[string]string{
		"session": a.Session, "chat": a.ChatID, "msg": a.MessageID, "call": a.CallID,
	} {
		if value != "" {
			v.Set(key, value)
		}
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
		Session:   v.Get("session"),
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
	case CallBack, CallBackVideo:
		return a, a.ChatID != ""
	case AcceptCall, DeclineCall, JoinCall:
		return a, a.CallID != ""
	}
	return Action{}, false
}
