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
func (*accountProbe) ProfileAbout(context.Context) (string, error)        { return "Available", nil }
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
func TestAccountDrawer(t *testing.T) {
	setTestIsolate(t)
	b := &accountProbe{newSetTestBackend(), make(chan string, 8)}
	dir := os.Getenv("W4L_FORWARD_SHOTS")
	var p *settingsPage
	runUISteps(t, b, Options{Theme: "dark", Width: 1100, Height: 840}, steps(stepLoaded, uiStep{"open", stepOpenSettings},
		uiStep{"profile", func(u *ui) bool { p = setTestPage(u); p.editProfile(); return true }},
		uiStep{"loaded", func(u *ui) bool { return hasLabel(p.body, "Available") && hasLabel(p.body, "Me") }},
		sbStepPainted(5), stepShot(dir, "edit-profile"),
		uiStep{"edit", func(u *ui) bool {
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
			entry := setTestAs[*gtk.Entry](inputs[1])
			entry.SetText("Alex")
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
			p.escape()
			p.Select("privacy")
			return true
		}},
		uiStep{"privacy read", func(u *ui) bool {
			return hasLabel(p.body, "Nobody") && hasLabel(p.body, "My contacts except…") && hasLabel(p.body, "1")
		}},
		sbStepPainted(5), stepShot(dir, "privacy"),
		uiStep{"open visibility", func(u *ui) bool {
			if len(b.writes) != 0 {
				failf("viewing privacy wrote changes")
			}
			setTestAs[*gtk.Button](gtk.BaseWidget(p.shown["last-seen"])).Emit("clicked")
			if !p.Nested() {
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
				failf("lost privacy drawer")
			}
			p.escape()
			if p.drawer.active || p.Selected() != "" {
				failf("did not return to settings")
			}
			return true
		}},
	)...)
}
