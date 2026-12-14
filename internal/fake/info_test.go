package fake

import (
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestGroupDetails(t *testing.T) {
	b := newMB(t, "m5")
	g, err := b.GroupDetails(bg, M5GroupID)
	if err != nil {
		t.Fatal(err)
	}
	if g.ParticipantCount != 14 || len(g.Members) != 14 || !g.SelfIsAdmin || !g.SelfIsMember || g.Topic == "" || !g.Locked || g.Name == "" || g.CreatedAt.IsZero() {
		t.Fatalf("group %+v", g)
	}
	if g.DisappearingTimer != 7*24*time.Hour {
		t.Fatalf("timer %v", g.DisappearingTimer)
	}
	if !g.Members[0].IsSuperAdmin || g.Members[0].JID != g.OwnerJID {
		t.Fatalf("owner first %+v", g.Members[0])
	}
	admins := 0
	for i, m := range g.Members {
		if m.IsAdmin {
			admins++
			if i > 3 {
				t.Errorf("admin %s at %d", m.Name, i)
			}
		}
	}
	if admins != 4 || g.Members[13].JID != M5UnnamedMemberJID || g.Members[13].Phone == "" {
		t.Fatalf("admins %d, last %+v", admins, g.Members[13])
	}
	for i := 5; i < 13; i++ {
		if g.Members[i-1].Name > g.Members[i].Name && !g.Members[i-1].IsAdmin {
			t.Errorf("order %s > %s", g.Members[i-1].Name, g.Members[i].Name)
		}
	}
	g.Members[0].Name = "mutated"
	if again, _ := b.GroupDetails(bg, M5GroupID); again.Members[0].Name == "mutated" {
		t.Fatal("members shared")
	}
	// timer changes through C4's setter are visible
	if err := b.SetDisappearingTimer(bg, M5GroupID, 0); err != nil {
		t.Fatal(err)
	}
	if g, _ := b.GroupDetails(bg, M5GroupID); g.DisappearingTimer != 0 {
		t.Fatalf("timer after reset %v", g.DisappearingTimer)
	}
	// community parent and sub-groups
	p, err := b.GroupDetails(bg, M5CommunityID)
	if err != nil || !p.IsParent || p.SelfIsAdmin || !p.SelfIsMember {
		t.Fatalf("parent %+v %v", p, err)
	}
	ann, _ := b.GroupDetails(bg, "120363025550050101@g.us")
	if !ann.IsDefaultSub || !ann.Announce || ann.ParentJID != M5CommunityID {
		t.Fatalf("announcement %+v", ann)
	}
	// default groups get derived metadata
	d, err := b.GroupDetails(bg, GroupChatID)
	if err != nil || d.OwnerJID != selfJID || d.CreatedAt.IsZero() || len(d.Members) != 7 || !d.SelfIsAdmin {
		t.Fatalf("derived %+v %v", d, err)
	}
	_, err = b.GroupDetails(bg, AliceChatID)
	wantErr(t, err, model.ErrNotFound)
}

func TestSortMembers(t *testing.T) {
	ms := sortMembers([]model.Member{
		{JID: "9@s", Phone: "+9"}, {JID: "1@s", Name: "zed"}, {JID: "2@s", Name: "Amy", IsAdmin: true},
		{JID: "3@s", Name: "Bob", IsAdmin: true, IsSuperAdmin: true}, {JID: "4@s", Name: "amy"}, {JID: "8@s", Phone: "+8"},
		{JID: "5@s", Name: "amy", Phone: "+1"},
	})
	var got []string
	for _, m := range ms {
		got = append(got, m.JID)
	}
	want := []string{"3@s", "2@s", "5@s", "4@s", "1@s", "8@s", "9@s"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("order %v, want %v", got, want)
		}
	}
}

func TestLeaveGroup(t *testing.T) {
	b := newMB(t, "m5")
	if err := b.LeaveGroup(bg, M5GroupID); err != nil {
		t.Fatal(err)
	}
	ev := waitFor(t, b, isType(model.EventGroupUpdate))
	if ev.ChatID != M5GroupID || ev.Group == nil || ev.Group.SelfIsMember || ev.Group.SelfIsAdmin || ev.Group.ParticipantCount != 13 {
		t.Fatalf("group event %+v", ev.Group)
	}
	if cu := waitFor(t, b, isType(model.EventChatUpdate)); cu.ChatID != M5GroupID || cu.Chat == nil {
		t.Fatalf("chat event %+v", cu)
	}
	wantErr(t, b.LeaveGroup(bg, M5GroupID), model.ErrNotAllowed)
	wantErr(t, b.LeaveGroup(bg, "nope@g.us"), model.ErrNotFound)
	// the community parent is not a listed chat: only EventGroupUpdate
	drain(b)
	if err := b.LeaveGroup(bg, M5CommunityID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, b, isType(model.EventGroupUpdate))
	noEvent(t, b)
}

func TestContactDetails(t *testing.T) {
	b := newMB(t, "m5")
	ci, err := b.ContactDetails(bg, M5ContactID)
	if err != nil || ci.About == "" || !ci.IsBusiness || ci.Name == "" || ci.AboutAt.IsZero() || ci.Blocked {
		t.Fatalf("contact %+v %v", ci, err)
	}
	ci, _ = b.ContactDetails(bg, M5BlockedID)
	if !ci.Blocked || ci.PushName == "" || ci.Name != "" {
		t.Fatalf("blocked %+v", ci)
	}
	ci, err = b.ContactDetails(bg, AliceChatID)
	if err != nil || ci.Name != "Alice Johnson" || ci.Phone == "" {
		t.Fatalf("derived %+v %v", ci, err)
	}
	ci, err = b.ContactDetails(bg, M5UnnamedMemberJID)
	if err != nil || ci.Name != "" || ci.Phone != phoneOf(M5UnnamedMemberJID) {
		t.Fatalf("unnamed member %+v %v", ci, err)
	}
	if err := b.SetDisappearingTimer(bg, AliceChatID, 24*time.Hour); err != nil {
		t.Fatal(err)
	}
	if ci, _ := b.ContactDetails(bg, AliceChatID); ci.DisappearingTimer != 24*time.Hour {
		t.Fatalf("timer %v", ci.DisappearingTimer)
	}
	b.mu.Lock()
	b.x.names["123@lid"] = "Lid Person"
	b.mu.Unlock()
	if ci, err := b.ContactDetails(bg, "123@lid"); err != nil || ci.Phone != "" || ci.Name != "Lid Person" {
		t.Fatalf("lid %+v %v", ci, err)
	}
	_, err = b.ContactDetails(bg, "919999999999@s.whatsapp.net")
	wantErr(t, err, model.ErrNotFound)
	for _, bad := range []string{"", "x", "@s.whatsapp.net", "a b@s.whatsapp.net", GroupChatID} {
		_, err = b.ContactDetails(bg, bad)
		wantErr(t, err, model.ErrInvalid)
	}
}

func TestBlocker(t *testing.T) {
	b := newMB(t, "m5")
	if blocked, err := b.IsBlocked(bg, M5BlockedID); err != nil || !blocked {
		t.Fatalf("fixture %v %v", blocked, err)
	}
	if err := b.SetBlocked(bg, M5BlockedID, false); err != nil {
		t.Fatal(err)
	}
	ev := waitFor(t, b, isType(model.EventBlockChanged))
	if ev.JID != M5BlockedID || ev.Enabled {
		t.Fatalf("event %+v", ev)
	}
	if ci, _ := b.ContactDetails(bg, M5BlockedID); ci.Blocked {
		t.Fatal("still blocked")
	}
	if err := b.SetBlocked(bg, AliceChatID, true); err != nil {
		t.Fatal(err)
	}
	if ev := waitFor(t, b, isType(model.EventBlockChanged)); !ev.Enabled {
		t.Fatal("block event")
	}
	if blocked, _ := b.IsBlocked(bg, AliceChatID); !blocked {
		t.Fatal("not blocked")
	}
	for _, bad := range []string{"", GroupChatID, selfJID} {
		wantErr(t, b.SetBlocked(bg, bad, true), model.ErrInvalid)
	}
	_, err := b.IsBlocked(bg, GroupChatID)
	wantErr(t, err, model.ErrInvalid)
	wantErr(t, b.ReportChat(bg, M5BlockedID), model.ErrUnsupported)
	wantErr(t, b.ReportChat(bg, "nope"), model.ErrNotFound)
}

func TestChatGallery(t *testing.T) {
	b := newMB(t, "m5")
	for kind, want := range map[model.GalleryKind]int{model.GalleryMedia: M5GalleryMedia, model.GalleryLinks: M5GalleryLinks, model.GalleryDocs: M5GalleryDocs} {
		all, err := b.ChatGallery(bg, M5GroupID, kind, 200, nil)
		if err != nil || len(all) != want {
			t.Fatalf("kind %d: %d %v", kind, len(all), err)
		}
		for i := 1; i < len(all); i++ {
			if !model.CursorOf(all[i]).Before(model.CursorOf(all[i-1])) {
				t.Fatalf("kind %d not newest first", kind)
			}
		}
		// page by 5
		var paged []model.Message
		var cur *model.Cursor
		for {
			page, err := b.ChatGallery(bg, M5GroupID, kind, 5, cur)
			if err != nil {
				t.Fatal(err)
			}
			if len(page) == 0 {
				break
			}
			paged = append(paged, page...)
			c := model.CursorOf(page[len(page)-1])
			cur = &c
		}
		if len(paged) != want {
			t.Fatalf("kind %d paged %d", kind, len(paged))
		}
	}
	if one, _ := b.ChatGallery(bg, M5GroupID, model.GalleryMedia, 0, nil); len(one) != 1 {
		t.Fatalf("limit clamp %d", len(one))
	}
	// deleted messages leave the gallery
	b.mu.Lock()
	i, _ := b.msgIndexLocked(M5GroupID, "m5-doc-3")
	b.msgs[M5GroupID][i].Deleted = true
	b.mu.Unlock()
	if docs, _ := b.ChatGallery(bg, M5GroupID, model.GalleryDocs, 50, nil); len(docs) != M5GalleryDocs-1 {
		t.Fatalf("after revoke %d", len(docs))
	}
	if got, _ := b.ChatGallery(bg, AliceChatID, model.GalleryDocs, 50, nil); got == nil {
		t.Fatal("nil page")
	}
	_, err := b.ChatGallery(bg, M5GroupID, model.GalleryKind(9), 5, nil)
	wantErr(t, err, model.ErrInvalid)
	_, err = b.ChatGallery(bg, M5GroupID, model.GalleryKind(-1), 5, nil)
	wantErr(t, err, model.ErrInvalid)
	_, err = b.ChatGallery(bg, "nope", model.GalleryMedia, 5, nil)
	wantErr(t, err, model.ErrNotFound)
}

func TestCommunities(t *testing.T) {
	b := newMB(t, "m5")
	cs, err := b.ListCommunities(bg)
	if err != nil || len(cs) != 1 || cs[0].JID != M5CommunityID || cs[0].GroupCount != 3+len(M5UnjoinedNames) {
		t.Fatalf("%+v %v", cs, err)
	}
	d, err := b.CommunityInfo(bg, M5CommunityID)
	if err != nil || d.Announcement == nil || !d.Announcement.IsAnnouncement || len(d.Groups) != 3+len(M5UnjoinedNames) || d.Topic == "" || d.MemberCount != 3 {
		t.Fatalf("%+v %v", d, err)
	}
	d.Groups[0].Name = "mutated"
	d.Announcement.Name = "mutated"
	again, _ := b.CommunityInfo(bg, M5CommunityID)
	if again.Groups[0].Name == "mutated" || again.Announcement.Name == "mutated" {
		t.Fatal("details shared")
	}
	_, err = b.CommunityInfo(bg, "nope@g.us")
	wantErr(t, err, model.ErrNotFound)
	chats, _ := b.ListChats(bg)
	subs := 0
	for _, c := range chats {
		if c.ParentJID == M5CommunityID {
			subs++
		}
	}
	if subs != 4 {
		t.Fatalf("listed sub-groups %d", subs)
	}
	// two communities sort by name; announcement groups are never counted
	b.mu.Lock()
	b.x.communities = append(b.x.communities, model.CommunityDetails{JID: "c2@g.us", Name: "Alpha", Groups: []model.CommunityGroup{{JID: "g@g.us", IsJoined: true}}})
	b.mu.Unlock()
	cs, _ = b.ListCommunities(bg)
	if cs[0].Name != "Alpha" || cs[0].GroupCount != 1 {
		t.Fatalf("%+v", cs)
	}
	if d, err := b.CommunityInfo(bg, "c2@g.us"); err != nil || d.Announcement != nil {
		t.Fatalf("%+v %v", d, err)
	}
}

func TestChannels(t *testing.T) {
	b := newMB(t, "m5")
	chs, err := b.ListChannels(bg)
	if err != nil || len(chs) != 3 {
		t.Fatalf("%+v %v", chs, err)
	}
	for i, c := range chs {
		if c.Kind != model.ChatNewsletter || c.LastMessage == "" {
			t.Errorf("channel %+v", c)
		}
		if i > 0 && c.LastAt.After(chs[i-1].LastAt) {
			t.Error("not newest first")
		}
		msgs, err := b.FetchMessages(bg, c.ID, 50, nil)
		if err != nil || len(msgs) == 0 {
			t.Errorf("fetch %s: %v", c.ID, err)
		}
	}
	chats, _ := b.ListChats(bg)
	for _, c := range chats {
		if c.Kind == model.ChatNewsletter {
			t.Fatal("channel in the chat list")
		}
	}
	d := newMB(t, "default")
	if chs, err := d.ListChannels(bg); err != nil || chs == nil || len(chs) != 0 {
		t.Fatalf("default %+v %v", chs, err)
	}
}

func TestStatusUpdates(t *testing.T) {
	b := newMB(t, "m5")
	gs, err := b.StatusUpdates(bg)
	if err != nil || len(gs) != 3 {
		t.Fatalf("%+v %v", gs, err)
	}
	byID := map[string]model.StatusGroup{}
	for i, g := range gs {
		byID[g.SenderID] = g
		if i > 0 && g.LastAt.After(gs[i-1].LastAt) {
			t.Error("not newest first")
		}
		if g.Name == "" {
			t.Errorf("no name %s", g.SenderID)
		}
		for _, u := range g.Updates {
			if u.ChatID != model.StatusBroadcastJID {
				t.Errorf("chat %s", u.ChatID)
			}
		}
	}
	text, img, two := byID[M5StatusIDs[0]], byID[M5StatusIDs[1]], byID[M5StatusIDs[2]]
	if len(text.Updates) != 1 || text.Updates[0].Kind != model.KindText { // the 30 h old one expired
		t.Fatalf("text %+v", text)
	}
	if len(img.Updates) != 1 || img.Updates[0].Media == nil || img.Updates[0].Media.LocalPath == "" {
		t.Fatalf("image %+v", img)
	}
	if len(two.Updates) != 2 || !two.Updates[0].At.Before(two.Updates[1].At) || !two.LastAt.Equal(two.Updates[1].At) {
		t.Fatalf("two %+v", two)
	}
	// a sender without a contact name falls back to the push name
	b.mu.Lock()
	b.x.statuses = append(b.x.statuses, model.Message{ID: "s", ChatID: model.StatusBroadcastJID, SenderID: "919000000001@s.whatsapp.net", SenderName: "Push", At: fixedNow})
	b.mu.Unlock()
	if gs, _ := b.StatusUpdates(bg); gs[0].Name != "Push" {
		t.Fatalf("push name %+v", gs[0])
	}
}
