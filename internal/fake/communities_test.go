package fake

import (
	"context"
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
	// A linked group without a fixture group keeps its fixture flag. The
	// list counts every linked group but the announcement group, joined
	// or not (what the home shows).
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
	if cs[0].GroupCount != len(d.Groups) || len(d.Groups) != 3+len(M5UnjoinedNames)+2 {
		t.Fatalf("count %d, home %d", cs[0].GroupCount, len(d.Groups))
	}
	// Leaving a linked group makes it unjoined; it is still linked.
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
	if cs, _ := b.ListCommunities(bg); cs[0].GroupCount != len(d.Groups) {
		t.Fatalf("count after leave %d", cs[0].GroupCount)
	}
}

func TestFakeCachedCommunityInfo(t *testing.T) {
	b := newMB(t, "m5")
	d, err := b.CachedCommunityInfo(bg, M5CommunityID)
	if err != nil {
		t.Fatal(err)
	}
	// What a store knows: the name and the joined groups, nothing live.
	if d.Name != "Green Valley Residents" || d.Topic != "" || d.MemberCount != 0 || !d.CreatedAt.IsZero() ||
		d.Announcement == nil || len(d.Groups) != 3 {
		t.Fatalf("cached %+v", d)
	}
	for _, g := range d.Groups {
		if !g.IsJoined {
			t.Fatalf("unjoined group %q cached", g.Name)
		}
	}
	d.Groups[0].Name = "mutated"
	if again, _ := b.CachedCommunityInfo(bg, M5CommunityID); again.Groups[0].Name == "mutated" {
		t.Fatal("details shared")
	}
	_, err = b.CachedCommunityInfo(bg, "nope@g.us")
	wantErr(t, err, model.ErrNotFound)
	// Leaving the announcement group drops it from the cache.
	if err := b.LeaveGroup(bg, d.Announcement.JID); err != nil {
		t.Fatal(err)
	}
	if d, _ := b.CachedCommunityInfo(bg, M5CommunityID); d.Announcement != nil {
		t.Fatal("left announcement cached")
	}
	ctx, cancel := context.WithCancel(bg)
	cancel()
	_, err = b.CachedCommunityInfo(ctx, M5CommunityID)
	wantErr(t, err, context.Canceled)
	b.Close()
	_, err = b.CachedCommunityInfo(bg, M5CommunityID)
	wantErr(t, err, ErrClosed)
}
