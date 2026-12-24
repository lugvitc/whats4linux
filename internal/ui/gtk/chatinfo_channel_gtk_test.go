// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// channelMuter is the fake backend with a mute that takes channels (the
// fake keeps them outside its chat list and refuses to mute them); it
// records those calls.
type channelMuter struct {
	*fake.Backend
	mu    sync.Mutex
	calls []string
}

func (b *channelMuter) ToggleChatMute(ctx context.Context, chatID string, muted bool) error {
	if !isChannelID(chatID) {
		return b.Backend.ToggleChatMute(ctx, chatID, muted)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls = append(b.calls, fmt.Sprintf("%s=%v", chatID, muted))
	return nil
}

func (b *channelMuter) muteCalls() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.calls)
}

// headerVisible reports whether header entry id of v is shown.
func headerVisible(v *ChatView, id string) bool {
	for _, e := range v.header {
		if e.id == id {
			return gtk.BaseWidget(e.widget).Visible()
		}
	}
	return false
}

// titleActivatable reports whether the header's avatar and title look
// clickable (the class and the hand cursor) — "mixed" when they disagree.
func titleActivatable(v *ChatView) string {
	on, off := 0, 0
	for _, w := range v.titleTargets {
		class, hand := gtk.BaseWidget(w).HasCSSClass("header-title-activatable"), cursorName(w) == "pointer"
		switch {
		case class && hand:
			on++
		case !class && !hand:
			off++
		default:
			return "mixed"
		}
	}
	switch {
	case on > 0 && off == 0:
		return "yes"
	case off > 0 && on == 0:
		return "no"
	}
	return "mixed"
}

// The header per kind of chat: the call button only in a direct chat with
// someone, the chat menu and a clickable title only where an info panel
// opens. A channel has the menu and the title, never the call button, also
// when its chat record does not say "channel".
func TestHeaderPerChatKind(t *testing.T) {
	chats := []struct {
		name              string
		chat              model.Chat
		call, menu, title bool
	}{
		{"direct", model.Chat{ID: "1@s.whatsapp.net", Name: "A", Kind: model.ChatDirect}, true, true, true},
		{"community parent", model.Chat{ID: "c@g.us", Name: "C", Kind: model.ChatGroup, IsParent: true}, false, false, false},
		{"group", model.Chat{ID: "g@g.us", Name: "G", Kind: model.ChatGroup}, false, true, true},
		{"status", model.Chat{ID: "status@broadcast", Name: "Status", Kind: model.ChatBroadcast}, false, false, false},
		{"announcements", model.Chat{ID: "ann@g.us", Name: "Ann", Kind: model.ChatGroup, ParentJID: "c@g.us", ParentName: "C", IsDefaultSub: true}, false, true, true},
		{"community", model.Chat{ID: "c@g.us", Name: "C", Kind: model.ChatCommunity}, false, false, false},
		{"channel", model.Chat{ID: fake.M5ChannelIDs[0], Name: "Ch", Kind: model.ChatNewsletter}, false, true, true},
		{"direct again", model.Chat{ID: "2@s.whatsapp.net", Name: "B", Kind: model.ChatDirect}, true, true, true},
		{"channel by JID only", model.Chat{ID: "1@newsletter", Name: "Ch"}, false, true, true},
		{"channel by JID, transient", transientChat(model.Chat{ID: "2@newsletter"}), false, true, true},
	}
	for _, registered := range []bool{true, false} {
		name := "built-in call icon"
		if registered {
			name = "call action"
		}
		t.Run(name, func(t *testing.T) {
			testUI(t)
			isolateExtensions(t)
			isolateInfoSections(t)
			registerChatInfo()
			if registered { // the call extension's button (call_hooks.go)
				registerHeaderAction(HeaderAction{ID: headerCall, Order: 10, Icon: iconChatPhone, Tooltip: "Voice call",
					Visible: func(_ *Host, chat model.Chat) bool { return callHeaderVisible(chat) }, Activate: func(*Host, model.Chat) {}})
			}
			v := NewChatView(testRowContext())
			if len(v.titleTargets) != 2 {
				t.Fatalf("%d title targets, want the avatar and the title", len(v.titleTargets))
			}
			for _, c := range chats {
				v.Open(c.chat)
				call := headerVisible(v, headerCall)
				if !registered && c.chat.Kind != model.ChatDirect && c.chat.Kind != model.ChatGroup && !isChannelID(c.chat.ID) {
					call = c.call // the decorative icon's other kinds are not this test's business
				}
				if call != c.call {
					t.Errorf("%s: call shown %v, want %v", c.name, call, c.call)
				}
				if got := headerVisible(v, headerInfo); got != c.menu {
					t.Errorf("%s: chat menu shown %v, want %v", c.name, got, c.menu)
				}
				want := "no"
				if c.title {
					want = "yes"
				}
				if got := titleActivatable(v); got != want {
					t.Errorf("%s: title activatable %s, want %s", c.name, got, want)
				}
			}
		})
	}
}

// buttonLabels is the label of each button under box, in order.
func buttonLabels(box gtk.Widgetter) []string {
	var out []string
	for c := gtk.BaseWidget(box).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if b, ok := c.(*gtk.Button); ok {
			out = append(out, strings.Join(labels(b), " "))
		}
	}
	return out
}

// A channel's header and info panel in the m5 scenario: the title opens
// "Channel info" with the profile, the media block, the mute switch and
// "Report channel", and nothing of a contact or a group: no About or
// phone, no disappearing messages (panel, chat menu, composer), no block,
// no exit, no members.
func TestChannelInfoPanel(t *testing.T) {
	setupChatInfo(t)
	b := &channelMuter{Backend: newM5(t)}
	id := fake.M5ChannelIDs[0]
	const name = "Tech Daily \U0001F4F0"
	var menuButton *gtk.Button
	runUISteps(t, b, Options{}, steps(
		patient(stepLoaded, 3),
		// A direct chat first: what a channel must not show does show here.
		stepOpenSlow(fake.M5ContactID),
		uiStep{"direct: draft", func(u *ui) bool {
			u.chatView.input.buf.SetText("draft")
			return true
		}},
		uiStep{"direct: header and composer", func(u *ui) bool {
			if !u.chatView.input.hasText {
				return false
			}
			if !u.chatView.input.clock.Visible() {
				failf("no disappearing-messages button in a direct chat (the channel check below would prove nothing)")
			}
			if !headerVisible(u.chatView, headerCall) || !headerVisible(u.chatView, headerInfo) || titleActivatable(u.chatView) != "yes" {
				failf("direct chat header")
			}
			u.chatView.input.buf.SetText("")
			return true
		}},
		uiStep{"open the channel", func(u *ui) bool {
			u.c.Host().SelectChat(id) // by JID alone, like --show m5-info-channel
			return true
		}},
		patient(uiStep{"channel open and named", func(u *ui) bool {
			chat, ok := u.c.Host().OpenChat()
			return ok && chat.ID == id && chat.Name == name && u.chatView.Loaded()
		}}, 3),
		uiStep{"channel: draft", func(u *ui) bool {
			if chat, _ := u.c.Host().OpenChat(); chat.Kind != model.ChatNewsletter {
				failf("channel opened as kind %v", chat.Kind)
			}
			u.chatView.input.buf.SetText("draft")
			return true
		}},
		uiStep{"channel: header and composer", func(u *ui) bool {
			if !u.chatView.input.hasText {
				return false
			}
			if u.chatView.input.clock.Visible() {
				failf("disappearing-messages button in a channel's composer")
			}
			u.chatView.input.buf.SetText("")
			if headerVisible(u.chatView, headerCall) {
				failf("call icon in a channel's header")
			}
			if titleActivatable(u.chatView) != "yes" {
				failf("channel title not activatable: %s", titleActivatable(u.chatView))
			}
			for _, e := range u.chatView.header {
				if e.id == headerInfo {
					menuButton, _ = e.widget.(*gtk.Button)
				}
			}
			if menuButton == nil || !menuButton.Visible() || !menuButton.Focusable() {
				failf("no chat menu button a keyboard can reach")
				return true
			}
			menuButton.Emit("clicked")
			if u.chatView.headerMenu == nil {
				failf("chat menu did not open")
				return true
			}
			if got, want := buttonLabels(u.chatView.headerMenu.Child()), []string{"Channel info", "Search", "Mute notifications"}; !slices.Equal(got, want) {
				failf("channel chat menu %q, want %q", got, want)
			}
			u.chatView.headerMenu.Popdown()
			// A click on the title opens the panel.
			chat, _ := u.c.Host().OpenChat()
			extensions.titleActivate(u.c.Host(), chat)
			return true
		}},
		patient(stepInfoLoaded, 3),
		uiStep{"panel", func(u *ui) bool {
			p := panelOf(u)
			if p.kind != infoChannel || p.chat.ID != id || u.panel.title.Text() != "Channel info" {
				failf("panel kind %v of %s titled %q", p.kind, p.chat.ID, u.panel.title.Text())
			}
			if !slices.Equal(p.ids, []string{"profile", "media", "mute", "actions"}) {
				failf("sections %v", p.ids)
			}
			expectLabels("channel", p.nav.stack, name, "Media, links and docs", "No media available", "Mute notifications", "Report channel")
			for _, l := range labels(p.nav.stack) {
				for _, bad := range []string{"About", "Phone", "Disappearing messages", "Exit group", "Report contact", "Report group",
					"Block ", "Unblock ", "participant", "member", "Group "} {
					if strings.Contains(l, bad) {
						failf("channel info shows %q", l)
					}
				}
			}
			if p.members != nil || p.group != nil || p.contact != nil {
				failf("channel panel holds group or contact details")
			}
			if p.profile.name.Text() != name || p.profile.sub.Visible() {
				failf("profile %q, subtitle shown %v", p.profile.name.Text(), p.profile.sub.Visible())
			}
			if !p.mute.muteRow.Visible() || p.mute.timerRow.Visible() || p.mute.sw.Active() {
				failf("mute row %v, timer row %v, muted %v", p.mute.muteRow.Visible(), p.mute.timerRow.Visible(), p.mute.sw.Active())
			}
			a := p.actions
			if a.block.Visible() || a.exit.Visible() || !a.report.Visible() {
				failf("actions: block %v exit %v report %v", a.block.Visible(), a.exit.Visible(), a.report.Visible())
			}
			// The rows a keyboard must reach.
			if !a.report.Focusable() || !a.report.Sensitive() || !p.mute.sw.Focusable() || !p.mute.sw.Sensitive() {
				failf("report or mute not reachable by keyboard")
			}
			p.mute.sw.SetActive(true)
			return true
		}},
		uiStep{"muted through the chat mute", func(u *ui) bool {
			p := panelOf(u)
			if p.mute.busy {
				return false
			}
			if got := b.muteCalls(); !slices.Equal(got, []string{id + "=true"}) {
				failf("mute calls %v", got)
			}
			if !p.chat.Muted || !p.mute.sw.Active() || !p.mute.sw.Sensitive() || toast(u) != "" {
				failf("mute not shown: chat %v switch %v toast %q", p.chat.Muted, p.mute.sw.Active(), toast(u))
			}
			p.actions.report.Emit("clicked")
			return true
		}},
		uiStep{"report is a notice", func(u *ui) bool {
			d := confirmOf(u)
			if d == nil {
				failf("no report notice")
				return true
			}
			if d.confirm != nil || d.cancel.Label() != "OK" || !strings.Contains(d.spec.Body, `"`+name+`"`) ||
				!strings.Contains(d.spec.Body, "open the channel in WhatsApp on your phone") {
				failf("channel report notice %+v", d.spec)
			}
			d.cancel.Emit("clicked")
			if panelOf(u).actions.busy {
				failf("report row still busy after the notice")
			}
			// A rename reaches the open panel (a channel has no details to reload).
			c, _ := u.c.Host().OpenChat()
			c.Name, c.Muted = "Tech Daily (renamed)", true // the backend's chat, muted above
			dispatchEvent(extensions, u.c.Host(), model.Event{Type: model.EventChatUpdate, ChatID: id, Chat: &c})
			if got := panelOf(u).profile.name.Text(); got != "Tech Daily (renamed)" {
				failf("panel name %q after a rename", got)
			}
			if !panelOf(u).mute.sw.Active() {
				failf("the rename dropped the mute state")
			}
			return true
		}},
		// The m5 channels have pictures: header and profile show them.
		patient(uiStep{"pictures", func(u *ui) bool {
			return u.chatView.avatar.image != nil && panelOf(u).profile.avatar.image != nil
		}}, 2),
		uiStep{"title closes", func(u *ui) bool {
			chat, _ := u.c.Host().OpenChat()
			extensions.titleActivate(u.c.Host(), chat)
			if u.c.Host().SidePanelID() != "" {
				failf("second title click did not close the panel")
			}
			return true
		}},
	)...)
}

// slowChannels is the fake backend whose channel list waits for gate.
type slowChannels struct {
	*fake.Backend
	gate chan struct{}
}

func (b *slowChannels) ListChannels(ctx context.Context) ([]model.Chat, error) {
	select {
	case <-b.gate:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return b.Backend.ListChannels(ctx)
}

// A channel opened by JID alone (--show m5-info-channel, a link) is listed
// under a stand-in name until its name lookup returns. A panel opened
// meanwhile shows its page at once, without a spinner, and gets the name
// when it is known.
func TestChannelInfoNameResolves(t *testing.T) {
	setupChatInfo(t)
	b := &slowChannels{Backend: newM5(t), gate: make(chan struct{})}
	id := fake.M5ChannelIDs[0]
	const name = "Tech Daily \U0001F4F0"
	runUISteps(t, b, Options{}, steps(
		patient(stepLoaded, 3),
		uiStep{"open the channel by JID", func(u *ui) bool {
			u.c.Host().SelectChat(id)
			return true
		}},
		patient(uiStep{"channel open, name pending", func(u *ui) bool {
			return u.chatView.ChatID() == id && u.chatView.Loaded()
		}}, 3),
		uiStep{"panel before the name", func(u *ui) bool {
			chat, _ := u.c.Host().OpenChat()
			if chat.Name != jidFallbackName(id) {
				failf("channel already named %q: the lookup did not wait", chat.Name)
			}
			p := openChatInfo(u.c.Host(), chat)
			if p == nil || p.kind != infoChannel {
				failf("no channel panel")
				return true
			}
			if !p.loaded || p.status.VisibleChildName() != "info" {
				failf("channel page not shown at once: loaded %v, page %q", p.loaded, p.status.VisibleChildName())
			}
			if !p.loading || p.profile.name.Text() != jidFallbackName(id) {
				failf("name lookup not running: loading %v, name %q", p.loading, p.profile.name.Text())
			}
			close(b.gate)
			return true
		}},
		patient(uiStep{"panel named", func(u *ui) bool {
			p := panelOf(u)
			if p == nil || p.loading {
				return false
			}
			if p.profile.name.Text() != name || p.status.VisibleChildName() != "info" {
				failf("panel name %q on page %q after the lookup", p.profile.name.Text(), p.status.VisibleChildName())
			}
			return true
		}}, 2),
		// A named channel needs no lookup: reopening the panel loads nothing.
		uiStep{"reopen", func(u *ui) bool {
			chat, _ := u.c.Host().OpenChat()
			if chat.Name != name {
				return false // the list entry's own lookup
			}
			u.c.Host().CloseSidePanel(chatInfoPanelID)
			p := openChatInfo(u.c.Host(), chat)
			if p == nil || p.loading || !p.loaded || p.profile.name.Text() != name {
				failf("named channel panel: %+v", p)
			}
			return true
		}},
	)...)
}

// Every m5 channel has a picture file the Channels tab can load.
func TestM5ChannelPictures(t *testing.T) {
	setupCommunities(t)
	runUISteps(t, newM5(t), Options{}, steps(
		patient(stepLoaded, 3),
		stepTab(channelsTabID),
		patient(stepChanState(tabStateList), 3),
		patient(uiStep{"every channel row has its picture", func(u *ui) bool {
			for _, id := range fake.M5ChannelIDs {
				if r := channelRowOf(chanTab(u), id); r == nil || r.chat.avatar.image == nil {
					return false
				}
			}
			return true
		}}, 2),
	)...)
}
