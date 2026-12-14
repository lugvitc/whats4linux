package backend

import (
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// Typed hooks for the milestone files (M3, M6), next to registerEventHook.
// Rules shared by all of them:
//   - Register from init() only (a milestone's own file); registering nil
//     panics. Hooks run in registration order.
//   - The registry is snapshotted under hookMu (read-held only while
//     copying), so a hook may itself read the registries.
//   - A panicking hook is recovered and logged with Errorf; the remaining
//     hooks and the built-in path still run.
//   - The thread context is documented per hook. None of them may call
//     Logout or Close; hooks on whatsmeow's event goroutine must not block
//     (no network round trips: start background work with
//     b.startBackground).

// saveHook runs before a new message row is stored: live messages,
// history sync (including orphan edits stored as their target) and our own
// sends (sendAndStore). It may set fields of *m (for example ReplyToKind /
// ReplyToText from content's ContextInfo, which the store persists); ID
// and ChatID are restored if a hook changes them. For our sends the pending
// echo and the returned message are *m as the hooks left it.
//
// content is the unwrapped protobuf content the row was converted from
// (the same message convert used: ephemeral, view-once, device-sent and
// similar wrappers removed); nil for rows without one. raw is the whatsmeow
// message it came from (for our sends a synthetic one: Info with our JID
// and the new ID, Message = what is sent); nil when unknown. Neither may be
// modified. live is true for live messages and our own sends, false for
// history sync. A message that is already stored is not saved again and
// reaches no save hook.
//
// Thread: whatsmeow's event goroutine with eventMu read-held (live and
// history), or the goroutine of Send (own sends; eventMu not held). Local
// I/O only.
type saveHook func(b *Backend, s *session, m *model.Message, content *waE2E.Message, raw *events.Message, live bool)

// storedHook runs right after a new message row (with its media, link
// preview and poll rows) was stored by the same paths as saveHook — live
// messages, history sync and our own sends — before its chat is touched
// and its event published, so rows referencing the message (for example
// message_receipts) can be written. m is the message as stored (after the
// save hooks, with its Seq); live as for saveHook. A message that was
// already stored, or whose save failed, reaches no stored hook. Thread:
// as saveHook. Local I/O only.
type storedHook func(b *Backend, s *session, m model.Message, live bool)

// receiptHook is consulted for every receipt event of the current session
// (including ReadSelf, receipts of our own other devices and server
// errors) before the built-in handling. All hooks run; if any returns
// handled = true, the built-in message-status advance (messages.status and
// EventMessageStatus; in groups capped at Delivered) is skipped for that
// receipt and the hook owns it. The built-in unread handling of a chat read
// on another device always runs. A panicking hook counts as not handled.
// Thread: whatsmeow's event goroutine with eventMu read-held.
type receiptHook func(b *Backend, s *session, evt *events.Receipt) (handled bool)

// historyHook runs once per history-sync conversation with a valid chat
// JID, after storeConversation stored its messages and applied its
// operations (so the conversation's messages are in the store), before
// on-demand history waiters are released. conv is whatsmeow's protobuf
// and must not be modified. History applies quietly: hooks should not
// publish per-message events. Thread: whatsmeow's event goroutine with
// eventMu read-held.
type historyHook func(b *Backend, s *session, conv *waHistorySync.Conversation)

// opAppliedHook runs after apply stored an edit, revoke, reaction or pin
// successfully, before its event is published (live only). Operations on
// messages that are not stored, or rejected (an edit or revoke by someone
// other than the sender without an authorizer), reach no hook. Thread:
// whatsmeow's event goroutine with eventMu read-held.
type opAppliedHook func(b *Backend, s *session, op appliedOp)

// sendMutator may modify msg (for example rewrite ContextInfo.MentionedJID
// to @lid JIDs) right before it is sent. Each mutator gets its own clone of
// the message so far; the clone is kept only if the mutator returns
// normally (a panic discards its partial changes). It runs for every outgoing
// message: content sent with Send (before the pending row is stored, so
// the stored row matches what is sent), and reactions, pins, poll votes and
// anything else that goes through sendMessage; it must check what msg
// carries. chatID is the target chat JID as the caller gave it. Thread: the
// goroutine of the sending operation (never the GTK main thread; eventMu
// not held). Local work only: the network round trip follows.
type sendMutator func(b *Backend, chatID string, msg *waE2E.Message)

// appliedOp describes an operation apply performed (see opAppliedHook).
type appliedOp struct {
	Kind     opKind          // opEdit, opRevoke, opReaction or opPin
	ChatID   string          // canonical chat JID
	TargetID string          // the edited/revoked/reacted-to/pinned message
	Msg      model.Message   // header of the operation message: canonical SenderID, FromMe, At and its own ID (opEdit: ID = TargetID, with the new Text/Entities)
	Emoji    string          // opReaction: the reaction; "" = removed
	Pin      bool            // opPin: true = pinned, false = unpinned
	Expiry   time.Duration   // opPin: pin duration; 0 = no end
	Live     bool            // false = applied quietly from history sync (no event follows)
	Raw      *events.Message // the operation's whatsmeow message; nil when unknown; do not modify
}

var (
	saveHooks    []saveHook      // guarded by hookMu
	storedHooks  []storedHook    // guarded by hookMu
	receiptHooks []receiptHook   // guarded by hookMu
	historyHooks []historyHook   // guarded by hookMu
	opHooks      []opAppliedHook // guarded by hookMu
	sendMutators []sendMutator   // guarded by hookMu
)

// register appends f to *list under hookMu; it panics on nil f.
func register[F any](list *[]F, f F, isNil bool, what string) {
	if isNil {
		panic("backend: nil " + what)
	}
	hookMu.Lock()
	defer hookMu.Unlock()
	*list = append(*list, f)
}

// snapshot copies the slice header of list under hookMu (registrations
// only append, so the backing array is never written under a reader).
func snapshot[F any](list *[]F) []F {
	hookMu.RLock()
	defer hookMu.RUnlock()
	return *list
}

// registerSaveHook adds f (see saveHook). Call it from init() only.
func registerSaveHook(f func(b *Backend, s *session, m *model.Message, content *waE2E.Message, raw *events.Message, live bool)) {
	register(&saveHooks, saveHook(f), f == nil, "save hook")
}

// registerReceiptHook adds f (see receiptHook). Call it from init() only.
func registerReceiptHook(f func(b *Backend, s *session, evt *events.Receipt) (handled bool)) {
	register(&receiptHooks, receiptHook(f), f == nil, "receipt hook")
}

// registerHistoryHook adds f (see historyHook). Call it from init() only.
func registerHistoryHook(f func(b *Backend, s *session, conv *waHistorySync.Conversation)) {
	register(&historyHooks, historyHook(f), f == nil, "history hook")
}

// registerOpAppliedHook adds f (see opAppliedHook). Call it from init() only.
func registerOpAppliedHook(f func(b *Backend, s *session, op appliedOp)) {
	register(&opHooks, opAppliedHook(f), f == nil, "op-applied hook")
}

// registerStoredHook adds f (see storedHook). Call it from init() only.
func registerStoredHook(f func(b *Backend, s *session, m model.Message, live bool)) {
	register(&storedHooks, storedHook(f), f == nil, "stored hook")
}

// registerSendMutator adds f (see sendMutator). Call it from init() only.
func registerSendMutator(f func(b *Backend, chatID string, msg *waE2E.Message)) {
	register(&sendMutators, sendMutator(f), f == nil, "send mutator")
}

// guard runs f, recovering and logging a panic as "<what> <i> panicked";
// it reports whether f returned normally.
func (b *Backend) guard(what string, i int, f func()) (ok bool) {
	defer func() {
		if r := recover(); r != nil {
			b.log.Errorf("%s %d panicked: %v", what, i, r)
			ok = false
		}
	}()
	f()
	return true
}

// runSaveHooks calls the save hooks on m (see saveHook) and restores m's
// key if a hook changed it.
func (b *Backend) runSaveHooks(m *model.Message, content *waE2E.Message, raw *events.Message, live bool) {
	hooks := snapshot(&saveHooks)
	if len(hooks) == 0 {
		return
	}
	s := b.cur()
	id, chat := m.ID, m.ChatID
	for i, h := range hooks {
		b.guard("save hook", i, func() { h(b, s, m, content, raw, live) })
	}
	if m.ID != id || m.ChatID != chat {
		b.log.Errorf("save hook changed the key of %s/%s to %s/%s; restored", chat, id, m.ChatID, m.ID)
		m.ID, m.ChatID = id, chat
	}
}

// runStoredHooks calls the stored hooks with m (see storedHook).
func (b *Backend) runStoredHooks(m model.Message, live bool) {
	hooks := snapshot(&storedHooks)
	if len(hooks) == 0 {
		return
	}
	s := b.cur()
	for i, h := range hooks {
		b.guard("stored hook", i, func() { h(b, s, m, live) })
	}
}

// runReceiptHooks consults every receipt hook with evt and reports whether
// any handled it (see receiptHook).
func (b *Backend) runReceiptHooks(evt *events.Receipt) bool {
	hooks := snapshot(&receiptHooks)
	if len(hooks) == 0 {
		return false
	}
	s := b.cur()
	handled := false
	for i, h := range hooks {
		b.guard("receipt hook", i, func() {
			if h(b, s, evt) {
				handled = true
			}
		})
	}
	return handled
}

// runHistoryHooks calls the history hooks with conv (see historyHook).
func (b *Backend) runHistoryHooks(conv *waHistorySync.Conversation) {
	hooks := snapshot(&historyHooks)
	if len(hooks) == 0 {
		return
	}
	s := b.cur()
	for i, h := range hooks {
		b.guard("history hook", i, func() { h(b, s, conv) })
	}
}

// runOpHooks calls the op-applied hooks for the operation c applied (see
// opAppliedHook).
func (b *Backend) runOpHooks(c converted, live bool) {
	hooks := snapshot(&opHooks)
	if len(hooks) == 0 {
		return
	}
	op := appliedOp{Kind: c.op, ChatID: c.msg.ChatID, TargetID: c.target, Msg: c.msg, Emoji: c.emoji,
		Pin: c.pin, Expiry: c.expiry, Live: live, Raw: c.raw}
	s := b.cur()
	for i, h := range hooks {
		b.guard("op-applied hook", i, func() { h(b, s, op) })
	}
}

// mutateSend returns msg after the send mutators (see sendMutator): each
// runs on a clone of the result so far, kept only if it returns normally.
// Without mutators msg itself is returned; msg is never modified.
func (b *Backend) mutateSend(chatID string, msg *waE2E.Message) *waE2E.Message {
	for i, f := range snapshot(&sendMutators) {
		next := proto.Clone(msg).(*waE2E.Message)
		if b.guard("send mutator", i, func() { f(b, chatID, next) }) {
			msg = next
		}
	}
	return msg
}
