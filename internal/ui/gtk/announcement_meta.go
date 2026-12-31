package gtkui

import (
	"context"
	"log"
	"strings"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// Announcement metadata: the sender identity and admin role shown atop
// received bubbles in a community's announcement group. Lookups run off
// the GTK main thread and are cached for one login session.

const (
	announcementMetaExtKey = "announcement.meta"
	announcementMetaEvent  = "announcement-meta"
)

func init() { registerAnnouncementMeta() }

// registerAnnouncementMeta registers the announcement metadata handlers
// (init; tests call it after isolateExtensions).
func registerAnnouncementMeta() {
	registerEventHandler(model.EventLoggedOut, announcementMetaEvent, func(h *Host, _ model.Event) {
		closeAnnouncementMeta(h)
	})
}

// announcementMetaState is one login session's cached announcement
// identities (Host.Ext, dropped at logout). Main-thread only.
type announcementMetaState struct {
	host    *Host
	session int64
	ctx     context.Context
	cancel  context.CancelFunc
	closed  bool

	identities map[string]*announcementIdentity
}

// announcementIdentity is the cached result or in-flight lookup of one
// sender's local identity.
type announcementIdentity struct {
	jid      string
	identity model.ContactIdentity
	loaded   bool
	pending  bool
	cancel   context.CancelFunc
}

// announcementSession is the chat view's login-session generation.
func announcementSession(h *Host) int64 {
	if h == nil || h.chat == nil || h.chat.ctl == nil {
		return 0
	}
	return h.chat.ctl.session.Load()
}

// announcementMetaFor returns the current session's metadata state,
// replacing (and closing) one left from an earlier session.
func announcementMetaFor(h *Host) *announcementMetaState {
	if h == nil || h.chat == nil || h.chat.ctl == nil {
		return nil
	}
	session := announcementSession(h)
	if cur, ok := h.ext[announcementMetaExtKey].(*announcementMetaState); ok {
		if !cur.closed && cur.host == h && cur.session == session {
			return cur
		}
		cur.close()
	}
	parent := ctxOf(h.Context())
	ctx, cancel := context.WithCancel(parent)
	s := &announcementMetaState{
		host: h, session: session, ctx: ctx, cancel: cancel,
		identities: map[string]*announcementIdentity{},
	}
	if h.ext == nil {
		h.ext = map[string]any{}
	}
	h.ext[announcementMetaExtKey] = s
	return s
}

func (s *announcementMetaState) close() {
	if s == nil || s.closed {
		return
	}
	s.closed = true
	for _, e := range s.identities {
		if e.cancel != nil {
			e.cancel()
		}
	}
	if s.cancel != nil {
		s.cancel()
	}
}

// closeAnnouncementMeta cancels lookups and drops the state (logout).
func closeAnnouncementMeta(h *Host) {
	if h == nil {
		return
	}
	if s, ok := h.ext[announcementMetaExtKey].(*announcementMetaState); ok {
		s.close()
		delete(h.ext, announcementMetaExtKey)
	}
}

// announcementIdentity returns jid's cached identity (zero while the first
// lookup runs) and starts that lookup when needed. Component rows without
// a ChatView get no async lookup.
func (w *timelineRow) announcementIdentity(jid string) model.ContactIdentity {
	if jid == "" || w == nil || w.c == nil {
		return model.ContactIdentity{}
	}
	h := w.c.host()
	if h == nil || h.chat == nil {
		return model.ContactIdentity{}
	}
	s := announcementMetaFor(h)
	if s == nil {
		return model.ContactIdentity{}
	}
	if e, ok := s.identities[jid]; ok {
		return e.identity
	}
	e := &announcementIdentity{jid: jid, pending: true}
	s.identities[jid] = e
	svc, ok := h.Backend().(model.ContactIdentityService)
	if !ok {
		e.pending, e.loaded = false, true
		return model.ContactIdentity{}
	}
	s.startIdentity(h, svc, e)
	return model.ContactIdentity{}
}

func (s *announcementMetaState) startIdentity(h *Host, svc model.ContactIdentityService, e *announcementIdentity) {
	ctx, cancel := context.WithCancel(s.ctx)
	e.cancel = cancel
	jid := e.jid
	post := hostPost(h)
	go func() {
		defer cancel()
		id, err := svc.ContactIdentity(ctx, jid)
		if err != nil {
			if ctx.Err() == nil {
				log.Printf("announcement identity %s: %v", jid, err)
			}
			id = model.ContactIdentity{}
		}
		post(func() { s.applyIdentity(e, id) })
	}()
}

func (s *announcementMetaState) applyIdentity(e *announcementIdentity, id model.ContactIdentity) {
	if s == nil || s.closed || s.host == nil || announcementSession(s.host) != s.session {
		return
	}
	if cur, _ := s.host.ext[announcementMetaExtKey].(*announcementMetaState); cur != s {
		return
	}
	if cur := s.identities[e.jid]; cur != e {
		return
	}
	e.pending = false
	e.loaded = true
	e.identity = id
	refreshAnnouncementRows(s.host)
}

// refreshAnnouncementRows re-renders the sender header of every bound
// announcement row (after a lookup result).
func refreshAnnouncementRows(h *Host) {
	if h == nil || h.chat == nil || h.chat.ctl == nil {
		return
	}
	v := h.chat
	for key, w := range v.bound {
		if w == nil || w.msg == nil || w.key != key || !w.row.HasCSSClass("announcement") {
			continue
		}
		if r, ok := v.byKey[key]; !ok || r.Msg == nil || r.Msg.ID != w.msg.ID {
			continue
		}
		w.refreshAnnouncementHeader()
	}
}

// refreshAnnouncementHeader re-renders w's header from cached metadata.
func (w *timelineRow) refreshAnnouncementHeader() {
	if w == nil || w.msg == nil || w.msg.FromMe || w.annHeader == nil || !w.annHeader.Visible() {
		return
	}
	chat := w.boundChat()
	if chat.Kind != model.ChatGroup || !chat.IsDefaultSub {
		return
	}
	w.showAnnouncementHeader(true, w.msg)
}

// announcementClean makes a value a single valid-UTF-8 line.
func announcementClean(s string) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	s = strings.ReplaceAll(s, "\x00", "")
	return strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(s)
}

// announcementField is a trimmed identity field (saved or push name,
// phone).
func announcementField(s string) string {
	return strings.TrimSpace(announcementClean(s))
}

// announcementIdentityLabel formats the sender header's first line and
// the phone suffix from a local identity and the resolved sender name.
func announcementIdentityLabel(id model.ContactIdentity, resolved string) (label, phone string) {
	phone = announcementField(id.Phone)
	saved := announcementField(id.Name)
	push := announcementField(id.PushName)
	resolved = announcementClean(resolved)
	switch {
	case saved != "":
		label = saved
	case push != "":
		label = announcementTilde(push)
	case isRealName(resolved):
		label = resolved
	case phone != "":
		label = phone
	default:
		label = i18n.T("~ Unknown")
	}
	if phone != "" && label != phone {
		label += " " + phone
	}
	return label, phone
}

// announcementTilde prefixes a push name with "~ " unless it already has
// the marker.
func announcementTilde(name string) string {
	if strings.HasPrefix(name, "~") {
		return name
	}
	return "~ " + name
}

// announcementRole is the second header line (the community admin role,
// when known). Phase 2 always has no role metadata.
func (w *timelineRow) announcementRole(*model.Message) string {
	return ""
}
