package voip

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
	"github.com/purpshell/meowcaller/signaling"
	"go.mau.fi/whatsmeow"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types"
)

// Call links. Whoever has the link can join its call. To the server it is a
// group call, but it belongs to no chat, and somebody in it may have to let us
// in first: until then we are in its waiting room, and nothing of ours is open.
//
// The library joins. It passes on nothing about a refusal though, so everything
// that can be asked before is asked here.

// EndNotLetIn (Info.EndReason): we were declined, or the call ended, while we
// waited to be let in.
const EndNotLetIn = "not_let_in"

var (
	ErrInCall      = errors.New("voip: already in a call")
	ErrLinkUnknown = errors.New("voip: WhatsApp does not know this call link")
	ErrLinkFull    = errors.New("voip: the call of this link is full")
	ErrLinkRefused = errors.New("voip: WhatsApp refused the call link")
	ErrLinkOver    = errors.New("voip: the call of this link ended while we joined it")
	// ErrNotWaiting: that person does not ask to be let in (any more).
	ErrNotWaiting = errors.New("voip: nobody waits under this ID")
	ErrAdmitBusy  = errors.New("voip: this person is being let in or declined already")
	// ErrAdmitUnclear: no answer, it may have been done or not.
	ErrAdmitUnclear = errors.New("voip: WhatsApp did not confirm the admission")
	ErrAdmitRefused = errors.New("voip: WhatsApp refused the admission")
)

// Variables for the tests.
var (
	// linkTimeout is how long WhatsApp has for an answer about a link.
	linkTimeout = 20 * time.Second

	askLinkFn  = askLink
	joinLinkFn = func(ctx context.Context, c *meowcaller.Client, token string, video bool) (*meowcaller.Call, error) {
		return c.JoinCallLink(ctx, token, meowcaller.CallLinkOptions{Video: video})
	}
	admitFn = func(ctx context.Context, c *meowcaller.Call, person string, admit bool) error {
		if admit {
			return c.AdmitParticipant(ctx, person)
		}
		return c.DenyParticipant(ctx, person)
	}
)

// Link is what WhatsApp says about a call link.
type Link struct {
	Video    bool
	Approval bool   // somebody in the call has to let us in
	Creator  string // JID, "" if it is not known or us
	Phone    string // their JID with the phone number, "" if not known
}

// LinkCall is the link part of a call's Info. It never changes.
type LinkCall struct {
	Creator string   `json:"creator"` // as in Link
	Phone   string   `json:"phone"`
	Waiting []Person `json:"waiting"` // ask us to let them in
}

// linkCall is a call that we joined by its link (guarded by Manager.mu).
type linkCall struct {
	Link
	call      *meowcaller.Call
	in        bool // not in the waiting room, or not any more
	waiting   []Person
	answering map[string]bool // those among them whom Admit is about
}

// linkPeer is what the history has instead of a person for a call without a
// chat: the address that WhatsApp gives the call itself.
func linkPeer(callID string) string { return types.NewJID(callID, "call").String() }

func (l *linkCall) infoLocked() *LinkCall {
	if l == nil {
		return nil
	}
	out := &LinkCall{Creator: l.Creator, Phone: l.Phone}
	if l.in {
		out.Waiting = slices.Clone(l.waiting)
	}
	return out
}

func (l *linkCall) asksLocked(person string) bool {
	return slices.ContainsFunc(l.waiting, func(p Person) bool { return p.JID == person })
}

// takeLinkLocked is the link part of call, which is about to become the current
// one: nil unless JoinLink made it.
func (m *Manager) takeLinkLocked(call *meowcaller.Call) *linkCall {
	if l := m.joining; l != nil && l.call == call {
		return l
	}
	return nil
}

// askLink sends WhatsApp a request and returns the answer to it.
func askLink(ctx context.Context, wa *whatsmeow.Client, build func(id string) (waBinary.Node, error)) (*waBinary.Node, error) {
	id := wa.GenerateMessageID()
	node, err := build(id)
	if err != nil {
		return nil, err
	}
	di := wa.DangerousInternals()
	answer := di.WaitResponse(id)
	defer di.CancelResponse(id, answer)
	if err := di.SendNode(ctx, node); err != nil {
		return nil, err
	}
	return awaitAnswer(ctx, answer)
}

func awaitAnswer(ctx context.Context, answer <-chan *waBinary.Node) (*waBinary.Node, error) {
	select {
	case node := <-answer:
		if node == nil || node.Tag != "ack" { // whatsmeow's sign that the connection was lost
			return nil, whatsmeow.ErrNotConnected
		}
		return node, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// ask is askLink with everything that can go wrong. It returns the part of the
// answer called what.
func (m *Manager) ask(ctx context.Context, what string, build func(id string) (waBinary.Node, error)) (*waBinary.Node, error) {
	if m == nil || m.client == nil {
		return nil, errors.New("voip is not ready")
	}
	ctx, cancel := context.WithTimeout(ctx, linkTimeout)
	defer cancel()
	ack, err := askLinkFn(ctx, m.wa, build)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	switch code := ack.AttrGetter().OptionalString("error"); code {
	case "", "0", "207": // not a refusal, as in the library
	default:
		log.Printf("voip: WhatsApp refused %s (%s)", what, code)
		return nil, fmt.Errorf("%w (%s %s)", linkRefusal(code), what, code)
	}
	child, ok := ack.GetOptionalChildByTag(what)
	if !ok {
		log.Printf("voip: WhatsApp's answer to %s says nothing", what)
		return nil, fmt.Errorf("%w (%s: empty answer)", ErrLinkRefused, what)
	}
	return &child, nil
}

// linkRefusal is what the server's error codes mean, as far as they are known.
func linkRefusal(code string) error {
	switch code {
	case "404":
		return ErrLinkUnknown
	case "428", "434":
		return ErrLinkFull
	}
	return ErrLinkRefused
}

func linkMedia(video bool) signaling.CallLinkMedia {
	if video {
		return signaling.CallLinkMediaVideo
	}
	return signaling.CallLinkMediaAudio
}

// CreateLink makes a new call link and returns its token.
func (m *Manager) CreateLink(ctx context.Context, video bool) (string, error) {
	link, err := m.ask(ctx, "link_create", func(id string) (waBinary.Node, error) {
		return signaling.BuildCallLinkCreate(linkMedia(video), id)
	})
	if err != nil {
		return "", err
	}
	token := link.AttrGetter().OptionalString("token")
	if token == "" {
		return "", fmt.Errorf("%w: no token", ErrLinkRefused)
	}
	return token, nil
}

// Link asks about a link without joining its call. Nobody in it notices.
func (m *Manager) Link(ctx context.Context, token string, video bool) (Link, error) {
	node, err := m.ask(ctx, "link_query", func(id string) (waBinary.Node, error) {
		return signaling.BuildCallLinkQuery(token, linkMedia(video), id)
	})
	if err != nil {
		return Link{}, err
	}
	at := node.AttrGetter()
	link := Link{Video: video}
	if media := at.OptionalString("media"); media != "" {
		link.Video = media == string(signaling.CallLinkMediaVideo)
	}
	if by := at.OptionalJIDOrEmpty("link_creator"); !by.IsEmpty() && !m.isSelf(by) {
		link.Creator = by.ToNonAD().String()
		if pn := at.OptionalJIDOrEmpty("link_creator_pn"); !pn.IsEmpty() {
			link.Phone = pn.ToNonAD().String()
		}
	}
	room, _ := node.GetOptionalChildByTag("waiting_room")
	link.Approval = room.AttrGetter().OptionalString("enabled") == "1"
	return link, nil
}

// JoinLink joins the call of a link, or asks to be let in. The microphone and
// the speaker open once we are in; the camera only by SetCamera. ErrInCall while
// another call goes on.
func (m *Manager) JoinLink(ctx context.Context, token string, video bool) error {
	if m == nil || m.client == nil {
		return errors.New("voip is not ready")
	}
	m.linkMu.Lock()
	defer m.linkMu.Unlock()
	if m.ensureIdle() != nil {
		return ErrInCall
	}
	link, err := m.Link(ctx, token, video)
	if err != nil {
		return err
	}
	call, err := m.dialLink(ctx, token, link.Video)
	if err != nil {
		return err
	}
	if m.adoptLink(call, link) != nil { // somebody called in the meantime
		_ = hangupFn(call)
		return ErrInCall
	}
	log.Printf("voip: joined call %s by its link (video %v, approval %v)", call.ID(), link.Video, link.Approval)
	call.OnWaitingRoomState(func(st meowcaller.WaitingRoomState) { m.onWaitingRoom(call, st) })
	m.letIn(call)
	if callEndedFn(call) { // perhaps before we could hear of it
		over := make(chan struct{})
		close(over)
		m.noteLinkEnd(call, "")
		m.finish(call, over, func(h History) { h.CallEnded(call.ID(), "ended", "", 0, time.Now().Unix()) })
	}
	return nil
}

func (m *Manager) adoptLink(call *meowcaller.Call, link Link) error {
	m.setJoining(&linkCall{Link: link, call: call, answering: map[string]bool{}})
	defer m.setJoining(nil)
	return m.adopt(call, "outgoing", "")
}

func (m *Manager) setJoining(l *linkCall) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.joining = l
}

// dialLink has the library join. The answer is awaited also when the user calls
// it off: WhatsApp may have us in the call already, and only the answer says
// which one to leave.
func (m *Manager) dialLink(ctx context.Context, token string, video bool) (*meowcaller.Call, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	wait, cancel := context.WithTimeout(context.WithoutCancel(ctx), linkTimeout)
	defer cancel()
	call, err := joinLinkFn(wait, m.client, token, video)
	switch {
	case err == nil && ctx.Err() != nil:
		_ = hangupFn(call)
		return nil, ctx.Err()
	case err == nil:
		return call, nil
	case wait.Err() != nil, errors.Is(err, whatsmeow.ErrNotConnected):
		return nil, fmt.Errorf("link_join: %w", err)
	case errors.Is(err, meowcaller.ErrCallLinkJoinEnded):
		log.Print("voip: the call ended while we joined it by its link")
		return nil, fmt.Errorf("%w: %w", ErrLinkOver, err)
	}
	log.Printf("voip: joining by link failed: %v", err)
	why := ErrLinkRefused
	if refused := (*meowcaller.CallLinkRefusedError)(nil); errors.As(err, &refused) {
		why = linkRefusal(refused.Code)
	}
	return nil, fmt.Errorf("%w: %w", why, err)
}

// letIn opens the microphone and the speaker of a call that we joined by its
// link, unless we still wait to be let in.
func (m *Manager) letIn(call *meowcaller.Call) {
	phase := call.State()
	m.mu.Lock()
	l := m.link
	if m.call != call || l == nil || l.in || phase == meowcaller.CallPhaseWaitingRoom || phase == meowcaller.CallPhaseEnded {
		m.mu.Unlock()
		return
	}
	l.in = true
	m.mu.Unlock()
	m.startAudio(call, false)
	m.notify()
}

// noteLinkEnd keeps why the wait to be let in is over, unless we gave it up.
func (m *Manager) noteLinkEnd(call *meowcaller.Call, reason string) {
	m.mu.Lock()
	waited := m.call == call && m.link != nil && !m.link.in && reason != "hangup" && m.endReason == ""
	if waited {
		m.endReason = EndNotLetIn
		if reason == "waiting_room_heartbeat_failed" { // the library lost the connection
			m.endReason = EndNoReply
		}
	}
	m.mu.Unlock()
	if waited {
		m.notify()
	}
}

// onWaitingRoom follows who asks to be let in.
func (m *Manager) onWaitingRoom(call *meowcaller.Call, st meowcaller.WaitingRoomState) {
	m.mu.Lock()
	l := m.link
	if m.call != call || l == nil {
		m.mu.Unlock()
		return
	}
	l.waiting = m.waitingFrom(st)
	m.mu.Unlock()
	m.notify()
}

func (m *Manager) waitingFrom(st meowcaller.WaitingRoomState) []Person {
	var out []Person
	for _, u := range st.Users {
		if u.State != "waiting_room_joined" {
			log.Printf("voip: somebody in the waiting room is %q", u.State)
			continue
		}
		if u.JID.IsEmpty() || m.isSelf(u.JID) || m.isSelf(u.PN) {
			continue
		}
		p := Person{JID: u.JID.ToNonAD().String(), Guest: u.Guest, Name: u.Name}
		if !u.PN.IsEmpty() {
			p.Phone = u.PN.ToNonAD().String()
		}
		if !slices.ContainsFunc(out, func(q Person) bool { return q.JID == p.JID }) { // on two devices
			out = append(out, p)
		}
	}
	return out
}

// Admit lets somebody who waits (Person.JID) into the call, or declines them. It
// waits for WhatsApp to confirm it: until then, and if it does not, they stay on
// the list. Nothing is sent a second time.
func (m *Manager) Admit(ctx context.Context, person string, admit bool) error {
	if m == nil {
		return errors.New("voip is not ready")
	}
	m.mu.Lock()
	call, l := m.call, m.link
	var err error
	switch {
	case call == nil || l == nil || !l.in || callEndedFn(call):
		err = ErrNoActiveCall
	case !l.asksLocked(person):
		err = ErrNotWaiting
	case l.answering[person]:
		err = ErrAdmitBusy
	}
	if err != nil {
		m.mu.Unlock()
		return err
	}
	l.answering[person] = true
	m.mu.Unlock()
	err = admitFn(ctx, call, person, admit)
	m.mu.Lock()
	delete(l.answering, person)
	if err == nil {
		l.waiting = slices.DeleteFunc(slices.Clone(l.waiting), func(p Person) bool { return p.JID == person })
	}
	m.mu.Unlock()
	if err != nil {
		return admitProblem(err)
	}
	m.notify()
	return nil
}

// admitProblem is what an error of the library says about an admission.
func admitProblem(err error) error {
	var refused *meowcaller.WaitingRoomControlError
	switch {
	case errors.As(err, &refused):
		log.Printf("voip: WhatsApp refused an admission (%d)", refused.Code)
		return fmt.Errorf("%w: %w", ErrAdmitRefused, err)
	case errors.Is(err, meowcaller.ErrWaitingRoomControlUnknown):
		log.Print("voip: WhatsApp did not confirm an admission")
		return fmt.Errorf("%w: %w", ErrAdmitUnclear, err)
	}
	return err
}
