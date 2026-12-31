package fake

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

var _ model.GroupNamer = (*Backend)(nil)

func TestFakeGroupNameChat(t *testing.T) {
	b := newMB(t, "default")
	got, err := b.GroupName(bg, GroupChatID)
	if err != nil || got != "Family \U0001F46A\U0001F3E1" {
		t.Fatalf("GroupName(family) = %q, %v", got, err)
	}
	dev := group(2)
	got, err = b.GroupName(bg, dev)
	if err != nil || got != "Dev Team \U0001F680" {
		t.Fatalf("GroupName(dev) = %q, %v", got, err)
	}
	// A chat name is trimmed and invalid UTF-8 is ignored.
	b.mu.Lock()
	c := b.chats[dev]
	c.Name = "  Renamed Team  "
	b.chats[dev] = c
	b.mu.Unlock()
	if got, err := b.GroupName(bg, dev); err != nil || got != "Renamed Team" {
		t.Fatalf("trimmed GroupName = %q, %v", got, err)
	}
}

func TestFakeGroupNameMetadataAndCommunityParent(t *testing.T) {
	b := newMB(t, "m5")
	// The M5 community parent is group metadata, not a chat.
	if _, ok := b.chats[M5CommunityID]; ok {
		t.Fatal("M5CommunityID unexpectedly a chat")
	}
	got, err := b.GroupName(bg, M5CommunityID)
	if err != nil || got != "Green Valley Residents" {
		t.Fatalf("GroupName(community parent) = %q, %v", got, err)
	}
	// A fixture group metadata entry without a chat row also resolves.
	const onlyMeta = "120363999900000001@g.us"
	b.mu.Lock()
	b.x.groups[onlyMeta] = model.GroupInfo{JID: onlyMeta, Name: "Only Metadata"}
	b.mu.Unlock()
	if got, err := b.GroupName(bg, onlyMeta); err != nil || got != "Only Metadata" {
		t.Fatalf("GroupName(metadata only) = %q, %v", got, err)
	}
	// The M5 group metadata agrees with its chat name.
	if got, err := b.GroupName(bg, M5GroupID); err != nil || got != "Neighbourhood Watch \U0001F3D8\ufe0f" {
		t.Fatalf("GroupName(M5 group) = %q, %v", got, err)
	}
}

func TestFakeGroupNameCommunity(t *testing.T) {
	b := newMB(t, "m5")
	sub := func(n int) string { return fmt.Sprintf("1203630255500501%02d@g.us", n) }
	for _, tc := range []struct {
		name string
		jid  string
		want string
	}{
		{"announcement", sub(1), "Green Valley Residents"},
		{"joined linked group", sub(2), "Green Valley · Parents"},
		{"joined linked group 2", sub(3), "Green Valley · Gardening \U0001F331"},
		{"joined linked group 3", sub(4), "Green Valley · Marketplace"},
		{"unjoined book club", sub(10), M5UnjoinedNames[0]},
		{"unjoined fitness", sub(11), M5UnjoinedNames[1]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := b.GroupName(bg, tc.jid)
			if err != nil || got != tc.want {
				t.Fatalf("GroupName(%s) = %q, %v, want %q", tc.jid, got, err, tc.want)
			}
		})
	}
	// Unjoined linked groups are not chats or group metadata; the
	// community's details are their only source.
	b.mu.Lock()
	if _, ok := b.chats[sub(10)]; ok {
		b.mu.Unlock()
		t.Fatal("unjoined group unexpectedly a chat")
	}
	if _, ok := b.x.groups[sub(10)]; ok {
		b.mu.Unlock()
		t.Fatal("unjoined group unexpectedly group metadata")
	}
	b.mu.Unlock()
}

func TestFakeGroupNameUnknownAndInvalid(t *testing.T) {
	b := newMB(t, "m5")
	if got, err := b.GroupName(bg, "120363999999999999@g.us"); err != nil || got != "" {
		t.Fatalf("unknown GroupName = %q, %v", got, err)
	}
	for _, bad := range []string{
		"", "garbage", AliceChatID, "111@lid", "1@newsletter", "status@broadcast",
		"@g.us", "a@b@g.us", "user@G.US", "a b@g.us", "a\tb@g.us", "a\nb@g.us",
		"120363025550050001@s.whatsapp.net",
		"a:2:3@g.us", "a:@g.us", ":2@g.us", "a:+2@g.us", "a:65536@g.us", "a:2.0@g.us",
		"a.b@g.us", ".a@g.us", "a\u200b@g.us", "a\x00@g.us", "\xff@g.us",
		"a@G.US ", "a @g.us", "a@g.us@x", "\ufe0f@g.us",
	} {
		if _, err := b.GroupName(bg, bad); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("GroupName(%q) error = %v, want ErrInvalid", bad, err)
		}
	}
	// A valid-looking JID with a non-numeric user part is still a group JID.
	if got, err := b.GroupName(bg, "abc@g.us"); err != nil || got != "" {
		t.Fatalf("GroupName(abc@g.us) = %q, %v", got, err)
	}
}

func TestFakeGroupNameContextAndClosed(t *testing.T) {
	b := newMB(t, "default")
	if _, err := b.GroupName(cancelled(), GroupChatID); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled GroupName error = %v", err)
	}
	// Invalid input wins over cancellation.
	if _, err := b.GroupName(cancelled(), "bad jid"); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("cancelled invalid GroupName error = %v, want ErrInvalid", err)
	}
	_ = b.Close()
	// Closed wins over cancellation for a valid JID (ctx is checked first).
	if _, err := b.GroupName(cancelled(), GroupChatID); !errors.Is(err, context.Canceled) {
		t.Fatalf("closed+cancelled GroupName error = %v", err)
	}
	if _, err := b.GroupName(bg, "bad jid"); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("closed invalid GroupName error = %v, want ErrInvalid", err)
	}
	_, err := b.GroupName(bg, GroupChatID)
	if err != ErrClosed || !errors.Is(err, ErrClosed) || !errors.Is(err, model.ErrClosed) || errors.Is(err, model.ErrOffline) {
		t.Fatalf("closed GroupName error = %v, want ErrClosed/model.ErrClosed", err)
	}
}

func TestFakeGroupNameDeviceAndMalformedJIDs(t *testing.T) {
	b := newMB(t, "default")
	canonical := strings.TrimSuffix(GroupChatID, "@g.us")
	for _, dev := range []string{":0", ":2", ":65535"} {
		got, err := b.GroupName(bg, canonical+dev+"@g.us")
		if err != nil || got != "Family \U0001F46A\U0001F3E1" {
			t.Fatalf("GroupName(%s%s@g.us) = %q, %v", canonical, dev, got, err)
		}
	}
	if got, err := b.GroupName(bg, "abc:2@g.us"); err != nil || got != "" {
		t.Fatalf("GroupName(abc:2@g.us) = %q, %v", got, err)
	}
	for _, bad := range []string{
		canonical + ":65536@g.us", canonical + ":2:3@g.us", canonical + ":@g.us",
		canonical + ":2.0@g.us", canonical + ":x@g.us",
	} {
		if _, err := b.GroupName(bg, bad); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("GroupName(%q) error = %v, want ErrInvalid", bad, err)
		}
	}
	// Device parsing is numeric only and ASCII digits only.
	for _, bad := range []string{"a:\uff12@g.us", "a:²@g.us", "a: 2@g.us"} {
		if _, err := b.GroupName(bg, bad); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("GroupName(%q) error = %v, want ErrInvalid", bad, err)
		}
	}
}

func TestFakeGroupNameCleansRawNames(t *testing.T) {
	badNames := []string{
		" \t\n", "\u200b\u3164", "\xffBad", "+91 98765 43210", "+91 98765 - ()",
		GroupChatID, strings.ToUpper(GroupChatID), "Team@G.US",
		"Team@s.whatsapp.net", "User@lid", "Channel@newsletter", "Status@broadcast",
		"120363025550000001",
	}
	for _, bad := range badNames {
		t.Run(fmt.Sprintf("%q", bad), func(t *testing.T) {
			b := newMB(t, "default")
			b.mu.Lock()
			c := b.chats[GroupChatID]
			c.Name = bad
			b.chats[GroupChatID] = c
			b.mu.Unlock()
			if got, err := b.GroupName(bg, GroupChatID); err != nil || got != "" {
				t.Fatalf("GroupName with raw name %q = %q, %v", bad, got, err)
			}
		})
	}
	// A bad chat name falls through to clean group metadata.
	b := newMB(t, "default")
	b.mu.Lock()
	c := b.chats[GroupChatID]
	c.Name = GroupChatID
	b.chats[GroupChatID] = c
	g := b.x.groups[GroupChatID]
	g.Name = "Clean Metadata Name"
	b.x.groups[GroupChatID] = g
	b.mu.Unlock()
	if got, err := b.GroupName(bg, GroupChatID); err != nil || got != "Clean Metadata Name" {
		t.Fatalf("fallback GroupName = %q, %v", got, err)
	}
	// A community group with a bad name is skipped too.
	b = newMB(t, "m5")
	const unjoined = "120363025550050110@g.us"
	b.mu.Lock()
	b.x.communities[0].Groups[len(b.x.communities[0].Groups)-2].Name = "+91 99999 00000"
	b.mu.Unlock()
	if got, err := b.GroupName(bg, unjoined); err != nil || got != "" {
		t.Fatalf("bad community group GroupName = %q, %v", got, err)
	}
}
