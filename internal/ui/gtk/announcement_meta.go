package gtkui

import (
	"context"
	"log"
	"strings"
	"unicode"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Who writes in a community's announcement group. Most members do not know
// the admins who post there, so the header of a received bubble says more
// than a name: whether the name is one the user saved, the phone number of
// a sender who is not in the address book, and "Community admin". Names
// and numbers come from the local contact store (once per sender and
// login), the admins from the group's member list (once per group, and
// again when the group changes). A row only reads what is known here; the
// headers on screen follow when an answer arrives.

const announcementMetaID = "announcement.meta"

// announcementMeta is what is known about the senders of announcements
// (Host.Ext: dropped at logout). Main thread only.
type announcementMeta struct {
	h      *Host
	people map[string]*model.ContactIdentity // by sender; nil while it is looked up
	admins map[string]*communityAdmins       // by announcement group
}

// communityAdmins are the admins in the member list of an announcement
// group.
type communityAdmins struct {
	community string
	jids      map[string]bool // nil: not known, nobody is called an admin
	seq       int             // lookups started; only the newest one's answer counts
	failed    bool            // the last lookup failed: asked again when connected
}

func init() { registerAnnouncementMeta() }

func registerAnnouncementMeta() {
	registerEventHandler(model.EventGroupUpdate, announcementMetaID, func(h *Host, ev model.Event) {
		a, _ := h.Ext(announcementMetaID, nil).(*announcementMeta)
		if a == nil || ev.ChatID == "" {
			return
		}
		for id, g := range a.admins {
			if ev.ChatID == id || ev.ChatID == g.community {
				a.loadAdmins(id, g)
			}
		}
	})
	registerEventHandler(model.EventStatus, announcementMetaID, func(h *Host, ev model.Event) {
		a, _ := h.Ext(announcementMetaID, nil).(*announcementMeta)
		if a == nil || ev.Status != model.LoginConnected {
			return
		}
		for id, g := range a.admins {
			if g.failed {
				a.loadAdmins(id, g)
			}
		}
	})
}

func announcementMetaOf(h *Host) *announcementMeta {
	return hostExt(h, announcementMetaID, func() *announcementMeta {
		return &announcementMeta{h: h, people: map[string]*model.ContactIdentity{}, admins: map[string]*communityAdmins{}}
	})
}

// person is what the contact store knows about jid; nil while it is not
// known yet (its first use starts the lookup).
func (a *announcementMeta) person(jid string) *model.ContactIdentity {
	if id, asked := a.people[jid]; asked || jid == "" {
		return id
	}
	svc, ok := a.h.Backend().(model.ContactIdentityService)
	if !ok {
		return nil
	}
	if len(a.people) >= maxNames {
		clear(a.people)
	}
	a.people[jid] = nil
	ctx, post := ctxOf(a.h.Context()), hostPost(a.h)
	go func() {
		id, err := svc.ContactIdentity(ctx, jid)
		if err != nil && ctx.Err() == nil {
			log.Printf("announcement sender %s: %v", jid, err)
		}
		post(func() {
			a.people[jid] = &id
			a.refresh()
		})
	}()
	return nil
}

// isAdmin reports whether the member list of chat, an announcement group,
// names jid as an admin: false while the list is not known. Its first use
// starts the lookup.
func (a *announcementMeta) isAdmin(chat model.Chat, jid string) bool {
	g := a.admins[chat.ID]
	if g == nil {
		g = &communityAdmins{community: chat.ParentJID}
		a.admins[chat.ID] = g
		a.loadAdmins(chat.ID, g)
	}
	return g.jids[jid]
}

// loadAdmins reads the member list of announcement group id. Who was an
// admin before stays one until the answer is there; after a failure nobody
// is, because that may have been what changed.
func (a *announcementMeta) loadAdmins(id string, g *communityAdmins) {
	svc, ok := a.h.Backend().(model.GroupService)
	if !ok {
		return
	}
	g.seq++
	seq, post := g.seq, hostPost(a.h)
	ctx, cancel := context.WithTimeout(ctxOf(a.h.Context()), sendLockTimeout)
	go func() {
		defer cancel()
		info, err := svc.GroupDetails(ctx, id)
		if err != nil && ctx.Err() == nil {
			log.Printf("announcement group %s: %v", id, err)
		}
		jids := map[string]bool{}
		for _, m := range info.Members {
			if m.JID != "" && (m.IsAdmin || m.IsSuperAdmin) {
				jids[m.JID] = true
			}
		}
		post(func() {
			if g.seq != seq {
				return
			}
			if g.failed = err != nil; g.failed {
				jids = nil
			}
			g.jids = jids
			a.refresh()
		})
	}()
}

// refresh shows what is known now in the headers on screen.
func (a *announcementMeta) refresh() {
	if cur, _ := a.h.Ext(announcementMetaID, nil).(*announcementMeta); cur != a || a.h.chat == nil {
		return // logged out since
	}
	for _, w := range a.h.chat.bound {
		if w.msg != nil && w.annHeader != nil && w.annHeader.Visible() {
			w.showAnnouncementHeader(true, w.msg)
		}
	}
}

// announcementSender is the sender line of an announcement: the name and
// the phone number beside it ("" for none). Only a name from the address
// book stands alone. Any other was chosen by the sender, who could call
// themselves anything: it is marked "~" and has the number beside it. shown
// is the name the rest of the app has for the sender, id what the contact
// store says (nil: not known yet).
func announcementSender(id *model.ContactIdentity, shown string) (name, phone string) {
	shown = plainName(shown)
	if id == nil {
		return senderName(shown), ""
	}
	if name = plainName(id.Name); name != "" {
		return name, ""
	}
	phone = plainName(id.Phone)
	if name = plainName(id.PushName); name == "" && isRealName(shown) {
		name = shown
	}
	switch {
	case name != "":
		return "~ " + name, phone
	case phone != "":
		return phone, ""
	}
	return senderName(shown), ""
}

// plainName is a name on one line, without control characters and without
// the marks that turn the text around them the other way.
func plainName(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		switch {
		case unicode.Is(unicode.Bidi_Control, r):
			return -1
		case unicode.IsControl(r), r == '\u2028', r == '\u2029':
			return ' '
		}
		return r
	}, s))
}
