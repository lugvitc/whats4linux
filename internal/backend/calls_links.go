package backend

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/voip"
)

var _ model.CallLinkService = (*Backend)(nil)

// Variables for the tests.
var (
	createCallLink = (*voip.Manager).CreateLink
	lookAtCallLink = (*voip.Manager).Link
	joinCallLink   = (*voip.Manager).JoinLink
	admitToCall    = (*voip.Manager).Admit
)

// linkOp runs fn with the call manager while we are connected.
func (b *Backend) linkOp(ctx context.Context, fn func(context.Context, *voip.Manager) error) error {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return err
	}
	defer done()
	v := b.vp()
	if v == nil {
		return ErrNotReady
	}
	if err := b.callOnline(); err != nil {
		return err
	}
	return callLinkError(fn(ctx, v))
}

// callLinkError says what the UI has to know about an error of the call
// manager, which has WhatsApp's code in its text.
func callLinkError(err error) error {
	for cause, is := range map[error]error{
		voip.ErrLinkUnknown:  model.ErrCallLinkInvalid,
		voip.ErrLinkFull:     model.ErrCallFull,
		voip.ErrLinkRefused:  model.ErrCallLinkRefused,
		voip.ErrLinkOver:     model.ErrCallLinkOver,
		voip.ErrInCall:       model.ErrNotAllowed,
		voip.ErrAdmitBusy:    model.ErrNotAllowed,
		voip.ErrAdmitUnclear: model.ErrCallUnclear,
		voip.ErrAdmitRefused: model.ErrCallLinkRefused,
		voip.ErrNoActiveCall: model.ErrNotAllowed,
		voip.ErrNotWaiting:   model.ErrNotFound,
	} {
		if errors.Is(err, cause) {
			return fmt.Errorf("%w: %w", is, err)
		}
	}
	return markOffline(err)
}

// CreateCallLink makes a new link to a voice or video call. See
// model.CallLinkService. Performs network I/O; never call it on the GTK main
// thread.
func (b *Backend) CreateCallLink(ctx context.Context, video bool) (string, error) {
	link := model.CallLink{Video: video}
	err := b.linkOp(ctx, func(ctx context.Context, v *voip.Manager) (err error) {
		link.Token, err = createCallLink(v, ctx, video)
		return err
	})
	if err != nil {
		return "", err
	}
	url := link.URL()
	if _, err := model.ParseCallLink(url); err != nil { // nobody could follow it
		b.log.Warnf("WhatsApp made a call link of an unknown form (%d characters)", len(link.Token))
		return "", fmt.Errorf("%w: unknown form", model.ErrCallLinkRefused)
	}
	return url, nil
}

// CallLinkInfo asks WhatsApp about a link without joining. See
// model.CallLinkService. Performs network I/O; never call it on the GTK main
// thread.
func (b *Backend) CallLinkInfo(ctx context.Context, url string) (model.CallLinkInfo, error) {
	link, err := model.ParseCallLink(url)
	if err != nil {
		return model.CallLinkInfo{}, err
	}
	var l voip.Link
	err = b.linkOp(ctx, func(ctx context.Context, v *voip.Manager) (err error) {
		l, err = lookAtCallLink(v, ctx, link.Token, link.Video)
		return err
	})
	if err != nil {
		return model.CallLinkInfo{}, err
	}
	_, creator := b.linkCreator(l.Creator, l.Phone)
	return model.CallLinkInfo{URL: link.URL(), Video: l.Video, Creator: creator, Approval: l.Approval}, nil
}

// JoinCallLink joins the call of a link, or asks to be let in. See
// model.CallLinkService: the camera stays off until SetCallCamera. Performs
// network and audio I/O; never call it on the GTK main thread.
func (b *Backend) JoinCallLink(ctx context.Context, url string) error {
	link, err := model.ParseCallLink(url)
	if err != nil {
		return err
	}
	return b.linkOp(ctx, func(ctx context.Context, v *voip.Manager) error {
		return joinCallLink(v, ctx, link.Token, link.Video)
	})
}

// AdmitToCall lets somebody who waits into the call callID, or declines them, and
// waits until WhatsApp has confirmed it. An error matching model.ErrNotFound: they do
// not wait any more; model.ErrCallUnclear: it may have been done or not. See
// model.CallLinkService. Performs network I/O; never call it on the GTK main
// thread.
func (b *Backend) AdmitToCall(ctx context.Context, callID, personID string, admit bool) error {
	return b.linkOp(ctx, func(ctx context.Context, v *voip.Manager) error {
		return admitToCall(v, ctx, callID, personID, admit)
	})
}

// linkCreator is who made a link, as callPerson; "" when that is not known.
func (b *Backend) linkCreator(jid, phone string) (string, string) {
	if jid == "" {
		return "", ""
	}
	return b.callPerson(jid, phone)
}

// linkCall completes a call that we joined by a link: it has no chat, and is
// named after whoever made the link.
func (b *Backend) linkCall(c model.Call, l *voip.LinkCall) model.Call {
	c.Group.Link = true
	c.ChatJID = ""
	c.PeerJID, c.Name = b.linkCreator(l.Creator, l.Phone)
	for _, p := range l.Waiting {
		jid, name := b.callPerson(p.JID, p.Phone)
		c.Waiting = append(c.Waiting, model.CallPerson{ID: p.JID, JID: jid, Name: name})
		nameStranger(&c.Waiting[len(c.Waiting)-1], p)
	}
	return c
}

// nameStranger names somebody in a call of whom we know nothing by what they
// call themselves, marked with a tilde. A guest has nothing but that name.
func nameStranger(p *model.CallPerson, from voip.Person) {
	name := givenName(from.Name)
	switch {
	case from.Guest:
		p.Guest, p.JID, p.Name = true, "", name
	case p.Name == "" && name != "":
		p.Name = "~ " + name
	}
}

// maxGivenName is how many characters of a name that a stranger typed are shown.
const maxGivenName = 40

// givenName is a name that a stranger typed, fit to be shown: on one line, short,
// and without anything that changes how the text around it reads.
func givenName(s string) string {
	s = strings.Join(strings.Fields(model.CardDisplayText(s, false)), " ")
	if blankName(s) {
		return ""
	}
	if r := []rune(s); len(r) > maxGivenName {
		s = strings.TrimSpace(string(r[:maxGivenName-1])) + "…"
	}
	return s
}
