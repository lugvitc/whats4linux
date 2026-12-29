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

type accountProbe struct {
	*setTestBackend
	writes chan string
}

func (*accountProbe) Self(context.Context) (model.Profile, error) {
	return model.Profile{JID: "12025550138@s.whatsapp.net", Name: "Me"}, nil
}
func (*accountProbe) ProfileAbout(context.Context) (model.ProfileAbout, error) {
	return model.ProfileAbout{Text: "Available"}, nil
}
func (b *accountProbe) SetProfileName(_ context.Context, s string) error  { b.writes <- s; return nil }
func (b *accountProbe) SetProfileAbout(_ context.Context, s string) error { b.writes <- s; return nil }
func (b *accountProbe) SetProfilePhoto(context.Context, []byte) error {
	b.writes <- "photo"
	return nil
}
func (*accountProbe) PrivacyChoices(context.Context) (model.PrivacyChoices, error) {
	return model.PrivacyChoices{model.PrivacyLastSeen: "none", model.PrivacyPhoto: "contact_blacklist", model.PrivacyAbout: "contacts", model.PrivacyOnline: "match_last_seen", model.PrivacyCalls: "all", model.PrivacyGroups: "all"}, nil
}
func (b *accountProbe) SetPrivacyChoice(_ context.Context, k model.PrivacyKey, v string) error {
	b.writes <- string(k) + "=" + v
	return nil
}
func (*accountProbe) BlockedContacts(context.Context) ([]string, error) {
	return []string{"alice@s.whatsapp.net"}, nil
}
func (*accountProbe) StatusPrivacy(context.Context) (model.StatusAudience, error) {
	return model.StatusAudience{Mode: "contacts"}, nil
}
func (b *accountProbe) SetDefaultMessageTimer(context.Context, time.Duration) error {
	b.writes <- "timer"
	return nil
}

func TestSettingsProfileAndPrivacy(t *testing.T) {
	for _, theme := range []string{"dark", "light"} {
		t.Run(theme, func(t *testing.T) { testProfileAndPrivacy(t, theme) })
	}
}

func testProfileAndPrivacy(t *testing.T, theme string) {
	setTestIsolate(t)
	b := &accountProbe{newSetTestBackend(), make(chan string, 8)}
	dir := os.Getenv("W4L_SETTINGS_SHOTS")
	var p *settingsPage
	var entry *gtk.Entry
	runUISteps(t, b, Options{Theme: theme, Width: 1100, Height: 840}, steps(stepLoaded, uiStep{"open", stepOpenSettings},
		uiStep{"profile", func(u *ui) bool {
			p = setTestPage(u)
			p.Select("general")
			p.profileButton.Emit("clicked")
			return true
		}},
		uiStep{"loaded", func(u *ui) bool { return hasLabel(p.body, "Available") && hasLabel(p.body, "Me") }},
		sbStepPainted(5), stepShot(dir, "edit-profile-"+theme),
		uiStep{"edit", func(u *ui) bool {
			if p.Selected() != "profile" || p.title.Text() != "Edit profile" || p.content.VisibleChildName() != "screen" || !p.profileButton.HasCSSClass("selected") || p.list.SelectedRow() != nil || !p.search.Mapped() {
				failf("profile should be selected beside the settings list")
			}
			if len(b.writes) != 0 {
				failf("opening profile wrote account settings")
			}
			edits := setTestFind(p.body, "edit-profile-value")
			inputs := setTestFind(p.body, "profile-input")
			if len(edits) != 2 || len(inputs) != 2 {
				failf("missing profile fields")
				return true
			}
			setTestAs[*gtk.Button](edits[1]).Emit("clicked")
			entry = setTestAs[*gtk.Entry](inputs[1])
			entry.SetText("Alex")
			return true
		}},
		sbStepPainted(4), stepShot(dir, "edit-name-"+theme),
		uiStep{"save with Enter", func(u *ui) bool {
			entry.Emit("activate")
			return true
		}},
		uiStep{"name saved", func(u *ui) bool {
			if p.selfName.Text() != "Alex" {
				return false
			}
			if len(b.writes) != 1 || <-b.writes != "Alex" {
				failf("name save missing")
			}
			p.rows["privacy"].Activate()
			return true
		}},
		uiStep{"privacy read", func(u *ui) bool {
			return hasLabel(p.body, "Nobody") && hasLabel(p.body, "My contacts except…") && hasLabel(p.body, "1")
		}},
		sbStepPainted(5), stepShot(dir, "privacy-"+theme),
		uiStep{"open visibility", func(u *ui) bool {
			if p.profileButton.HasCSSClass("selected") || !p.rows["privacy"].IsSelected() || !p.search.Mapped() || p.title.Text() != "Privacy" {
				failf("privacy should be selected beside the settings list")
			}
			if len(b.writes) != 0 {
				failf("viewing privacy wrote changes")
			}
			setTestAs[*gtk.Button](gtk.BaseWidget(p.shown["last-seen"])).Emit("clicked")
			if !p.Nested() || !p.back.Visible() {
				failf("no privacy subpage")
				return true
			}
			choices := setTestFind(p.body, "privacy-choice")
			if len(choices) != 5 {
				failf("%d choices", len(choices))
				return true
			}
			setTestAs[*gtk.CheckButton](choices[1]).SetActive(true)
			return true
		}},
		uiStep{"visibility saved", func(u *ui) bool {
			if len(b.writes) == 0 {
				return false
			}
			if got := <-b.writes; got != "last=contacts" {
				failf("changed %s", got)
			}
			p.escape()
			if p.Selected() != "privacy" || p.Nested() {
				failf("lost privacy page")
			}
			p.rows["chats"].Activate()
			if p.Selected() != "chats" || p.title.Text() != "Chats" || p.back.Visible() {
				failf("could not switch to Chats")
			}
			p.escape()
			if !p.closed {
				failf("Escape did not close settings")
			}
			return true
		}},
	)...)
}
