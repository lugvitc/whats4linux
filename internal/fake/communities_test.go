package fake

import (
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestFakeCommunityUnjoined(t *testing.T) {
	b := newMB(t, "m5")
	d, err := b.CommunityInfo(bg, M5CommunityID)
	if err != nil {
		t.Fatal(err)
	}
	// The listed sub-groups are joined (we are a member); the fixture's
	// other linked groups are not.
	if d.Announcement == nil || !d.Announcement.IsJoined {
		t.Fatalf("announcement %+v", d.Announcement)
	}
	unjoined := 0
	for _, g := range d.Groups {
		if !g.IsJoined {
			unjoined++
			if g.Name != M5UnjoinedNames[unjoined-1] {
				t.Fatalf("unjoined group %q", g.Name)
			}
		}
	}
	if unjoined != len(M5UnjoinedNames) || len(d.Groups) != 3+unjoined {
		t.Fatalf("groups %+v", d.Groups)
	}
	// A linked group without a fixture group keeps its fixture flag and
	// is not counted in the list.
	b.mu.Lock()
	b.x.communities[0].Groups = append(b.x.communities[0].Groups,
		model.CommunityGroup{JID: "open@g.us", Name: "Open"},
		model.CommunityGroup{JID: "flagged@g.us", Name: "Flagged", IsJoined: true})
	b.mu.Unlock()
	d, _ = b.CommunityInfo(bg, M5CommunityID)
	flags := map[string]bool{}
	for _, g := range d.Groups {
		flags[g.JID] = g.IsJoined
	}
	if flags["open@g.us"] || !flags["flagged@g.us"] {
		t.Fatalf("fixture flags %v", flags)
	}
	cs, _ := b.ListCommunities(bg)
	if cs[0].GroupCount != 5 {
		t.Fatalf("joined count %d", cs[0].GroupCount)
	}
	// Leaving a linked group makes it unjoined and uncounted.
	left := d.Groups[0].JID
	if err := b.LeaveGroup(bg, left); err != nil {
		t.Fatal(err)
	}
	d, _ = b.CommunityInfo(bg, M5CommunityID)
	for _, g := range d.Groups {
		if g.JID == left && g.IsJoined {
			t.Fatal("left group still joined")
		}
	}
	if cs, _ := b.ListCommunities(bg); cs[0].GroupCount != 4 {
		t.Fatalf("count after leave %d", cs[0].GroupCount)
	}
}
