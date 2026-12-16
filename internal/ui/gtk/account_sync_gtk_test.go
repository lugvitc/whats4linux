// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"slices"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// newDefaultFake is the fake default scenario (no channels, no statuses).
func newDefaultFake(t *testing.T) *fake.Backend {
	t.Helper()
	fb, err := fake.New(fake.Options{Scenario: "default", Seed: 1, AvatarDir: t.TempDir(), MediaDir: t.TempDir(), StatusStep: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fb.Close() })
	return fb
}

// The real backend learns the followed channels after connecting: an
// empty Channels tab that is showing fills in when the background sync
// announces them (EventChatListRefresh), without a tab switch.
func TestChannelsAppearAfterSync(t *testing.T) {
	setupCommunities(t)
	fb := newDefaultFake(t)
	const id = "120363000000000042@newsletter"
	runUISteps(t, fb, Options{}, steps(
		patient(stepLoaded, 3),
		stepTab(channelsTabID),
		patient(stepChanState(tabStateEmpty), 3),
		uiStep{"empty, then synced", func(u *ui) bool {
			tab := chanTab(u)
			if !hasLabel(tab.root, "No channels yet.") {
				failf("no empty label")
			}
			err := fb.FollowChannel(model.Chat{ID: id, Name: "Synced Channel"}, []model.Message{
				{ID: "p1", At: time.Now().Add(-time.Minute), Kind: model.KindText, Text: "Latest post"}})
			if err != nil {
				failf("follow: %v", err)
			}
			return true
		}},
		patient(uiStep{"listed", func(u *ui) bool {
			tab := chanTab(u)
			if tab.state != tabStateList || tab.loading {
				return false
			}
			if got := channelNames(tab); !slices.Equal(got, []string{"Synced Channel"}) {
				failf("rows %q", got)
			}
			expectLabels("preview", tab.list, "Latest post")
			return true
		}}, 3),
	)...)
}

// Status updates imported from history sync (or arriving live) are
// announced with EventStatusUpdate: the showing Status tab adds them.
func TestStatusAppearsAfterImport(t *testing.T) {
	setupStatus(t)
	fb := newDefaultFake(t)
	now := time.Now()
	at := now.Add(-time.Hour)
	var tab *statusTab
	runUISteps(t, fb, Options{}, steps(
		patient(stepLoaded, 3),
		uiStep{"show tab", func(u *ui) bool {
			u.sidebar.ShowTab(statusTabID)
			tab = statusTabIn(u)
			return tab != nil
		}},
		patient(uiStep{"loaded", func(u *ui) bool { return tab.loaded && !tab.loading }}, 3),
		uiStep{"empty, then imported", func(u *ui) bool {
			if len(tab.rows) != 0 || !hasLabel(tab.root, statusEmptyText) {
				failf("not empty: %v", rowTexts(tab))
			}
			tab.now = func() time.Time { return now }
			m := model.Message{ID: "imported-1", SenderID: "919800050377@s.whatsapp.net", SenderName: "Imported Sender",
				At: at, Kind: model.KindText, Text: "from history"}
			if err := fb.AddStatus(m); err != nil {
				failf("add: %v", err)
			}
			return true
		}},
		patient(uiStep{"row", func(u *ui) bool {
			got := rowTexts(tab)
			if len(got) == 0 {
				return false
			}
			if len(got) != 1 || !slices.Equal(got[0], []string{"Imported Sender", view.VoteTimeLabel(at, now)}) {
				failf("rows %v", got)
			}
			return true
		}}, 3),
	)...)
}
