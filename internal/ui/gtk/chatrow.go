package gtkui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Chat-row geometry copied from ChatScreen.tsx ChatListItemContent.
const (
	rowAvatarSize = 48
	rowIconSize   = 14
)

// chatRow is one recycled chat-list row (ChatScreen.tsx ChatListItemContent):
//
//	[avatar]  name ............ [muted] time
//	          preview ......... [pin] [badge | dot]

// The badge shows the unread count; a chat marked unread (on any device)
// with no count shows a small dot instead (.unread-dot). Either turns the
// time green.
type chatRow struct {
	root                 *gtk.Box
	text                 *gtk.Box
	top                  *gtk.Box
	parentLine           *gtk.Box
	parent               *gtk.Label
	pair                 *communityPair
	host                 *Host
	avatar               *Avatar
	name                 *gtk.Label
	time                 *gtk.Label
	preview              *gtk.Label
	sender               *gtk.Label
	media                *mediaIcon
	ticks                *gtk.DrawingArea
	callVoice, callVideo *gtk.DrawingArea
	status               model.MessageStatus
	badge                *gtk.Label
	replayBadge          func()
	unread               int
	seen                 *unreadMemory // the list's per-chat unread memory (nil: compare with the row's last chat)
	dot                  *gtk.Box      // marked-unread dot (shown when Unread == 0)
	replayDot            func()
	pin                  *gtk.DrawingArea
	muted                *gtk.DrawingArea
	archTag              *gtk.Label // "Archived": an archived chat found by a search of the main list

	id                   string        // chat bound to the row
	avatarID, avatarName string        // what the avatar currently shows
	names                view.NameFunc // mention names in the preview (nil = "@<digits>")
	item                 *gtk.ListItem // the list item showing the row (accessible label)
	a11y                 string        // accessible name of the bound chat (see rowAccessibleName)
}

func newChatRow(c *Context) *chatRow {
	r := newChatSummary()
	r.host = c.host()
	r.avatar = NewAvatar(c, "", "", rowAvatarSize)
	av := gtk.BaseWidget(r.avatar.Root)
	av.SetVAlign(gtk.AlignCenter)
	av.SetVisible(false) // shown on first bind

	r.root.Prepend(r.avatar.Root)
	return r
}

// Shared by the inbox and community lists. The caller provides the avatar.
func newChatSummary() *chatRow {
	r := &chatRow{}
	r.name = newRowLabel("chat-name")
	r.name.SetHExpand(true)
	r.name.SetVAlign(gtk.AlignBaseline)

	r.muted = newIcon(iconMutedBell, rowIconSize, "chat-muted")
	r.time = newRowLabel("chat-time")
	r.time.SetEllipsize(pango.EllipsizeNone)
	r.time.SetVAlign(gtk.AlignBaseline)

	top := gtk.NewBox(gtk.OrientationHorizontal, 4)
	top.AddCSSClass("chat-row-top")
	top.Append(r.name)
	r.top = top
	top.Append(r.time)

	r.preview = newRowLabel("chat-preview")
	r.preview.SetHExpand(true)

	r.archTag = gtk.NewLabel(i18n.T("Archived"))
	r.archTag.AddCSSClass("chat-archived-tag")
	r.archTag.SetVAlign(gtk.AlignCenter)
	r.archTag.SetVisible(false)

	r.pin = newIcon(iconPin, rowIconSize, "chat-pin")
	r.badge = gtk.NewLabel("")
	r.badge.AddCSSClass("chat-badge")
	// The badge and dot pop when the chat's count changes, not on every
	// map (returning from Archived, a tab switch, scrolling): see bind.
	r.replayBadge = entranceReplay(r.badge)
	r.badge.SetVAlign(gtk.AlignCenter)
	r.badge.SetJustify(gtk.JustifyCenter)
	r.dot = gtk.NewBox(gtk.OrientationHorizontal, 0)
	r.dot.AddCSSClass("unread-dot")
	r.replayDot = entranceReplay(r.dot)
	r.dot.SetVAlign(gtk.AlignCenter)
	r.dot.SetHAlign(gtk.AlignCenter)
	r.dot.SetVisible(false)

	bottom := gtk.NewBox(gtk.OrientationHorizontal, 8)
	bottom.AddCSSClass("chat-row-bottom")
	line := gtk.NewBox(gtk.OrientationHorizontal, 4)
	r.sender = newRowLabel("chat-preview")
	r.sender.SetMaxWidthChars(16)
	r.media = newMediaIcon(16, "chat-preview")
	r.ticks = newStatusTicks(&r.status)
	r.ticks.SetCanTarget(false)
	r.callVoice = newIcon(callVoiceIcon, 16, "chat-call-icon")
	r.callVideo = newIcon(callVideoIcon, 16, "chat-call-icon")
	line.Append(r.ticks)
	line.Append(r.callVoice)
	line.Append(r.callVideo)
	line.Append(r.sender)
	line.Append(r.media.Box)
	line.Append(r.preview)
	bottom.Append(line)
	bottom.Append(r.archTag)
	bottom.Append(r.muted)
	bottom.Append(r.pin)
	bottom.Append(r.badge)
	bottom.Append(r.dot)

	text := gtk.NewBox(gtk.OrientationVertical, 0)
	text.AddCSSClass("chat-row-text")
	text.SetHExpand(true)
	text.SetVAlign(gtk.AlignCenter)
	text.Append(top)
	text.Append(bottom)

	r.root = gtk.NewBox(gtk.OrientationHorizontal, 16)
	r.root.AddCSSClass("chat-row")
	r.text = text
	r.root.Append(text)
	return r
}

// newRowLabel is a left-aligned, single-line label that ellipsizes at the end.
func newRowLabel(class string) *gtk.Label {
	l := gtk.NewLabel("")
	l.AddCSSClass(class)
	l.SetXAlign(0)
	l.SetSingleLineMode(true)
	l.SetEllipsize(pango.EllipsizeEnd)
	l.SetWidthChars(1) // let the label shrink below its text width
	return l
}

// bind shows chat in the row; archivedTag shows the "Archived" tag.
func (r *chatRow) bind(chat model.Chat, selected, archivedTag bool, now time.Time) {
	r.bindWithActivity(chat, selected, archivedTag, now, "")
}

func (r *chatRow) bindWithActivity(chat model.Chat, selected, archivedTag bool, now time.Time, activity string) {
	old := unreadState{r.id, r.unread, r.dot.Visible()}
	r.id = chat.ID
	r.unread = chat.Unread
	if r.avatar != nil {
		if hasCommunitySection(chat) && r.host != nil {
			r.bindCommunity(chat)
		} else {
			if r.parentLine != nil && r.parentLine.Visible() {
				r.parentLine.SetVisible(false)
				r.parentLine.Remove(r.time)
				r.top.Append(r.time)
				r.pair.root.SetVisible(false)
				r.root.RemoveCSSClass("linked-chat")
			}
			gtk.BaseWidget(r.avatar.Root).SetVisible(true)
			if r.avatarID != chat.ID {
				r.avatarID, r.avatarName = chat.ID, chat.Name
				r.avatar.Update(chat.ID, chat.Name)
			} else if r.avatarName != chat.Name {
				r.avatarName = chat.Name
				r.avatar.UpdateName(chat.Name)
			}
		}
	}
	if chat.IsDefaultSub && hasCommunitySection(chat) && chat.Name == chat.ParentName {
		chat.Name = i18n.T("Announcements")
	}
	r.name.SetText(chat.Name)
	r.time.SetText(view.ChatTimeLabel(chat.LastAt, now))
	setClass(&r.time.Widget, "unread", view.ShowsUnread(chat))
	text := activity
	var spans []view.AttrSpan
	var sender string
	if activity != "" {
		r.media.SetVisible(false)
	} else if r.media.show(chat.LastKind) {
		if chat.Kind == model.ChatGroup {
			sender = chat.LastSender
			if chat.LastFromMe {
				sender = i18n.T("You")
			}
			if sender != "" {
				sender += ":"
			}
		}
		text, spans = view.MediaPreviewRich(chat, r.names, mediaLabel)
	} else {
		text, spans = view.PreviewRichWithNames(chat, r.names)
	}
	r.sender.SetVisible(sender != "")
	r.sender.SetText(sender)
	r.ticks.SetVisible(activity == "" && chat.LastFromMe && !chat.LastKind.IsNotice())
	callVisible := activity == "" && chat.LastKind == model.KindCall
	r.callVoice.SetVisible(callVisible && !strings.Contains(strings.ToLower(chat.LastMessage), "video"))
	r.callVideo.SetVisible(callVisible && strings.Contains(strings.ToLower(chat.LastMessage), "video"))
	setClass(&r.callVoice.Widget, "missed", strings.HasPrefix(chat.LastMessage, "Missed"))
	setClass(&r.callVideo.Widget, "missed", strings.HasPrefix(chat.LastMessage, "Missed"))
	if r.status != chat.LastStatus {
		r.status = chat.LastStatus
		setClass(&r.ticks.Widget, "read", r.status == model.StatusRead || r.status == model.StatusPlayed)
		setClass(&r.ticks.Widget, "failed", r.status == model.StatusFailed || r.status == model.StatusUnconfirmed)
		r.ticks.QueueDraw()
	}
	setClass(&r.preview.Widget, "typing", activity != "")
	setRichText(r.preview, text, spans, textStyle{})
	r.muted.SetVisible(view.IsMuted(chat, now))
	r.pin.SetVisible(chat.Pinned)
	cur := unreadStateOf(chat)
	r.badge.SetVisible(chat.Unread > 0)
	r.dot.SetVisible(cur.dot)
	r.popUnread(old, cur)
	if chat.Unread > 0 {
		r.badge.SetText(badgeText(chat.Unread))
	}
	r.archTag.SetVisible(archivedTag)
	if sender != "" {
		text = sender + " " + text
	}
	r.a11y = rowAccessibleName(chat.Name, text, r.time.Text(), chat)
	if r.parentLine != nil && r.parentLine.Visible() {
		r.a11y = r.parent.Text() + ", " + r.a11y
	}
	if archivedTag {
		r.a11y += ", " + i18n.T("Archived")
	}
	setClass(&r.root.Widget, "selected", selected)
}

// unreadState is what a row's unread indicators showed for its chat.
type unreadState struct {
	id     string
	unread int  // the badge's count (shown when > 0)
	dot    bool // the marked-unread dot
}

// unreadPops reports which indicator replays its entrance after a bind
// moved from old to cur: the badge when the same chat's count rose from
// 0 or changed while shown, the dot when it appeared. A row rebound to
// another chat (list recycling, scrolling) does not pop. Pure.
func unreadPops(old, cur unreadState) (badge, dot bool) {
	if old.id != cur.id {
		return false, false
	}
	return cur.unread > 0 && cur.unread != old.unread, cur.dot && !old.dot
}

// popUnread replays the badge or dot entrance for a change from old (the
// row's previous binding) to cur. A row in a list with an unread memory
// asks it whether cur changed for its chat; a lone row compares with its
// previous binding. A row recycled for another chat drops a pop left from
// its previous chat, so a reshown badge does not restart it.
func (r *chatRow) popUnread(old, cur unreadState) {
	var badge, dot bool
	if r.seen != nil {
		badge, dot = r.seen.shown(cur)
	} else {
		badge, dot = unreadPops(old, cur)
	}
	if old.id != cur.id {
		clearEntrance(&r.badge.Widget)
		clearEntrance(&r.dot.Widget)
	}
	if badge {
		r.replayBadge()
	}
	if dot {
		r.replayDot()
	}
}

// clearEntrance removes entranceReplay's animation classes.
func clearEntrance(w *gtk.Widget) {
	w.RemoveCSSClass("motion-in")
	w.RemoveCSSClass("motion-again")
}

// rowAccessibleName is what a screen reader says for a chat-list row:
// "<name>, <preview>, <time>, <N unread>"; empty parts are left out. Pure.
func rowAccessibleName(name, preview, when string, chat model.Chat) string {
	parts := make([]string, 0, 4)
	for _, p := range []string{name, preview, when} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	switch {
	case chat.Unread > 0:
		parts = append(parts, fmt.Sprintf(i18n.N("%d unread message", "%d unread messages", chat.Unread), chat.Unread))
	case chat.MarkedUnread:
		parts = append(parts, i18n.T("Marked as unread"))
	}
	return strings.Join(parts, ", ")
}

// badgeText copies ChatScreen.tsx: counts above 99 show "99+".
func badgeText(n int) string {
	if n > 99 {
		return "99+"
	}
	return strconv.Itoa(n)
}

func setClass(w *gtk.Widget, class string, on bool) {
	if on {
		w.AddCSSClass(class)
	} else {
		w.RemoveCSSClass(class)
	}
}
