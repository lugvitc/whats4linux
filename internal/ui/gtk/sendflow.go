package gtkui

import (
	"strings"
	"sync/atomic"

	"github.com/lugvitc/whats4linux/internal/model"
)

// The composer's send flow: registered interceptors first (an attachment
// upload with its caption), then the default text send with the
// accessories' options (a reply's quote).
//
//   - Interceptor handled: the composer is held (text read-only, Send
//     disabled) until done; done(true) clears the text and tells the
//     option sources (MarkSent); done(false) only releases.
//   - Default send with options: held the same way until the backend
//     answers, so a second send cannot reuse (or lose) the snapshot of
//     the options; success clears the text and calls MarkSent, failure
//     keeps text and options.
//   - Default send without options: the text clears at once (M2); a
//     rejected send restores it as a draft.

// submit is the composer's onSend. Main thread.
func (v *ChatView) submit(text string) sendOutcome {
	id := v.ctl.chatID()
	if id == "" {
		return sendRejected
	}
	h := v.c.host()
	req := SendRequest{ChatID: id, Text: text, Opts: mergeSendOptions(id, v.input.acc.sources)}
	for _, si := range extensions.interceptors {
		hs := &heldSend{v: v, chatID: id}
		handled := false
		safeCall("send interceptor", func() { handled = si.f(h, req, hs.done()) })
		if handled {
			hs.start(v.input.hold())
			return sendHeld
		}
	}
	if strings.TrimSpace(text) == "" {
		return sendRejected
	}
	if req.Opts.IsZero() {
		if !v.ctl.sendWith(text, req.Opts, nil) {
			return sendRejected
		}
		return sendCleared
	}
	token := v.input.hold()
	if !v.ctl.sendWith(text, req.Opts, func(sent bool) { v.finishSend(id, token, sent) }) {
		v.input.release(token, false)
		return sendRejected
	}
	return sendHeld
}

// heldSend is an intercepted send holding the composer.
type heldSend struct {
	v      *ChatView
	chatID string
	token  int
	ready  bool  // the hold was taken (the interceptor returned)
	result *bool // done ran before that
	once   atomic.Bool
}

// done is the interceptor's callback: idempotent, safe from any
// goroutine (it posts to the main thread).
func (hs *heldSend) done() func(sent bool) {
	return func(sent bool) {
		if !hs.once.CompareAndSwap(false, true) {
			return
		}
		run := func() { hs.finish(sent) }
		if post := hs.v.c.Post; post != nil {
			post(run)
		} else {
			run()
		}
	}
}

// start records the hold; a done that already ran applies now.
func (hs *heldSend) start(token int) {
	hs.token, hs.ready = token, true
	if hs.result != nil {
		hs.v.finishSend(hs.chatID, hs.token, *hs.result)
	}
}

func (hs *heldSend) finish(sent bool) {
	if !hs.ready {
		hs.result = &sent
		return
	}
	hs.v.finishSend(hs.chatID, hs.token, sent)
}

// finishSend ends a held send of chatID: success clears the text (or the
// draft kept for chatID when another chat is open now) and tells the
// option sources; failure only re-enables Send.
func (v *ChatView) finishSend(chatID string, token int, sent bool) {
	if v.ctl.chatID() == chatID {
		v.input.release(token, sent)
	} else if sent {
		delete(v.drafts, chatID)
	}
	if sent {
		for _, s := range v.input.acc.sources {
			s.Sent(chatID)
		}
	}
}

// sendOptionsOf is Host.SendOptions for a view.
func (v *ChatView) sendOptionsOf(chatID string) model.SendOptions {
	return mergeSendOptions(chatID, v.input.acc.sources)
}
