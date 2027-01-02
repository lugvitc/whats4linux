package backend

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
)

// Login starts the session. Without a paired device it starts the QR
// flow and returns: codes arrive as EventQR, the outcome as EventStatus
// (logged_in / timeout / error; after timeout or error a new Login starts
// a fresh flow). While a QR flow is running, Login is a no-op.
//
// With a paired device it publishes EventStatus logged_in at once, so the
// UI shows the local chats, and keeps the client connected in the
// background: connecting / connected / disconnected follow, with retries
// after 1 s, 2 s, 4 s … up to 60 s.
//
// May perform network I/O (QR flow connect); never call it on the GTK main
// thread.
func (b *Backend) Login(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.loginMu.Lock()
	defer b.loginMu.Unlock()
	if b.isClosing() {
		return ErrClosed
	}
	s := b.cur()
	lc := s.wa
	if lc == nil || s.isClosed() {
		if b.sess.Load() != nil { // a Logout could not reopen the session
			b.publish(model.Event{Type: model.EventStatus, Status: model.LoginError, Error: errRestartNeeded})
		}
		return ErrNotReady
	}
	if lc.DeviceStore().ID == nil {
		b.lifecycleMu.Lock()
		running := b.qrRunning
		b.lifecycleMu.Unlock()
		if running {
			return nil
		}
		err := b.startQRLogin(lc)
		if err != nil && !errors.Is(err, ErrClosed) {
			b.publish(model.Event{Type: model.EventStatus, Status: model.LoginError})
		}
		return err
	}
	b.publish(model.Event{Type: model.EventStatus, Status: model.LoginLoggedIn})
	if s := b.connStatus(); s != "" {
		// A repeated Login: tell the (re)starting UI where the link stands.
		b.publish(model.Event{Type: model.EventStatus, Status: s})
	}
	if !b.startSupervisor(b.cur(), true) {
		b.resumeAfterRefusal()
	}
	return nil
}

func (b *Backend) startQRLogin(lc waClient) error {
	// A socket left over from an ended flow (timeout, error) makes
	// GetQRChannel fail with ErrQRAlreadyConnected: drop it first.
	if lc.IsConnected() {
		lc.Disconnect()
	}
	loginCtx, cancel := context.WithCancel(b.ctx)
	qrChan, err := lc.GetQRChannel(loginCtx)
	if err != nil {
		cancel()
		return fmt.Errorf("backend: QR login channel: %w", err)
	}
	if err := lc.ConnectContext(b.ctx); err != nil {
		cancel()
		if b.isClosing() {
			return ErrClosed
		}
		return fmt.Errorf("backend: connect: %w", err)
	}
	b.lifecycleMu.Lock()
	b.loginCancel, b.qrRunning = cancel, true
	b.lifecycleMu.Unlock()
	if !b.startBackground(func() { b.consumeQR(loginCtx, cancel, qrChan) }) {
		b.endQR()
		cancel()
		return ErrClosed
	}
	return nil
}

func (b *Backend) endQR() {
	b.lifecycleMu.Lock()
	b.qrRunning = false
	b.lifecycleMu.Unlock()
}

// consumeQR forwards QR channel items as events until the flow ends. An
// error ends the flow (cancelling it drops the socket), so the UI's retry
// can start a new one.
func (b *Backend) consumeQR(ctx context.Context, cancel context.CancelFunc, ch <-chan whatsmeow.QRChannelItem) {
	defer cancel()
	defer b.endQR()
	for {
		select {
		case <-ctx.Done():
			return
		case item, ok := <-ch:
			if !ok {
				return
			}
			ev, ok := qrEvent(item)
			if !ok {
				b.log.Infof("QR flow: %s (ignored)", item.Event)
				continue
			}
			if item.Error != nil {
				b.log.Warnf("QR flow %s: %v", item.Event, item.Error)
			}
			terminal := ev.Type == model.EventStatus
			if terminal {
				// Before the UI sees the outcome: its "Try again" must
				// start a new flow, not hit a still-running one.
				b.endQR()
			}
			b.publish(ev)
			if terminal {
				return
			}
		}
	}
}

// unlinkTimeout bounds the unlink request of Logout (a dead socket would
// otherwise hold it for whatsmeow's IQ timeout).
const unlinkTimeout = 10 * time.Second

// Logout unlinks this device from the account (best effort: offline, the
// phone drops it later), wipes every local trace of the account — the
// session and data databases and the cached images, media, thumbnails and
// avatars — and opens a fresh, empty session. EventLoggedOut follows; the
// next Login shows a new QR code.
// Performs network and disk I/O; never call it on the GTK main thread.
func (b *Backend) Logout(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.loginMu.Lock()
	defer b.loginMu.Unlock()
	client, err := b.loggedIn()
	if err != nil {
		return err
	}
	if v := b.vp(); v != nil {
		_ = leaveCall(v) // while the other side can still be told, and before waiting for anybody
	}
	uctx, cancel := context.WithTimeout(ctx, unlinkTimeout)
	unlinkErr := client.Logout(uctx)
	cancel()
	if unlinkErr != nil {
		b.log.Warnf("logout: unlink failed, wiping local data anyway: %v", unlinkErr)
		// Local logout still proceeds; tag the failure so the UI shows the
		// "remove this device from Linked Devices" warning, not a generic
		// logout failure (issue #148).
		unlinkErr = errors.Join(model.ErrDeviceUnlinkFailed, unlinkErr)
	}
	resetErr := b.resetSession()
	switch {
	case unlinkErr != nil && resetErr != nil:
		return errors.Join(unlinkErr, resetErr)
	case unlinkErr != nil:
		return unlinkErr
	default:
		return resetErr
	}
}

// remoteLogout resets the session after whatsmeow reported it logged out
// (events.LoggedOut). It runs on its own goroutine: the reset waits for
// event handling, which the caller is part of.
func (b *Backend) remoteLogout(sess *session) {
	b.taskMu.Lock()
	defer b.taskMu.Unlock()
	if b.closing {
		return
	}
	b.connWG.Add(1)
	go func() {
		defer b.connWG.Done()
		b.loginMu.Lock()
		defer b.loginMu.Unlock()
		if b.isClosing() || b.sess.Load() != sess {
			return // closing, or a Logout got there first
		}
		if err := b.resetSession(); err != nil {
			b.log.Errorf("reset after remote logout: %v", err)
		}
	}()
}

// resetSession replaces the current session with a fresh one over wiped
// files and publishes EventLoggedOut. The caller holds loginMu.
//
// Order matters: everything that may still touch the old session (the
// connection supervisor, a QR flow, event handling, background tasks and
// avatar fetches) is stopped or drained before its stores close and the
// files are removed, and nothing can reach the new session's empty stores
// with the old account's data afterwards.
//
// An operation that ignores its cancellation past drainGiveUpAfter could
// still write through b.st()/b.client(), which resolve the current session
// per call. So when the drain gives up, no new session is opened: the old,
// ended session stays installed (its stores closed, so a straggler's writes
// fail), the files are wiped, and the UI is told a restart is needed.
func (b *Backend) resetSession() error {
	old := b.cur()
	// 1. End the session: new operations, its events and a supervisor
	//    start are refused from here on; blocked operations are cancelled.
	old.end()
	if old.voip != nil { // nobody listens while the rest takes its time
		_ = leaveCall(old.voip)
	}
	b.stopPrivacySync()
	b.forgetAccountPrivacy() // the next account's receipts fail closed
	b.lifecycleMu.Lock()
	loginCancel := b.loginCancel
	b.loginCancel = nil
	if b.hasClient {
		old.wa.RemoveEventHandler(b.handlerID)
		b.hasClient = false
	}
	b.lifecycleMu.Unlock()
	// 2. In-flight events finish; any later one sees the session ended.
	b.eventMu.Lock()
	b.eventMu.Unlock() //nolint:staticcheck // barrier
	// 3. Nothing can restart the supervisor now: stop it.
	b.stopSupervisor()
	if loginCancel != nil {
		loginCancel()
	}
	if old.wa != nil {
		old.wa.Disconnect()
	}
	// 4. Operations finish (on the old session), then background tasks
	//    and avatar fetches. An operation ignoring its cancellation for
	//    drainGiveUpAfter is logged and left behind: the old account is
	//    still wiped, but no next session is opened while it may run.
	drained := old.drain(b.log)
	b.sessGate.Lock()
	defer b.sessGate.Unlock()
	b.forgetSession()
	err := old.close()
	if b.isClosing() {
		b.sess.Store(endedSession())
		return errors.Join(ErrClosed, err)
	}
	err = errors.Join(err, b.paths.wipeAccountData())
	if !drained {
		// The ended old session stays current: a straggler resolves its
		// closed stores and fails instead of reaching a new account.
		b.publish(model.Event{Type: model.EventLoggedOut, Status: model.LoginLoggedOut})
		b.publish(model.Event{Type: model.EventStatus, Status: model.LoginError, Error: errRestartNeeded})
		return fmt.Errorf("backend: reset session: %w", errors.Join(model.ErrRestartNeeded, errOpsStuck, err))
	}
	if err == nil {
		err = b.paths.ensureDirs()
	}
	var sess *session
	if err == nil {
		sess, err = b.newSession()
	}
	if err != nil {
		if sess != nil {
			err = errors.Join(err, sess.close())
		}
		// Without a session nothing works until a restart. The UI clears
		// the old account's rows (logged out) and explains.
		b.sess.Store(endedSession())
		b.publish(model.Event{Type: model.EventLoggedOut, Status: model.LoginLoggedOut})
		b.publish(model.Event{Type: model.EventStatus, Status: model.LoginError, Error: errRestartNeeded})
		return fmt.Errorf("backend: reset session: %w", errors.Join(model.ErrRestartNeeded, err))
	}
	b.attach(sess)
	b.publish(model.Event{Type: model.EventLoggedOut, Status: model.LoginLoggedOut})
	return nil
}

// errRestartNeeded is the LoginError text when Logout could not reopen a
// session.
const errRestartNeeded = "Logging out could not finish. Restart Whats4Linux to log in again."

// errOpsStuck is why a Logout did not open the next session: operations
// of the old one were still running after drainGiveUpAfter.
var errOpsStuck = errors.New("operations of the old session still running")

// forgetSession clears the in-memory state derived from the old account.
// The caller holds sessGate (no task or avatar fetch runs).
func (b *Backend) forgetSession() {
	b.endQR()
	b.SetActiveChat("")
	b.chatMu.Lock()
	clear(b.lidChats)
	clear(b.kindKnown)
	clear(b.parents)
	b.chatMu.Unlock()
	b.unreadMu.Lock()
	clear(b.unreadMarks)
	b.unreadMu.Unlock()
	b.offSync.end() // held notifications belong to the old account
	b.appQ.reset()  // so do unsent chat changes
	b.avatarMu.Lock()
	clear(b.avatarFetching)
	clear(b.avatarRetry)
	clear(b.avatarNone)
	clear(b.avatarFailed)
	for drained := false; !drained; {
		select {
		case <-b.avatarQueue:
		default:
			drained = true
		}
	}
	b.avatarMu.Unlock()
}

// Self returns the logged-in account (canonical phone-number JID) and its
// name: the push name, or — before whatsmeow has it (right after pairing
// the app-state sync brings it) — the own contact entry's push, address
// book or business name; "" when none is known yet. EventPictureUpdate for
// our JID announces a change (handlePushNameSetting).
// Performs disk I/O (LID lookup); never call it on the GTK main thread.
func (b *Backend) Self(ctx context.Context) (model.Profile, error) {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return model.Profile{}, opErr
	}
	defer done()
	if err := ctx.Err(); err != nil {
		return model.Profile{}, err
	}
	client, err := b.loggedIn()
	if err != nil {
		return model.Profile{}, err
	}
	dev := client.DeviceStore()
	name := dev.PushName
	if name == "" {
		name = b.ownContactName(dev.GetJID())
	}
	return model.Profile{
		JID:  b.canon(dev.GetJID()).String(),
		LID:  dev.GetLID().ToNonAD().String(),
		Name: validUTF8(name),
	}, nil
}

// ownContactName is the name the contact store has for our own account
// (push, full, first, then business name); "" when unknown.
func (b *Backend) ownContactName(own types.JID) string {
	cs := b.contactStore()
	if cs == nil || own.IsEmpty() {
		return ""
	}
	info, err := cs.GetContact(b.ctx, b.canon(own))
	if err != nil {
		return ""
	}
	for _, n := range []string{info.PushName, info.FullName, info.FirstName, info.BusinessName} {
		if n != "" {
			return n
		}
	}
	return ""
}

// handlePushNameSetting announces that our own name changed (whatsmeow
// stored the new push name before dispatching the event): the UI reloads
// the profile on EventPictureUpdate for our JID.
func (b *Backend) handlePushNameSetting() {
	if own := b.ownJID(); own != "" {
		b.publish(model.Event{Type: model.EventPictureUpdate, JID: own})
	}
}

// ownJID is our canonical phone-number JID ("" when not logged in).
func (b *Backend) ownJID() string {
	c := b.client()
	if c == nil || c.DeviceStore() == nil || c.DeviceStore().ID == nil {
		return ""
	}
	return b.canon(c.DeviceStore().GetJID()).String()
}
