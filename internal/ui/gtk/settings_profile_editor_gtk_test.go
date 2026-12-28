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

func TestSettingsProfileFromRail(t *testing.T) {
	for _, theme := range []string{"dark", "light"} {
		t.Run(theme, func(t *testing.T) {
			setTestIsolate(t)
			b := m4Fake(t, 20*time.Millisecond)
			dir := os.Getenv("W4L_SETTINGS_SHOTS")
			width := 1800
			if theme == "light" {
				width = 1050
			}
			var p *settingsPage
			var name *gtk.Entry
			runUISteps(t, b, Options{Theme: theme, Width: width, Height: 900}, steps(stepLoaded,
				uiStep{"open profile", func(u *ui) bool {
					s := u.sidebar
					if s.selfJID == "" {
						return false
					}
					if buttons := setTestFind(s.profile.Parent(), "sidebar-tab"); len(buttons) != len(s.tabs)+1 {
						failf("expected only the tabs and profile shortcut on the rail")
					}
					s.profile.Emit("clicked")
					p = setTestPage(u)
					if p == nil || u.fullPages.top() != settingsPageID || p.Selected() != "profile" || !p.profileButton.HasCSSClass("selected") || s.composeStack.VisibleChildName() != "home" {
						failf("avatar should open Edit profile inside Settings")
					}
					return true
				}},
				uiStep{"load profile", func(u *ui) bool {
					pics := setTestFind(p.body, "profile-cover-image")
					return p.profileDone && hasLabel(p.body, "Designing calm, useful things.") && len(pics) == 1 && pics[0].Visible()
				}},
				sbStepPainted(5), stepShot(dir, "profile-business-"+theme),
				uiStep{"edit name", func(u *ui) bool {
					setTestAs[*gtk.Button](setTestFind(p.body, "edit-profile-value")[1]).Emit("clicked")
					name = setTestAs[*gtk.Entry](setTestFind(p.body, "profile-input")[1])
					name.SetText("Alex")
					return true
				}},
				sbStepPainted(4), stepShot(dir, "name-"+theme),
				uiStep{"submit name", func(u *ui) bool { name.Emit("activate"); return true }},
				uiStep{"open About", func(u *ui) bool {
					if p.selfName.Text() != "Alex" || u.sidebar.selfName != "Alex" {
						return false
					}
					setTestAs[*gtk.Button](setTestFind(p.body, "edit-profile-value")[0]).Emit("clicked")
					return true
				}},
				sbStepPainted(5), stepShot(dir, "about-"+theme),
				uiStep{"use timed preset", func(u *ui) bool {
					setTestAs[*gtk.DropDown](setTestFind(p.body, "about-presets")[0]).SetSelected(1)
					setTestAs[*gtk.DropDown](setTestFind(p.body, "about-duration")[0]).SetSelected(1)
					setTestAs[*gtk.Entry](setTestFind(p.body, "profile-input")[0]).Emit("activate")
					return true
				}},
				uiStep{"check save", func(u *ui) bool {
					if !hasLabel(p.body, "🟢 Free to chat") || len(setTestFind(p.body, "about-duration")) != 0 {
						return false
					}
					v, err := b.ProfileAbout(t.Context())
					if err != nil || v.Text != "🟢 Free to chat" || v.ExpiresAt.IsZero() {
						failf("About did not save with expiry")
					}
					return true
				}},
				uiStep{"cancel another edit", func(u *ui) bool {
					setTestAs[*gtk.Button](setTestFind(p.body, "edit-profile-value")[0]).Emit("clicked")
					input := setTestAs[*gtk.Entry](setTestFind(p.body, "profile-input")[0])
					if input.Text() != "Free to chat" {
						failf("the preset emoji should stay separate from the text when editing")
					}
					input.SetText("Discard me")
					for _, cancel := range setTestFind(p.body, "settings-cancel") {
						if cancel.IsVisible() {
							setTestAs[*gtk.Button](cancel).Emit("clicked")
							break
						}
					}
					if len(setTestFind(p.body, "about-duration")) != 0 || !hasLabel(p.body, "🟢 Free to chat") {
						failf("cancel should restore the saved About and hide editing controls")
					}
					p.scroll.VAdjustment().SetValue(550)
					return true
				}},
				sbStepPainted(12), stepShot(dir, "business-"+theme),
				uiStep{"save address", func(u *ui) bool {
					open := setTestAs[*gtk.Entry](setTestFind(p.body, "profile-hours-time")[0])
					save := setTestAs[*gtk.Button](setTestFind(p.body, "profile-save")[0])
					open.SetText("oops")
					save.Emit("clicked")
					if !open.HasCSSClass("error") {
						failf("invalid hours not marked")
					}
					open.SetText("09:00")
					setTextViewText(setTestAs[*gtk.TextView](setTestFind(p.body, "profile-edit-text")[2]), "New address")
					save.Emit("clicked")
					return true
				}},
				uiStep{"verify delta", func(u *ui) bool {
					if !hasLabel(p.body, "Business information saved") {
						return false
					}
					got, err := b.GetMyBusinessProfile(t.Context())
					if err != nil || got.Address != "New address" || len(got.BusinessHours) != 7 || len(got.Websites) != 2 {
						failf("business delta lost fields")
					}
					p.scroll.VAdjustment().SetValue(0)
					setTestAs[*gtk.Button](setTestFind(p.body, "account-photo")[0]).Emit("clicked")
					return true
				}},
				sbStepPainted(3),
				uiStep{"leave profile", func(u *ui) bool {
					p.Select("general")
					if p.Selected() != "general" || len(setTestFind(p.body, "account-photo")) != 0 {
						failf("profile controls still active")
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

func TestSettingsProfileCancelOnLeave(t *testing.T) {
	setTestIsolate(t)
	b := &pendingProfile{&accountProbe{newSetTestBackend(), make(chan string, 1)}, make(chan struct{}), make(chan struct{})}
	runUISteps(t, b, Options{Theme: "dark", Width: 1100, Height: 840}, steps(stepLoaded,
		uiStep{"open", func(u *ui) bool { openSettings(u.sidebar.c.host()).editProfile(); return true }},
		uiStep{"leave", func(u *ui) bool {
			select {
			case <-b.started:
				setTestPage(u).Select("general")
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
