package gtkui

import (
	"reflect"
	"strings"
	"sync/atomic"

	"github.com/lugvitc/whats4linux/internal/model"
)

// The composer's send flow: registered interceptors first (an attachment
// upload with its caption), then the default text send with the
// accessories' options (a reply's quote).
//
//   - Interceptor handled, or default send with options: the send is
//     pending for its chat until it ends. While that chat is open the
//     composer is held (text read-only, Send and attach disabled), also
//     after switching away and back. Success clears the composer only if
//     that chat is open and its text still is the sent text (or deletes
//     the chat's stored draft only if it still is the sent text), and
//     tells the option sources (Sent) only if their options are still the
//     snapshot that was sent. Failure only releases the hold.
//   - Default send without options: the text clears at once (M2); a
//     rejected send restores it as a draft.

// pendingSend is a held send in flight for one chat.
type pendingSend struct {
	chatID, text string
	opts         model.SendOptions
}

// submit is the composer's onSend. Main thread.
func (v *ChatView) submit(text string) sendOutcome {
	id := v.ctl.chatID()
	if id == "" || v.pending[id] != nil {
		return sendRejected
	}
	h := v.c.host()
	req := SendRequest{ChatID: id, Text: text, Opts: mergeSendOptions(id, v.input.acc.sources)}
	for _, si := range extensions.interceptors {
		hs := &heldSend{v: v, p: &pendingSend{chatID: id, text: text, opts: req.Opts}}
		handled := false
		safeCall("send interceptor", func() { handled = si.f(h, req, hs.done()) })
		if handled {
			v.beginPending(hs.p)
			hs.start()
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
	p := &pendingSend{chatID: id, text: text, opts: req.Opts}
	v.beginPending(p)
	if !v.ctl.sendWith(text, req.Opts, func(sent bool) { v.finishSend(p, sent) }) {
		v.finishSend(p, false)
		return sendRejected
	}
	return sendHeld
}

// beginPending records p and holds the composer (its chat is open).
func (v *ChatView) beginPending(p *pendingSend) {
	if v.pending == nil {
		v.pending = map[string]*pendingSend{}
	}
	v.pending[p.chatID] = p
	v.input.setHeld(true)
}

// heldSend connects an interceptor's done to its pending send.
type heldSend struct {
	v      *ChatView
	p      *pendingSend
	ready  bool  // the pending send was recorded (the interceptor returned)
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

// start marks the pending send recorded; a done that already ran applies
// now.
func (hs *heldSend) start() {
	hs.ready = true
	if hs.result != nil {
		hs.v.finishSend(hs.p, *hs.result)
	}
}

func (hs *heldSend) finish(sent bool) {
	if !hs.ready {
		hs.result = &sent
		return
	}
	hs.v.finishSend(hs.p, sent)
}

// finishSend ends pending send p (see the flow above). A send that is no
// longer the chat's pending one (logout meanwhile) changes nothing.
func (v *ChatView) finishSend(p *pendingSend, sent bool) {
	if v.pending[p.chatID] != p {
		return
	}
	delete(v.pending, p.chatID)
	if v.ctl.chatID() == p.chatID {
		v.input.setHeld(false)
		if sent && v.input.text() == p.text {
			v.input.typing.stop()
			v.input.setText("")
		}
	} else if sent && v.drafts[p.chatID] == p.text {
		delete(v.drafts, p.chatID)
	}
	if sent && reflect.DeepEqual(mergeSendOptions(p.chatID, v.input.acc.sources), p.opts) {
		for _, s := range v.input.acc.sources {
			s.Sent(p.chatID)
		}
	}
}

// heldFor re-applies the hold when chatID's composer is shown again.
func (v *ChatView) heldFor(chatID string) { v.input.setHeld(v.pending[chatID] != nil) }

// sendOptionsOf is Host.SendOptions for a view.
func (v *ChatView) sendOptionsOf(chatID string) model.SendOptions {
	return mergeSendOptions(chatID, v.input.acc.sources)
}
