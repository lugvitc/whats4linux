//go:build !race

package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
	"os"
	"testing"
)

func TestConversationContactFromGroup(t *testing.T) {
	setupChatInfo(t)
	dir := os.Getenv("W4L_FORWARD_SHOTS")
	runUISteps(t, newM5(t), Options{Theme: "dark", Width: 1200, Height: 850}, steps(
		patient(stepLoaded, 3), stepSelf, stepOpenSlow(fake.M5GroupID),
		uiStep{"open contact over group", func(u *ui) bool {
			openChatInfo(u.c.Host(), model.Chat{ID: fake.M5ContactID, Name: "Ananya", Kind: model.ChatDirect})
			return true
		}},
		uiStep{"profile loaded", func(u *ui) bool {
			p := panelOf(u)
			return p != nil && p.loaded
		}},
		sbStepPainted(6), stepShot(dir, "contact"),
		uiStep{"message this contact", func(u *ui) bool {
			p := panelOf(u)
			if u.chatView.ChatID() != fake.M5GroupID {
				failf("changed chat before pressing Message")
			}
			expectLabels("contact", p.nav.stack, "Message", "Voice", "Video")
			for _, w := range setTestFind(p.nav.stack, "calls-action-button") {
				if w.TooltipText() == "Message" {
					setTestAs[*gtk.Button](w).Emit("clicked")
					return true
				}
			}
			failf("missing Message button")
			return true
		}},
		uiStep{"direct chat opened", func(u *ui) bool {
			return u.chatView.ChatID() == fake.M5ContactID && panelOf(u) == nil
		}},
	)...)
}
