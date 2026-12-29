//go:build !race

package gtkui

import (
	"os"
	"strings"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

func TestChannelsDiscovery(t *testing.T) {
	setupCommunities(t)
	registerCallExtensions()
	registerChatInfo()
	registerMessageSearch()
	registerSendLock()
	registerStatus()
	dir := os.Getenv("W4L_CHANNEL_SHOTS")
	var d *channelBrowser
	runUISteps(t, newM5(t), Options{Width: 1210, Height: 856, Theme: "dark"}, steps(
		patient(stepLoaded, 3), stepTab(channelsTabID), stepChanState(tabStateList),
		uiStep{"suggestions", func(u *ui) bool {
			d = chanTab(u).browse
			return len(d.homeRows) > 0 && d.actions != nil && d.actions.Mapped()
		}},
		sbStepPainted(8), stepShot(dir, "home"),
		uiStep{"find", func(u *ui) bool {
			if !d.menu.Visible() || u.sidebar.headerMenu.Visible() {
				failf("wrong menu")
			}
			d.explore()
			return true
		}},
		uiStep{"sections", func(u *ui) bool { return len(d.findRows) >= 8 }},
		sbStepPainted(14), stepShot(dir, "directory"),
		uiStep{"region", func(u *ui) bool { d.region = "IN"; d.chooseRegion(); return true }},
		sbStepPainted(10), stepShot(dir, "region"),
		uiStep{"all", func(u *ui) bool {
			d.tab.h.ClosePage("channel-region")
			d.all = true
			d.listingPage()
			return true
		}},
		uiStep{"filters", func(u *ui) bool { return len(d.findRows) > 4 && d.filterBar.Visible() }},
		sbStepPainted(10), stepShot(dir, "all-results"),
		uiStep{"search", func(u *ui) bool {
			u.sidebar.search.SetText("no match")
			u.sidebar.search.SetText("Pitchside")
			return true
		}},
		uiStep{"one result", func(u *ui) bool {
			if len(d.findRows) != 1 {
				return false
			}
			r := d.findRows[0]
			if r.item.Name != "Pitchside" {
				failf("wrong search result")
			}
			r.root.FirstChild().(*gtk.Button).Emit("clicked")
			return true
		}},
		uiStep{"preview", func(u *ui) bool {
			v := d.tab.h.chat
			return v.channel.follow.Mapped() && v.channel.verified.Mapped() && v.channel.notice.Mapped() && v.Subtitle() != "" && !v.input.root.Visible() && v.input.locked
		}},
		sbStepPainted(12), stepShot(dir, "public-channel"),
		uiStep{"follow", func(u *ui) bool {
			d.tab.h.chat.channel.follow.Emit("clicked")
			return true
		}},
		uiStep{"following", func(u *ui) bool {
			if len(d.tab.all) != 4 || d.findRows[0].button.Label() != "Following" {
				return false
			}
			if d.tab.h.chat.channel.follow.Visible() {
				failf("follow button still showing")
			}
			v := d.tab.h.chat
			if !v.channel.bell.Visible() || v.channel.share.Visible() {
				failf("subscriber actions missing")
			}
			c, _ := d.tab.h.OpenChat()
			assertChannelMenu(d.tab.h, c, "Channel info|Search|Select updates|Close channel|Report|Unfollow")
			v.selectMessages(true)
			return true
		}},
		uiStep{"select update", func(u *ui) bool {
			v := d.tab.h.chat
			for _, row := range v.bound {
				if row.messageCheck != nil && row.messageCheck.Visible() {
					row.messageCheck.SetActive(true)
					if len(v.selectedMessages()) != 1 {
						failf("selection lost")
					}
					return true
				}
			}
			return false
		}},
		sbStepPainted(6), stepShot(dir, "selected"),
		uiStep{"leave selection", func(u *ui) bool {
			d.tab.h.chat.selectMessages(false)
			h := d.tab.h
			c, _ := h.OpenChat()
			openChatInfo(h, c)
			return true
		}},
		sbStepPainted(12), stepShot(dir, "subscriber-profile"),
		uiStep{"return to channel list", func(u *ui) bool {
			d.tab.h.CloseSidePanel("")
			u.sidebar.escape()
			u.sidebar.escape()
			if d.finding || u.sidebar.search.Text() != "" {
				failf("back did not restore home")
			}
			d.create()
			return true
		}},
		sbStepPainted(12), stepShot(dir, "create"),
		uiStep{"create channel", func(u *ui) bool {
			page := u.fullPages.layer.VisibleChild()
			submit := findClass(page, "tab-action").(*gtk.Button)
			submit.Emit("clicked")
			if submit.Sensitive() {
				failf("accepted empty channel name")
			}
			name := findClass(page, "calls-number").(*gtk.Entry)
			name.SetText("Weekend")
			if !submit.Sensitive() {
				failf("can't create a channel")
			}
			submit.Emit("clicked")
			return true
		}},
		uiStep{"created", func(u *ui) bool {
			c, ok := d.tab.h.OpenChat()
			return ok && c.Name == "Weekend" && c.Channel != nil && c.Channel.CanPost && d.follows(c.ID) && d.tab.h.chat.input.root.Visible() && !d.tab.h.chat.input.locked
		}},
		uiStep{"owner card", func(u *ui) bool {
			v := d.tab.h.chat
			return v.channel.start.Mapped() && v.channel.status.Visible() && v.channel.share.Visible() && !v.channel.bell.Visible() && v.input.placeholder.Text() == "Type an update" && v.Subtitle() == "0 followers"
		}},
		sbStepPainted(10), stepShot(dir, "owner"),
		uiStep{"check card width and owner menu", func(u *ui) bool {
			h := d.tab.h
			c, _ := h.OpenChat()
			card := gtk.BaseWidget(findClass(h.chat.channel.start, "channel-growth"))
			if w := card.AllocatedWidth(); w > 420 || w < 380 {
				failf("setup card width %d", w)
			}
			assertChannelMenu(h, c, "Channel info|Search|Channel settings|Select updates|Close channel|Report")
			return true
		}},
		uiStep{"add to status only prepares a draft", func(u *ui) bool {
			h := d.tab.h
			st := statusTabOf(h)
			probe := statusPostStub{make(chan model.StatusPost, 1)}
			st.publisher = probe
			h.chat.channel.status.Emit("clicked")
			if st.editor == nil || st.editor.text() != "Weekend\nhttps://whatsapp.com/channel/demo" {
				failf("missing status link draft")
			}
			st.editor.close()
			if len(probe.posts) != 0 {
				failf("published without confirmation")
			}
			return true
		}},
		sbStepPainted(10),
		uiStep{"share panel", func(u *ui) bool {
			d.tab.h.chat.channel.share.Emit("clicked")
			return d.tab.h.SidePanelID() == "channel-link"
		}},
		sbStepPainted(12), stepShot(dir, "link"),
		uiStep{"show QR code", func(u *ui) bool {
			panel := u.panel.cur.Body.(*gtk.Box)
			image := panel.LastChild().(*gtk.Image)
			image.PrevSibling().(*gtk.Button).Emit("clicked")
			if !image.Visible() || image.Paintable() == nil {
				failf("missing channel QR code")
			}
			return true
		}},
		sbStepPainted(6), stepShot(dir, "channel-qr"),
		uiStep{"settings", func(u *ui) bool {
			h := d.tab.h
			c, _ := h.OpenChat()
			h.CloseSidePanel("")
			for _, action := range chatHeaderMenuItems(h, c) {
				if action.label == "Channel settings" {
					action.run()
					return true
				}
			}
			failf("missing settings")
			return true
		}},
		sbStepPainted(12), stepShot(dir, "settings"),
		uiStep{"disable reactions", func(u *ui) bool {
			u.panel.cur.Body.(*gtk.Box).LastChild().(*gtk.Button).Emit("clicked")
			return true
		}},
		uiStep{"settings saved", func(u *ui) bool {
			h := d.tab.h
			c, ok := h.OpenChat()
			return ok && c.Channel != nil && c.Channel.Reactions == "none"
		}},
		uiStep{"description", func(u *ui) bool {
			h := d.tab.h
			h.CloseSidePanel("")
			findClass(h.chat.channel.start, "channel-pill").(*gtk.Button).Emit("clicked")
			page := u.fullPages.layer.VisibleChild()
			field := findClass(page, "group-description").(*gtk.TextView)
			field.Buffer().SetText("Weekly announcements")
			findClass(page, "tab-action").(*gtk.Button).Emit("clicked")
			return true
		}},
		uiStep{"description saved", func(u *ui) bool {
			v := d.tab.h.chat
			if v.channel.startMeta.Description != "Weekly announcements" {
				return false
			}
			return findClass(v.channel.start, "channel-pill").(*gtk.Button).Label() == "Share channel link"
		}},
		sbStepPainted(12), stepShot(dir, "description"),
		uiStep{"owner info", func(u *ui) bool {
			h := d.tab.h
			c, _ := h.OpenChat()
			p := openChatInfo(h, c)
			if p == nil || p.profile.sub.Text() != "Channel · 0 followers" || !p.profile.edit.Visible() || !p.profile.channelCamera.Visible() {
				failf("missing channel profile details")
			}
			return true
		}},
		sbStepPainted(12), stepShot(dir, "owner-profile"),
		uiStep{"close channel", func(u *ui) bool {
			h := d.tab.h
			closeChannel(h, h.chat.ChatID())
			return true
		}},
		uiStep{"discovery restored", func(u *ui) bool { return d.actions != nil && d.actions.Mapped() }},
		uiStep{"back to chats", func(u *ui) bool {
			u.sidebar.ShowTab(tabChats)
			d.tab.h.SelectChat(fake.M5ContactID)
			v := d.tab.h.chat
			if v.channel.notice.Visible() || v.channel.verified.Visible() || !v.input.root.Visible() || v.input.locked {
				failf("channel state leaked to contact")
			}
			if d.menu.Visible() || d.actions != nil || !u.sidebar.headerMenu.Visible() || len(d.findRows)+len(d.homeRows) > 0 {
				failf("did not restore chats")
			}
			return true
		}},
	)...)
}

func assertChannelMenu(h *Host, c model.Chat, want string) {
	var names []string
	for _, i := range chatHeaderMenuItems(h, c) {
		if i.breakBefore != (i.label == "Report") {
			failf("incorrect channel separator at %q", i.label)
		}
		names = append(names, i.label)
	}
	if got := strings.Join(names, "|"); got != want {
		failf("channel menu = %s, want %s", got, want)
	}
}

func TestChannelFollowerTotals(t *testing.T) {
	for _, c := range []struct {
		n                   int
		region, short, full string
	}{
		{7101485, "IN", "71L followers", "71,01,485 followers"},
		{7101485, "US", "7.1M followers", "7,101,485 followers"},
		{19000, "IN", "19K followers", "19,000 followers"},
		{15, "IN", "15 followers", "15 followers"},
		{1, "US", "1 follower", "1 follower"},
		{0, "US", "0 followers", "0 followers"},
	} {
		m := model.ChannelSummary{Followers: c.n, Complete: true, CanPost: true}
		if got := channelFollowerCount(c.n, c.region); got != c.short {
			t.Errorf("header %q, want %q", got, c.short)
		}
		if got := channelProfileSubtitle(m, c.region); got != "Channel · "+c.full {
			t.Errorf("profile %q, want %q", got, c.full)
		}
	}
	for _, m := range []model.ChannelSummary{{}, {CanPost: true}, {Complete: true}} {
		if channelCountKnown(m) || channelProfileSubtitle(m, "IN") != "Channel" {
			t.Error("displayed an unknown count as zero")
		}
	}
}
