//go:build !race

package gtkui

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/lugvitc/whats4linux/internal/model"
)

type joinProbe struct {
	*commProbe
	reads, joins, cancels atomic.Int32
}

func (p *joinProbe) PreviewGroupInvite(_ context.Context, code string) (model.GroupInvite, error) {
	p.reads.Add(1)
	return model.GroupInvite{Code: code, Group: model.CommunityGroup{JID: "345@g.us", Name: "Chess", MemberCount: 12}, Topic: "Play games"}, nil
}
func (p *joinProbe) JoinGroup(_ context.Context, v model.GroupInvite) (bool, error) {
	p.joins.Add(1)
	return v.Group.ApprovalRequired, nil
}
func (p *joinProbe) CancelJoinRequest(_ context.Context, _ string) error {
	p.cancels.Add(1)
	return nil
}

func TestJoinViaLinkPanel(t *testing.T) {
	setupCommunities(t)
	probe := &joinProbe{commProbe: &commProbe{Backend: newM5(t)}}
	var panel *joinPanel
	const url = "https://chat.whatsapp.com/Abcdefghij0123456789KL?mode=ac_t"
	runUISteps(t, probe, Options{}, steps(
		patient(stepLoaded, 3),
		uiStep{"invalid input", func(u *ui) bool {
			panel = showGroupJoin(u.c.Host(), model.GroupInvite{}, nil)
			panel.entry.SetText("bad")
			panel.entry.Emit("activate")
			if panel.busy || panel.status.Text() == "" || probe.reads.Load() != 0 {
				failf("invalid link sent")
			}
			panel.entry.SetText(url)
			panel.entry.Emit("activate")
			return true
		}},
		uiStep{"preview without joining", func(u *ui) bool {
			if panel.busy {
				return false
			}
			expectLabels("preview", panel.body, "Chess", "12 members", "Play games", "Join group")
			if probe.joins.Load() != 0 || panel.entry.Visible() {
				failf("preview sent join or left code visible")
			}
			panel.action.Emit("clicked")
			panel.submit()
			return true
		}},
		uiStep{"open confirmed group", func(u *ui) bool {
			chat, ok := u.c.Host().OpenChat()
			return probe.joins.Load() == 1 && ok && chat.ID == "345@g.us" && u.c.Host().SidePanelID() == ""
		}},
		uiStep{"close invite before preview callback", func(u *ui) bool {
			h := u.c.Host()
			openChatLink(h, url, func(string) { failf("invite opened externally") })
			if h.SidePanelID() != joinPanelID {
				failf("invite did not open join panel")
			}
			h.CloseSidePanel(joinPanelID)
			return true
		}},
		uiStep{"late result ignored", func(u *ui) bool {
			if probe.reads.Load() != 2 {
				return false
			}
			if u.c.Host().SidePanelID() != "" || probe.joins.Load() != 1 {
				failf("closed invite changed state")
			}
			return true
		}},
	)...)
}

func TestCommunityJoinPanel(t *testing.T) {
	setupCommunities(t)
	g := model.CommunityGroup{JID: "345@g.us", Name: "Chess", ApprovalRequired: true}
	probe := &joinProbe{commProbe: &commProbe{Backend: newM5(t), results: []commResult{{cs: []model.Community{{JID: "c1@g.us", Name: "Club"}}}}, details: map[string]model.CommunityDetails{"c1@g.us": {JID: "c1@g.us", Name: "Club", Groups: []model.CommunityGroup{g}}}}}
	var home *communityHome
	runUISteps(t, probe, Options{}, steps(
		patient(stepLoaded, 3), stepTab(communitiesTabID), stepCommState(tabStateList),
		uiStep{"open community", func(u *ui) bool {
			tab := commTab(u)
			tab.open(tab.order[0].c)
			home = tab.home
			return true
		}},
		uiStep{"open unjoined group", func(u *ui) bool {
			if !home.loaded || home.loading {
				return false
			}
			home.groups[0].button.Emit("clicked")
			if u.c.Host().SidePanelID() != joinPanelID || probe.joins.Load() != 0 {
				failf("no confirmation")
				return true
			}
			body := u.panel.cur.Body.(*gtk.Box)
			expectLabels("confirm", body, "Chess", "Request to join")
			gtk.BaseWidget(body.LastChild()).Cast().(*gtk.Button).Emit("clicked")
			return true
		}},
		uiStep{"request stays out of chat", func(u *ui) bool {
			if u.c.Host().SidePanelID() != "" {
				return false
			}
			if _, ok := u.c.Host().OpenChat(); ok || home.closed || probe.joins.Load() != 1 {
				failf("pending group opened or home gone")
			}
			g.Pending = true
			home.openGroup(g)
			body := u.panel.cur.Body.(*gtk.Box)
			expectLabels("pending", body, "Cancel request")
			gtk.BaseWidget(body.LastChild()).Cast().(*gtk.Button).Emit("clicked")
			return true
		}},
		uiStep{"withdrawn", func(u *ui) bool {
			return u.c.Host().SidePanelID() == "" && probe.cancels.Load() == 1 && probe.joins.Load() == 1
		}},
	)...)
}
