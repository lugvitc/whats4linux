package gtkui

import (
	"errors"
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
)

// infoKindOf reports which panel chat gets: direct chats show contact
// info, groups (community sub-groups included) group info; channels,
// broadcast lists, status and community parents have none.
func infoKindOf(chat model.Chat) (infoKind, bool) {
	if strings.TrimSpace(chat.ID) == "" {
		return 0, false
	}
	switch chat.Kind {
	case model.ChatDirect:
		if strings.HasSuffix(chat.ID, "@broadcast") || strings.HasSuffix(chat.ID, "@newsletter") {
			return 0, false
		}
		return infoContact, true
	case model.ChatGroup:
		if chat.IsParent {
			return 0, false
		}
		return infoGroup, true
	}
	return 0, false
}

// infoTitle is the side panel title (a msgid).
func infoTitle(k infoKind) string {
	if k == infoGroup {
		return "Group info"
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
	if k == infoGroup {
		return i18n.T("Report group")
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
	Title, Body, Confirm, Check string // Check "" = no checkbox
	Danger                      bool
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

// reportConfirm is the report dialog; its checkbox also blocks the
// contact or exits the group (canExit false: no checkbox for a group we
// already left).
func reportConfirm(k infoKind, name string, canExit bool) confirmSpec {
	s := confirmSpec{
		Title:   i18n.Tf("Report %s?", name),
		Body:    i18n.T("The last 5 messages will be sent to WhatsApp."),
		Confirm: i18n.T("Report"),
		Danger:  true,
	}
	switch {
	case k == infoContact:
		s.Check = i18n.T("Also block contact")
	case canExit:
		s.Check = i18n.T("Also exit group")
	}
	return s
}

// reportOutcome is the toast after a report: the report result, then the
// ticked extra action's (extra "" = none). ErrUnsupported reads
// "Reporting isn't available."; the extra action ran regardless.
func reportOutcome(reportErr error, extra string, extraErr error) string {
	var parts []string
	switch {
	case reportErr == nil:
		parts = append(parts, i18n.T("Report sent."))
	case errors.Is(reportErr, model.ErrUnsupported):
		parts = append(parts, i18n.T("Reporting isn't available."))
	default:
		parts = append(parts, i18n.T("Couldn't report. Try again."))
	}
	if extra != "" {
		parts = append(parts, extraOutcome(extra, extraErr))
	}
	return strings.Join(parts, " ")
}

// Extra actions of the report dialog and their outcome texts.
const (
	extraBlock = "block"
	extraExit  = "exit"
)

func extraOutcome(extra string, err error) string {
	switch {
	case extra == extraBlock && err == nil:
		return i18n.T("Contact blocked.")
	case extra == extraBlock:
		return i18n.T("Couldn't block the contact.")
	case err == nil:
		return i18n.T("You left the group.")
	}
	return i18n.T("Couldn't exit the group.")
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
