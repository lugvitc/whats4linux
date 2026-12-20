package gtkui

import (
	"fmt"
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Pure helpers of the chat info panel (React ChatInfo.tsx).

// infoKind is what the info panel shows.
type infoKind int

const (
	infoContact infoKind = iota
	infoGroup
	infoChannel
)

// infoKindOf reports which panel chat gets: direct chats show contact
// info, groups (community sub-groups included) group info, channels
// channel info; broadcast lists, status and community parents have none.
func infoKindOf(chat model.Chat) (infoKind, bool) {
	if strings.TrimSpace(chat.ID) == "" {
		return 0, false
	}
	if strings.HasSuffix(chat.ID, "@newsletter") {
		return infoChannel, true
	}
	switch chat.Kind {
	case model.ChatDirect:
		if strings.HasSuffix(chat.ID, "@broadcast") {
			return 0, false
		}
		return infoContact, true
	case model.ChatGroup:
		if chat.IsParent {
			return 0, false
		}
		return infoGroup, true
	case model.ChatNewsletter:
		return infoChannel, true
	}
	return 0, false
}

// hasDisappearingTimer reports whether chat can have a disappearing-
// messages timer: the direct chats and groups with an info panel, never a
// channel (its info panel has no timer row).
func hasDisappearingTimer(chat model.Chat) bool {
	k, ok := infoKindOf(chat)
	return ok && k != infoChannel
}

// infoTitle is the side panel title (a msgid).
func infoTitle(k infoKind) string {
	switch k {
	case infoGroup:
		return "Group info"
	case infoChannel:
		return "Channel info"
	}
	return "Contact info"
}

// contactDisplayName is the profile name of a contact: the saved name,
// "~ push name", the fallback (the chat name), else the phone number.
func contactDisplayName(ci model.ContactInfo, fallback string) string {
	if n := strings.TrimSpace(ci.Name); n != "" {
		return n
	}
	if n := strings.TrimSpace(ci.PushName); n != "" {
		return "~ " + n
	}
	if n := strings.TrimSpace(fallback); n != "" {
		return n
	}
	return ci.Phone
}

// contactActionName names a contact in action rows and dialogs ("Block
// Alice"): the saved name, the phone number, the fallback, else
// "contact" (React: full_name || phno || "contact").
func contactActionName(ci model.ContactInfo, fallback string) string {
	for _, s := range []string{ci.Name, ci.Phone, fallback} {
		if s = strings.TrimSpace(s); s != "" {
			return s
		}
	}
	return i18n.T("contact")
}

// contactPhone is the phone number shown for jid: ci.Phone, else
// "+digits" of a phone-number JID; "" for LID-only contacts.
func contactPhone(ci model.ContactInfo, jid string) string {
	if p := strings.TrimSpace(ci.Phone); p != "" {
		return p
	}
	return view.Member{JID: jid}.Number()
}

// aboutText is the About row text (React shows "No about info").
func aboutText(ci model.ContactInfo) string {
	if a := strings.TrimSpace(ci.About); a != "" {
		return a
	}
	return i18n.T("No about info")
}

// blockLabel is the contact action row ("Block Alice" / "Unblock Alice").
func blockLabel(name string, blocked bool) string {
	if blocked {
		return i18n.Tf("Unblock %s", name)
	}
	return i18n.Tf("Block %s", name)
}

// reportLabel is the report action row.
func reportLabel(k infoKind) string {
	switch k {
	case infoGroup:
		return i18n.T("Report group")
	case infoChannel:
		return i18n.T("Report channel")
	}
	return i18n.T("Report contact")
}

// disappearingLabel names a disappearing-messages timer ("Off", "24
// hours", "7 days", "90 days"); other values are rounded to days or
// hours.
func disappearingLabel(d time.Duration) string {
	switch {
	case d <= 0:
		return i18n.T("Off")
	case d%(24*time.Hour) == 0 && d > 24*time.Hour:
		n := int(d / (24 * time.Hour))
		return fmt.Sprintf(i18n.N("%d day", "%d days", n), n)
	}
	n := max(int((d+time.Hour/2)/time.Hour), 1)
	return fmt.Sprintf(i18n.N("%d hour", "%d hours", n), n)
}

// confirmSpec describes a confirmation dialog (showConfirm).
type confirmSpec struct {
	Title, Body string
	Confirm     string // "" = no confirm button (a notice)
	Cancel      string // "" = "Cancel"
	Check       string // "" = no checkbox
	Danger      bool   // the confirm button is destructive
	SafeDefault bool   // Enter and the initial focus pick Cancel, not Confirm
}

// blockConfirm is the block/unblock dialog for name.
func blockConfirm(name string, blocked bool) confirmSpec {
	if blocked {
		return confirmSpec{Title: i18n.Tf("Unblock %s?", name), Confirm: i18n.T("Unblock")}
	}
	return confirmSpec{
		Title:   i18n.Tf("Block %s?", name),
		Body:    i18n.T("Blocked contacts will no longer be able to call you or send you messages."),
		Confirm: i18n.T("Block"),
		Danger:  true,
	}
}

// exitConfirm is the exit-group dialog.
func exitConfirm(name string) confirmSpec {
	return confirmSpec{
		Title:   i18n.Tf("Exit \"%s\"?", name),
		Body:    i18n.T("Only group admins will be notified that you left the group."),
		Confirm: i18n.T("Exit group"),
		Danger:  true,
	}
}

// reportNotice is what Report shows: whats4linux cannot report chats
// (user decision), so it says so, points to the phone, and offers the
// alternative (block the contact / exit the group) when alt is true.
// Nothing is sent to WhatsApp.
func reportNotice(k infoKind, name string, alt bool) confirmSpec {
	s := confirmSpec{
		Title:       i18n.T("Reporting isn't available"),
		Cancel:      i18n.T("OK"),
		SafeDefault: true,
	}
	if k == infoGroup {
		s.Body = i18n.Tf("whats4linux can't report chats. To report \"%s\", open the group in WhatsApp on your phone and report it there.", name)
		if alt {
			s.Confirm, s.Danger = i18n.T("Exit group"), true
		}
		return s
	}
	if k == infoChannel {
		s.Body = i18n.Tf("whats4linux can't report chats. To report \"%s\", open the channel in WhatsApp on your phone and report it there.", name)
		return s
	}
	s.Body = i18n.Tf("whats4linux can't report chats. To report %s, open the chat in WhatsApp on your phone and report it there.", name)
	if alt {
		s.Confirm, s.Danger = i18n.T("Block contact"), true
	}
	return s
}

// infoState is the main-thread cache of block and membership state shared
// by the info panel and the chat banner (per account: kept in Host.Ext).
type infoState struct {
	blocked map[string]bool // user JID → blocked
	left    map[string]bool // group JID → no longer a participant
}

func newInfoState() *infoState {
	return &infoState{blocked: map[string]bool{}, left: map[string]bool{}}
}

// setBlocked records jid's block state; it reports a change.
func (s *infoState) setBlocked(jid string, on bool) bool {
	if jid == "" {
		return false
	}
	old, known := s.blocked[jid]
	s.blocked[jid] = on
	return !known || old != on
}

// setLeft records whether we left group chatID; it reports a change.
func (s *infoState) setLeft(chatID string, on bool) bool {
	if chatID == "" {
		return false
	}
	old, known := s.left[chatID]
	s.left[chatID] = on
	return !known || old != on
}

// apply folds an event into the state: EventBlockChanged (JID, Enabled)
// and EventGroupUpdate with Group (SelfIsMember). It returns the chat or
// user it concerns and whether its state changed.
func (s *infoState) apply(ev model.Event) (chatID string, changed bool) {
	switch ev.Type {
	case model.EventBlockChanged:
		return ev.JID, s.setBlocked(ev.JID, ev.Enabled)
	case model.EventGroupUpdate:
		id := ev.ChatID
		if id == "" && ev.Group != nil {
			id = ev.Group.JID
		}
		if ev.Group == nil {
			return id, false
		}
		return id, s.setLeft(id, !ev.Group.SelfIsMember)
	}
	return "", false
}

// infoStateKey is the Host.Ext key of the account's infoState.
const infoStateKey = "m5.info.state"

// infoStateOf returns h's infoState.
func infoStateOf(h *Host) *infoState { return hostExt(h, infoStateKey, newInfoState) }
