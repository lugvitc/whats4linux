package backend

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

// Re-sending edits whose outcome is unknown (wave 3). An edit is
// idempotent (same message ID, same text), so one that may or may not
// have reached the server (model.ErrUnconfirmed, see sendNeverLeft) is
// sent once more: at once when the client is connected, else when it
// connects again (onConnected). whatsmeow reports a client as connected
// while its socket object exists, also after the write failed (EPIPE,
// ECONNRESET) or the answer timed out on a half-dead link, so a re-send at
// once can fail before the real reconnect; one that fails that way
// (sendMayHaveLeft, or the client is no longer connected) is queued again
// for the next connection. The re-sends are bounded (editResendAttempts:
// at once, then after the next connection), only while the stored text is
// still the one the edit produced, the message is not deleted and the
// server's edit window is open. A new edit of the
// message, its revocation or deletion cancels it (queued or in flight),
// and Logout drops the in-memory queue and cancels a re-send in flight
// (op). A persisted intent is reloaded on the next open of this account.

// editResendTimeout bounds one re-send (like the UI's edit save); a
// variable so tests can lower it.
var editResendTimeout = 3 * time.Minute

// editResendAttempts caps the re-sends of one edit: the first (at once or
// at the next connection) and one more after the next connection when the
// first failed on the link.
const editResendAttempts = 2

type editResendsKey struct{}

// editResends is the per-session queue of edits to send again.
type editResends struct {
	mu      sync.Mutex
	queued  map[string]queuedEdit // editKey → the edit to send again
	running map[string]*resendRun // editKey → the re-send in flight
}

// queuedEdit is an edit to send again.
type queuedEdit struct {
	chat     types.JID
	id       string
	text     string         // the text the edit produced
	msg      *waE2E.Message // the edit as sent (send mutators applied)
	payload  []byte
	oldText  string
	entities []model.Entity
	restored bool // startup showed the original text until this edit is confirmed
	// attempts is how many re-sends were started (editResendAttempts).
	attempts int
}

// loadPendingEdits restores the last confirmed local text, then queues the
// persisted edit for the next connection. It runs before the UI reads chats.
func (b *Backend) loadPendingEdits() {
	pending, err := b.st().PendingEdits()
	if err != nil {
		b.log.Warnf("load pending edits: %v", err)
		return
	}
	r := b.editResends()
	for _, p := range pending {
		m, err := b.st().Message(p.ChatID, p.ID)
		if err != nil || m.Deleted || m.Text != p.NewText {
			b.warnIf(b.st().ClearPendingEdit(p.ChatID, p.ID, p.Payload), "clear obsolete edit", m)
			continue
		}
		restored, err := b.st().RestoreText(p.ChatID, p.ID, p.NewText, p.OriginalText, p.OriginalEntities, p.OriginalEdited)
		if err != nil {
			b.log.Warnf("restore interrupted edit %s/%s: %v", p.ChatID, p.ID, err)
			continue
		}
		if !restored {
			b.warnIf(b.st().ClearPendingEdit(p.ChatID, p.ID, p.Payload), "clear obsolete edit", m)
			continue
		}
		if b.serverNow().Sub(m.At) >= editServerWindow {
			b.warnIf(b.st().ClearPendingEdit(p.ChatID, p.ID, p.Payload), "clear expired edit", m)
			continue
		}
		chat, err := types.ParseJID(p.ChatID)
		if err != nil {
			b.log.Warnf("pending edit chat %s: %v", p.ChatID, err)
			b.warnIf(b.st().ClearPendingEdit(p.ChatID, p.ID, p.Payload), "clear invalid edit", m)
			continue
		}
		msg := new(waE2E.Message)
		if err := proto.Unmarshal(p.Payload, msg); err != nil {
			b.log.Warnf("pending edit %s/%s: %v", p.ChatID, p.ID, err)
			b.warnIf(b.st().ClearPendingEdit(p.ChatID, p.ID, p.Payload), "clear invalid edit", m)
			continue
		}
		r.mu.Lock()
		r.queued[editKey(p.ChatID, p.ID)] = queuedEdit{chat: chat, id: p.ID, text: p.NewText, msg: msg,
			payload: p.Payload, oldText: p.OriginalText, entities: p.NewEntities, restored: true}
		r.mu.Unlock()
	}
	r.mu.Lock()
	hasQueued := len(r.queued) > 0
	r.mu.Unlock()
	if connected(b.client()) && hasQueued {
		b.startBackground(b.resendEdits)
	}
}

// resendRun is a re-send in flight of e; cancel ends its send.
type resendRun struct {
	cancel context.CancelFunc
	e      queuedEdit // attempts counts this re-send
}

func editKey(chat, id string) string { return chat + "/" + id }

// editResends is the current session's re-send queue.
func (b *Backend) editResends() *editResends {
	return sessionValue(b.cur(), editResendsKey{}, func() *editResends {
		return &editResends{queued: map[string]queuedEdit{}, running: map[string]*resendRun{}}
	})
}

// cancelEditResend drops the queued re-send of message id of chat and
// cancels one in flight. It returns the dropped edit (the queued one, else
// the one in flight; ok false when there was none), so an edit that never
// left and puts the dropped edit's text back can queue it again.
func (b *Backend) cancelEditResend(chat, id string) (dropped queuedEdit, ok bool) {
	r := b.editResends()
	k := editKey(chat, id)
	r.mu.Lock()
	defer r.mu.Unlock()
	if run := r.running[k]; run != nil {
		run.cancel()
		delete(r.running, k)
		dropped, ok = run.e, true
	}
	if e, queued := r.queued[k]; queued {
		delete(r.queued, k)
		dropped, ok = e, true
	}
	return dropped, ok
}

// queueEditResend queues e (replacing an earlier one of the same message)
// and, when the client is connected, sends the queue in the background at
// once; otherwise the next connection does (onConnected).
func (b *Backend) queueEditResend(e queuedEdit) {
	e.msg = proto.Clone(e.msg).(*waE2E.Message)
	r := b.editResends()
	r.mu.Lock()
	r.queued[editKey(e.chat.String(), e.id)] = e
	r.mu.Unlock()
	if connected(b.client()) {
		b.startBackground(b.resendEdits)
	}
}

// resendEdits sends every queued edit once, in turn. Network and disk I/O.
func (b *Backend) resendEdits() {
	r := b.editResends()
	r.mu.Lock()
	batch := r.queued
	r.queued = map[string]queuedEdit{}
	r.mu.Unlock()
	for _, e := range batch {
		b.resendEdit(r, e)
	}
}

// resendEdit sends e again unless the stored message moved on (another
// text, deleted, gone, or past the server's edit window). The send is
// registered as running, so cancelEditResend can stop it; the outcome is
// only logged (IDs, never the text).
func (b *Backend) resendEdit(r *editResends, e queuedEdit) {
	ctx, done, err := b.op(b.ctx)
	if err != nil {
		return
	}
	defer done()
	ctx, cancel := context.WithTimeout(ctx, editResendTimeout)
	defer cancel()
	chat, k := e.chat.String(), editKey(e.chat.String(), e.id)
	e.attempts++
	run := &resendRun{cancel: cancel, e: e}
	r.mu.Lock()
	r.running[k] = run
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		if r.running[k] == run {
			delete(r.running, k)
		}
		r.mu.Unlock()
	}()
	m, err := b.st().Message(chat, e.id)
	if err != nil || m.Deleted || m.Text != e.text && (!e.restored || m.Text != e.oldText) {
		b.clearPendingEdit(e)
		return
	}
	if b.serverNow().Sub(m.At) >= editServerWindow {
		b.restorePendingEdit(e)
		return
	}
	if _, err := b.sendMutated(ctx, e.chat, e.msg, whatsmeow.SendRequestExtra{}); err != nil {
		b.log.Warnf("edit %s/%s: re-send failed: %v", chat, e.id, err)
		if !sendMayHaveLeft(err) && connected(b.client()) && ctx.Err() == nil {
			b.restorePendingEdit(e)
			return
		}
		b.requeueEditResend(ctx, r, k, run, e, err)
		return
	}
	if e.restored && m.Text == e.oldText {
		if err := b.st().EditMessage(chat, e.id, e.text, e.entities); err != nil {
			b.log.Warnf("store re-sent edit %s/%s: %v", chat, e.id, err)
			return
		}
		b.publishEdited(chat, e.id)
	}
	b.clearPendingEdit(e)
	b.log.Infof("edit %s/%s: re-sent after an unconfirmed send", chat, e.id)
}

func (b *Backend) clearPendingEdit(e queuedEdit) {
	if len(e.payload) > 0 {
		b.warnIf(b.st().ClearPendingEdit(e.chat.String(), e.id, e.payload), "clear pending edit", model.Message{ChatID: e.chat.String(), ID: e.id})
	}
}

func (b *Backend) restorePendingEdit(e queuedEdit) {
	p, err := b.st().PendingEdit(e.chat.String(), e.id)
	if err != nil || !bytes.Equal(p.Payload, e.payload) {
		return
	}
	if restored, err := b.st().RestoreText(p.ChatID, p.ID, p.NewText, p.OriginalText, p.OriginalEntities, p.OriginalEdited); err == nil && restored {
		b.publishEdited(p.ChatID, p.ID)
	} else if err != nil {
		b.log.Warnf("restore expired edit %s/%s: %v", p.ChatID, p.ID, err)
		return
	}
	b.clearPendingEdit(e)
}

// requeueEditResend queues e (whose re-send run with ctx failed with err)
// for the next connection when the failure may be the link's
// (sendMayHaveLeft, or the client is no longer connected) and attempts
// remain. A cancelled re-send (a new edit, revoke or deletion of the
// message) is not queued again: under r.mu it must still be the running
// one of k (cancelEditResend removes it under the same lock), whatever its
// ctx error (one whose deadline passed first stays DeadlineExceeded after
// the cancel), and nothing may be queued for k already (an entry there is
// newer: a new edit queues its own only after cancelling this run). Nor
// one cancelled by Logout (context.Canceled).
func (b *Backend) requeueEditResend(ctx context.Context, r *editResends, k string, run *resendRun, e queuedEdit, err error) {
	if e.attempts >= editResendAttempts || !sendMayHaveLeft(err) && connected(b.client()) {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if errors.Is(ctx.Err(), context.Canceled) || r.running[k] != run {
		return
	}
	if _, newer := r.queued[k]; newer {
		return
	}
	r.queued[k] = e
	b.log.Infof("edit %s/%s: re-send queued for the next connection", e.chat, e.id)
}
