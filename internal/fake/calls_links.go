package fake

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

var _ model.CallLinkService = (*Backend)(nil)

// The call links of the demo; those of CreateCallLink work too.
const (
	CallLinkVoice    = "https://call.whatsapp.com/voice/DemoVoiceCall000000001"
	CallLinkVideo    = "https://call.whatsapp.com/video/DemoVideoCall000000001"
	CallLinkApproval = "https://call.whatsapp.com/video/DemoLetsYouIn000000001" // lets us in one StatusStep later
	CallLinkDeclined = "https://call.whatsapp.com/voice/DemoDeclinesYou0000001" // does not
	CallLinkIgnored  = "https://call.whatsapp.com/voice/DemoIgnoresYou00000001" // nobody answers
	CallLinkExpired  = "https://call.whatsapp.com/voice/DemoExpiredLink0000001"
	CallLinkFull     = "https://call.whatsapp.com/voice/DemoFullCall0000000001"

	CallLinksChatID = "919800061001@s.whatsapp.net"
)

// What the people in the call of a link do when somebody asks to join.
type linkDoor int

const (
	doorOpen linkDoor = iota
	doorAdmits
	doorDeclines
	doorIgnores
	doorFull // nobody even gets to ask
)

type demoLink struct {
	creator string // "" = us
	door    linkDoor
}

var demoLinks = map[string]demoLink{
	CallLinkVoice:    {CallLinksChatID, doorOpen},
	CallLinkVideo:    {AliceChatID, doorOpen},
	CallLinkApproval: {CallLinksChatID, doorAdmits},
	CallLinkDeclined: {AliceChatID, doorDeclines},
	CallLinkIgnored:  {CallLinksChatID, doorIgnores},
	CallLinkFull:     {CallLinksChatID, doorFull},
}

// callLinksScenario is m6 with a chat that has every link. In the calls behind
// them callLinkGuests ask to be let in.
const callLinksScenario = "m6-call-links"

var callLinkGuests = []string{direct(5), direct(6)}

// linkLocked is the link behind url. Caller holds b.mu.
func (b *Backend) linkLocked(url string) (demoLink, model.CallLink, error) {
	parsed, err := model.ParseCallLink(url)
	if err != nil {
		return demoLink{}, parsed, err
	}
	if err := b.netLocked(); err != nil {
		return demoLink{}, parsed, err
	}
	link, ok := demoLinks[url]
	if !ok && !b.madeLinks[url] {
		return link, parsed, fmt.Errorf("fake: unknown link: %w", model.ErrCallLinkInvalid)
	}
	return link, parsed, nil
}

// CreateCallLink makes a link that JoinCallLink accepts.
func (b *Backend) CreateCallLink(ctx context.Context, video bool) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.netLocked(); err != nil {
		return "", err
	}
	if b.madeLinks == nil {
		b.madeLinks = map[string]bool{}
	}
	url := model.CallLink{Token: fmt.Sprintf("DemoCallLink%010d", len(b.madeLinks)+1), Video: video}.URL()
	b.madeLinks[url] = true
	return url, nil
}

// CallLinkInfo says who made a link and whether they let people in themselves.
func (b *Backend) CallLinkInfo(ctx context.Context, url string) (model.CallLinkInfo, error) {
	if err := ctx.Err(); err != nil {
		return model.CallLinkInfo{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	link, parsed, err := b.linkLocked(url)
	if err != nil {
		return model.CallLinkInfo{}, err
	}
	approval := link.door == doorAdmits || link.door == doorDeclines || link.door == doorIgnores
	return model.CallLinkInfo{URL: url, Video: parsed.Video, Creator: b.contactNameLocked(link.creator), Approval: approval}, nil
}

// JoinCallLink joins the call of a link: connecting, then active with three
// people in it. Some links have somebody who lets us in first, or does not.
func (b *Backend) JoinCallLink(ctx context.Context, url string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	link, parsed, err := b.linkLocked(url)
	if err != nil {
		return err
	}
	if link.door == doorFull {
		return fmt.Errorf("fake: %w", model.ErrCallFull)
	}
	if b.callBusyLocked() {
		return fmt.Errorf("fake: a call is in progress: %w", model.ErrNotAllowed)
	}
	b.newCallLocked(link.creator, model.CallOutgoing, parsed.Video)
	b.group.seqs = map[string]int{}
	b.call.ChatJID, b.call.VideoActive, b.call.Group = "", false, &model.CallGroup{Link: true}
	id := b.call.ID
	if link.door == doorOpen {
		b.linkCallLocked()
		return nil
	}
	b.setCallLocked(model.CallStateWaitingRoom)
	switch link.door {
	case doorAdmits:
		b.afterStepsLocked(1, id, model.CallStateWaitingRoom, b.linkCallLocked)
	case doorDeclines:
		b.refuseCallLocked(id, model.CallEndNotLetIn)
	}
	return nil
}

// linkCallLocked begins the call of a link that we were let into. Caller holds
// b.mu.
func (b *Backend) linkCallLocked() {
	id := b.call.ID
	b.setCallLocked(model.CallStateConnecting)
	g := *b.call.Group
	for _, j := range []string{direct(3), direct(4), direct(1)} {
		g.People = append(g.People, model.CallPerson{ID: j, JID: j, Name: b.callPersonNameLocked(j), State: model.CallPersonJoined})
	}
	b.call.Group = &g
	b.walkCallLocked(id, model.CallStateActive)
	if b.opts.Scenario == callLinksScenario {
		b.afterStepsLocked(3, id, model.CallStateActive, func() { b.guestsLocked(callLinkGuests) })
	}
}

// afterStepsLocked runs then, with b.mu held, n StatusSteps later if call id is
// in state st by then. Caller holds b.mu.
func (b *Backend) afterStepsLocked(n int, id, st string, then func()) {
	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		select {
		case <-b.done:
			return
		case <-time.After(time.Duration(n) * b.opts.StatusStep):
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		if !b.closed && b.call.ID == id && b.call.State == st {
			then()
		}
	}()
}

// SimulateWaiting has these people (only these) ask to be let into the call
// that we joined by a link. Ignored unless we are in such a call.
func (b *Backend) SimulateWaiting(ids ...string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.closed && b.call.State == model.CallStateActive && b.call.Group != nil && b.call.Group.Link {
		b.guestsLocked(ids)
	}
}

func (b *Backend) guestsLocked(ids []string) {
	b.call.Waiting = nil
	for _, j := range ids {
		b.call.Waiting = append(b.call.Waiting, model.CallPerson{ID: j, JID: j, Name: b.callPersonNameLocked(j)})
	}
	b.setCallLocked(b.call.State)
}

// AdmitToCall lets somebody of SimulateWaiting in: they are in the call at once.
func (b *Backend) AdmitToCall(ctx context.Context, personID string, admit bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.netLocked(); err != nil {
		return err
	}
	if !b.callBusyLocked() {
		return fmt.Errorf("fake: no active call: %w", model.ErrNotAllowed)
	}
	i := slices.IndexFunc(b.call.Waiting, func(p model.CallPerson) bool { return p.ID == personID })
	if i < 0 {
		return fmt.Errorf("fake: nobody waits under this ID: %w", model.ErrNotFound)
	}
	p := b.call.Waiting[i]
	b.call.Waiting = slices.Delete(slices.Clone(b.call.Waiting), i, i+1)
	if admit {
		p.State = model.CallPersonJoined
		g := *b.call.Group
		g.People = append(slices.Clone(g.People), p)
		b.call.Group = &g
	}
	b.setCallLocked(b.call.State)
	return nil
}

func init() {
	milestoneFixtures[callLinksScenario] = addM6CallLinks
	scenarioNames = append(scenarioNames, callLinksScenario)
}

func addM6CallLinks(f *fx) {
	addM6(f)
	nora := person{CallLinksChatID, "Nora Lind"}
	var msgs []model.Message
	for i, m := range []struct{ id, text, url string }{
		{"call-link-voice", "We are talking already, join us", CallLinkVoice},
		{"call-link-video", "Alice made one with video", CallLinkVideo},
		{"call-link-approval", "Here somebody lets you in", CallLinkApproval},
		{"call-link-declined", "Here you are declined", CallLinkDeclined},
		{"call-link-ignored", "Here nobody looks who waits", CallLinkIgnored},
		{"call-link-expired", "This one is too old", CallLinkExpired},
		{"call-link-full", "And this call is full", CallLinkFull},
	} {
		msgs = append(msgs, f.msg(m.id, nora, time.Duration(20-i)*mins, m.text+": "+m.url))
	}
	f.chat(model.Chat{ID: nora.jid, Name: nora.name}, msgs)
	f.sc.x.names[nora.jid] = nora.name
}
