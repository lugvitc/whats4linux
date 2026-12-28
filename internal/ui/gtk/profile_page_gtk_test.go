//go:build !race

package gtkui

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestRailProfile(t *testing.T) {
	for _, theme := range []string{"dark", "light"} {
		t.Run(theme, func(t *testing.T) {
			setTestIsolate(t)
			b := m4Fake(t, 20*time.Millisecond)
			dir := os.Getenv("W4L_PROFILE_SHOTS")
			width := 1800
			if theme == "light" {
				width = 1050
			}
			var p *selfProfilePage
			var name *gtk.Entry
			runUISteps(t, b, Options{Theme: theme, Width: width, Height: 900}, steps(stepLoaded,
				uiStep{"open profile", func(u *ui) bool {
					s := u.sidebar
					if s.selfJID == "" {
						return false
					}
					s.profile.Emit("clicked")
					p = s.profilePage
					if p == nil || p != openSelfProfile(s.c.host()) {
						failf("expected one profile drawer")
					}
					return true
				}},
				uiStep{"load cover", func(u *ui) bool {
					return p.business != nil && p.business.bizCoverImg.Visible() && p.about.Text() == "Designing calm, useful things."
				}},
				sbStepPainted(5), stepShot(dir, "profile-"+theme),
				uiStep{"edit name", func(u *ui) bool {
					setTestAs[*gtk.Button](setTestFind(p.col, "profile-edit-name")[0]).Emit("clicked")
					name = setTestAs[*gtk.Entry](setTestFind(p.col, "profile-name-input")[0])
					name.SetText("Alex")
					return true
				}},
				sbStepPainted(4), stepShot(dir, "name-"+theme),
				uiStep{"submit name", func(u *ui) bool { name.Emit("activate"); return true }},
				uiStep{"open About", func(u *ui) bool {
					if p.name.Text() != "Alex" || u.sidebar.selfName != "Alex" {
						return false
					}
					p.openAbout()
					return p.modal != nil
				}},
				sbStepPainted(5), stepShot(dir, "about-"+theme),
				uiStep{"use preset", func(u *ui) bool {
					setTestAs[*gtk.Button](setTestFind(p.modal.card, "about-preset")[0]).Emit("clicked")
					setTestAs[*gtk.Button](setTestFind(p.modal.card, "about-submit")[0]).Emit("clicked")
					return true
				}},
				uiStep{"check save", func(u *ui) bool {
					if p.modal != nil {
						return false
					}
					if p.about.Text() != "🟢 Free to chat" {
						failf("About not refreshed")
					}
					sc := setTestAs[*gtk.ScrolledWindow](gtk.BaseWidget(p.root.LastChild()))
					sc.VAdjustment().SetValue(750)
					return true
				}},
				sbStepPainted(12), stepShot(dir, "business-"+theme),
				uiStep{"save address", func(u *ui) bool {
					p.business.bizHourRows[0].openEntry.SetText("oops")
					p.business.saveBusiness()
					if p.business.saving || !p.business.bizStatus.Visible() {
						failf("saved invalid hours")
					}
					p.business.bizHourRows[0].openEntry.SetText("09:00")
					setTextViewText(p.business.bizAddress, "New address")
					p.business.saveBusiness()
					return true
				}},
				uiStep{"verify delta", func(u *ui) bool {
					if p.business.saving {
						return false
					}
					got, err := b.GetMyBusinessProfile(t.Context())
					if err != nil || got.Address != "New address" || len(got.BusinessHours) != 7 || len(got.Websites) != 2 {
						failf("business delta lost fields")
					}
					setTestAs[*gtk.ScrolledWindow](gtk.BaseWidget(p.root.LastChild())).VAdjustment().SetValue(0)
					setTestAs[*gtk.Button](setTestFind(p.col, "account-photo")[0]).Emit("clicked")
					return true
				}},
				sbStepPainted(3),
				uiStep{"close profile", func(u *ui) bool {
					if !u.sidebar.escape() || p.ctx.Err() == nil || u.sidebar.profilePage != nil || u.sidebar.composeStack.VisibleChildName() != "home" {
						failf("profile still active")
					}
					return true
				}},
				sbStepPainted(4),
			)...)
		})
	}
}

type pendingProfile struct {
	*accountProbe
	started, canceled chan struct{}
}

func (b *pendingProfile) ProfileAbout(ctx context.Context) (model.ProfileAbout, error) {
	close(b.started)
	<-ctx.Done()
	close(b.canceled)
	return model.ProfileAbout{}, ctx.Err()
}

func TestRailProfileCancel(t *testing.T) {
	setTestIsolate(t)
	b := &pendingProfile{&accountProbe{newSetTestBackend(), make(chan string, 1)}, make(chan struct{}), make(chan struct{})}
	runUISteps(t, b, Options{Theme: "dark", Width: 1100, Height: 840}, steps(stepLoaded,
		uiStep{"open", func(u *ui) bool { openSelfProfile(u.sidebar.c.host()); return true }},
		uiStep{"leave", func(u *ui) bool {
			select {
			case <-b.started:
				u.sidebar.closeProfile()
				return true
			default:
				return false
			}
		}},
		uiStep{"canceled", func(u *ui) bool {
			select {
			case <-b.canceled:
				if len(b.writes) > 0 {
					failf("closing a loading profile triggered a write")
				}
				return true
			default:
				return false
			}
		}},
	)...)
}
