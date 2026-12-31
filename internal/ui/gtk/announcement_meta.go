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
	registerEventHandler(model.EventGroupUpdate, announcementMetaEvent, func(h *Host, ev model.Event) {
		id := ev.ChatID
		if id == "" && ev.Group != nil {
			id = ev.Group.JID
		}
		if id != "" {
			invalidateAnnouncementGroup(h, id)
		}
	})
	registerEventHandler(model.EventChatUpdate, announcementMetaEvent, func(h *Host, ev model.Event) {
		if ev.Chat == nil || !announcementChatUpdateRelevant(ev.Chat) {
			return
		}
		id := ev.Chat.ID
		if id == "" {
			id = ev.ChatID
		}
		if id != "" {
			invalidateAnnouncementGroup(h, id)
		}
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
	groups     map[string]*announcementGroup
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

// announcementGroup is the cached roster or in-flight lookup of one
// announcement chat (to recognise community admins).
type announcementGroup struct {
	chatID  string
	info    model.GroupInfo
	loaded  bool
	pending bool
	cancel  context.CancelFunc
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
		groups:     map[string]*announcementGroup{},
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
	for _, g := range s.groups {
		if g.cancel != nil {
			g.cancel()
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

// announcementGroup returns chatID's cached roster (empty while the first
// lookup runs) and starts that lookup when needed. Only announcement
// chats in an open ChatView query the backend.
func (s *announcementMetaState) announcementGroup(h *Host, chatID string) *announcementGroup {
	if s == nil || chatID == "" {
		return nil
	}
	if g, ok := s.groups[chatID]; ok {
		return g
	}
	g := &announcementGroup{chatID: chatID, pending: true}
	s.groups[chatID] = g
	svc, ok := h.Backend().(model.GroupService)
	if !ok {
		g.pending, g.loaded = false, true
		return g
	}
	s.startGroup(h, svc, g)
	return g
}

func (s *announcementMetaState) startGroup(h *Host, svc model.GroupService, g *announcementGroup) {
	ctx, cancel := context.WithCancel(s.ctx)
	g.cancel = cancel
	chatID := g.chatID
	post := hostPost(h)
	go func() {
		defer cancel()
		info, err := svc.GroupDetails(ctx, chatID)
		if err != nil {
			if ctx.Err() == nil {
				log.Printf("announcement group %s: %v", chatID, err)
			}
			info = model.GroupInfo{}
		}
		post(func() { s.applyGroup(g, info) })
	}()
}

func (s *announcementMetaState) applyGroup(g *announcementGroup, info model.GroupInfo) {
	if s == nil || s.closed || s.host == nil || announcementSession(s.host) != s.session {
		return
	}
	if cur, _ := s.host.ext[announcementMetaExtKey].(*announcementMetaState); cur != s {
		return
	}
	if cur := s.groups[g.chatID]; cur != g {
		return
	}
	g.pending = false
	g.loaded = true
	g.info = info
	refreshAnnouncementRows(s.host)
}

// invalidateAnnouncementGroup drops chatID's cached roster and cancels its
// lookup; bound announcement rows ask again. Main thread.
func invalidateAnnouncementGroup(h *Host, chatID string) {
	if h == nil || h.chat == nil || h.chat.ctl == nil || chatID == "" {
		return
	}
	s, ok := h.ext[announcementMetaExtKey].(*announcementMetaState)
	if !ok || s == nil {
		return
	}
	if s.closed || s.host != h || s.session != announcementSession(h) {
		s.close()
		delete(h.ext, announcementMetaExtKey)
		return
	}
	g := s.groups[chatID]
	if g == nil {
		return
	}
	if g.cancel != nil {
		g.cancel()
	}
	delete(s.groups, chatID)
	refreshAnnouncementRows(h)
}

// announcementChatUpdateRelevant reports whether an EventChatUpdate
// carries group metadata that may change a cached roster (a partial chat
// summary with only its ID and name is not relevant).
func announcementChatUpdateRelevant(c *model.Chat) bool {
	if c == nil {
		return false
	}
	return c.Kind != model.ChatDirect || c.IsDefaultSub || c.ParentJID != ""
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

// announcementRole is the second header line: the community admin role
// when the open chat is a community's announcement group, m is received
// and its sender is a known admin in the cached roster.
func (w *timelineRow) announcementRole(m *model.Message) string {
	if m == nil || m.FromMe || w == nil || w.c == nil {
		return ""
	}
	chat := w.boundChat()
	if chat.Kind != model.ChatGroup || !chat.IsDefaultSub || chat.ID == "" {
		return ""
	}
	h := w.c.host()
	if h == nil || h.chat == nil {
		return ""
	}
	s := announcementMetaFor(h)
	if s == nil {
		return ""
	}
	g := s.announcementGroup(h, chat.ID)
	return announcementRoleLabel(chat, m, g)
}

// announcementRoleLabel formats the role line from cached metadata.
func announcementRoleLabel(chat model.Chat, m *model.Message, g *announcementGroup) string {
	if chat.Kind != model.ChatGroup || !chat.IsDefaultSub || m == nil || m.FromMe {
		return ""
	}
	if g == nil || !g.loaded || !announcementMemberIsAdmin(g.info, m.SenderID) {
		return ""
	}
	return i18n.T("Community admin")
}

// announcementMemberIsAdmin reports whether sender is a known admin in
// info's Members (never inferred from announce/send permissions).
func announcementMemberIsAdmin(info model.GroupInfo, sender string) bool {
	sender = announcementJID(sender)
	if sender == "" {
		return false
	}
	for _, member := range info.Members {
		if !member.IsAdmin && !member.IsSuperAdmin {
			continue
		}
		if announcementJID(member.JID) == sender {
			return true
		}
	}
	return false
}

// announcementJID normalises a user JID for conservative comparison: the
// device suffix is dropped and the domain is case-folded. Other forms
// (phone-number and LID addresses) stay distinct.
func announcementJID(jid string) string {
	jid = strings.TrimSpace(jid)
	if jid == "" {
		return ""
	}
	user, domain, ok := strings.Cut(jid, "@")
	if !ok {
		return ""
	}
	if i := strings.IndexByte(user, ':'); i >= 0 {
		user = user[:i]
	}
	if user == "" || domain == "" {
		return ""
	}
	return user + "@" + strings.ToLower(domain)
}
