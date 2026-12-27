//go:build !race

package gtkui

import (
	"os"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/lugvitc/whats4linux/internal/fake"
)

func TestChannelsDiscovery(t *testing.T) {
	setupCommunities(t)
	registerCallExtensions()
	registerChatInfo()
	registerMessageSearch()
	registerSendLock()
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
