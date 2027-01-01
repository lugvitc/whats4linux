package model

import (
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/textfmt"
)

func TestCursorOf(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	c := CursorOf(Message{ID: "m1", At: at})
	if !c.At.Equal(at) || c.ID != "m1" {
		t.Fatalf("got %+v", c)
	}
}

func TestCursorBefore(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	t1 := t0.Add(time.Second)
	cases := []struct {
		name string
		a, b Cursor
		want bool
	}{
		{"earlier time", Cursor{At: t0, ID: "z"}, Cursor{At: t1, ID: "a"}, true},
		{"equal time smaller id", Cursor{At: t0, ID: "a"}, Cursor{At: t0, ID: "b"}, true},
		{"equal both", Cursor{At: t0, ID: "a"}, Cursor{At: t0, ID: "a"}, false},
		{"equal time larger id", Cursor{At: t0, ID: "b"}, Cursor{At: t0, ID: "a"}, false},
		{"later", Cursor{At: t1, ID: "a"}, Cursor{At: t0, ID: "z"}, false},
		// Seq orders equal times when both have one, before the ID.
		{"seq first", Cursor{At: t0, ID: "z", Seq: 1}, Cursor{At: t0, ID: "a", Seq: 2}, true},
		{"seq later", Cursor{At: t0, ID: "a", Seq: 9}, Cursor{At: t0, ID: "z", Seq: 2}, false},
		{"seq never beats time", Cursor{At: t1, ID: "a", Seq: 1}, Cursor{At: t0, ID: "z", Seq: 99}, false},
		{"unknown seq sorts first", Cursor{At: t0, ID: "z"}, Cursor{At: t0, ID: "a", Seq: 1}, true},
		{"known after unknown", Cursor{At: t0, ID: "a", Seq: 9}, Cursor{At: t0, ID: "b"}, false},
		{"equal seq: id", Cursor{At: t0, ID: "a", Seq: 3}, Cursor{At: t0, ID: "b", Seq: 3}, true},
		{"identical", Cursor{At: t0, ID: "a", Seq: 3}, Cursor{At: t0, ID: "a", Seq: 3}, false},
	}
	for _, c := range cases {
		if got := c.a.Before(c.b); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
		if c.want && (c.a.Compare(c.b) != -1 || c.b.Compare(c.a) != 1) {
			t.Errorf("%s: Compare not antisymmetric", c.name)
		}
	}
	// Transitive with mixed known and unknown sequences: sorting any
	// permutation gives one order.
	mixed := []Cursor{{At: t0, ID: "b"}, {At: t0, ID: "a", Seq: 2}, {At: t0, ID: "c", Seq: 1},
		{At: t0, ID: "a"}, {At: t1, ID: "0"}, {At: t0, ID: "d", Seq: 2}}
	want := []string{"a", "b", "c", "a", "d", "0"}
	for k := range 50 {
		perm := slices.Clone(mixed)
		rand.New(rand.NewPCG(uint64(k), 1)).Shuffle(len(perm), func(i, j int) { perm[i], perm[j] = perm[j], perm[i] })
		slices.SortFunc(perm, Cursor.Compare)
		for i, c := range perm {
			if c.ID != want[i] {
				t.Fatalf("perm %d: order %+v", k, perm)
			}
		}
		for i := range perm {
			for j := range perm {
				for l := range perm {
					if perm[i].Before(perm[j]) && perm[j].Before(perm[l]) && !perm[i].Before(perm[l]) {
						t.Fatalf("not transitive: %+v %+v %+v", perm[i], perm[j], perm[l])
					}
				}
			}
		}
	}
	m := Message{ID: "x", At: t0, Seq: 42}
	if c := CursorOf(m); c.Seq != 42 || c.ID != "x" || !c.At.Equal(t0) {
		t.Fatalf("CursorOf = %+v", c)
	}
}

func TestMessageStatusOrder(t *testing.T) {
	order := []MessageStatus{StatusPending, StatusSent, StatusDelivered, StatusRead, StatusPlayed, StatusFailed, StatusUnconfirmed}
	for i, s := range order {
		if int(s) != i {
			t.Errorf("status %d has value %d", i, s)
		}
	}
}

// Constant values are persisted and shared with the UI: append only.
func TestKindsAppendOnly(t *testing.T) {
	chatKinds := []ChatKind{ChatDirect, ChatGroup, ChatCommunity, ChatNewsletter, ChatBroadcast}
	for i, k := range chatKinds {
		if int(k) != i {
			t.Errorf("chat kind %d has value %d", i, k)
		}
	}
	msgKinds := []MessageKind{KindText, KindImage, KindVideo, KindAudio, KindDocument, KindSticker,
		KindPoll, KindLocation, KindContact, KindDeleted, KindUnsupported, KindPinNotice}
	for i, k := range msgKinds {
		if int(k) != i {
			t.Errorf("message kind %d has value %d", i, k)
		}
	}
	events := []EventType{EventQR, EventStatus, EventNewMessage, EventChatListRefresh, EventMessageStatus,
		EventChatMuted, EventChatUpdate, EventTyping, EventHistorySync, EventLoggedOut,
		EventMessageDeleted, EventPictureUpdate, EventReaction, EventMessageUpdate, EventPinsChanged,
		EventCall, EventNotificationsToggled, EventNotify,
		EventMessageRemoved, EventReceipt, EventMediaProgress, EventGroupUpdate, EventBlockChanged,
		EventStatusUpdate, EventSettingsChanged, EventStatusViewed, EventChatFolders, EventCallNotice,
		EventPresence, EventCallReaction, EventCallMissed}
	for i, e := range events {
		if int(e) != i {
			t.Errorf("event type %d has value %d", i, e)
		}
	}
}

// TestEventTypeAppendOnly pins the numeric values the C1 contracts rely on.
func TestEventTypeAppendOnly(t *testing.T) {
	if EventNotify != 17 {
		t.Fatalf("EventNotify = %d, want 17", EventNotify)
	}
	added := []EventType{EventMessageRemoved, EventReceipt, EventMediaProgress, EventGroupUpdate,
		EventBlockChanged, EventStatusUpdate, EventSettingsChanged}
	for i, e := range added {
		if int(e) != 18+i {
			t.Errorf("added event %d = %d, want %d", i, e, 18+i)
		}
	}
	states := []MediaState{MediaRemote, MediaDownloading, MediaReady, MediaFailed, MediaExpired}
	for i, s := range states {
		if int(s) != i {
			t.Errorf("media state %d = %d", i, s)
		}
	}
	galleries := []GalleryKind{GalleryMedia, GalleryLinks, GalleryDocs}
	for i, g := range galleries {
		if int(g) != i {
			t.Errorf("gallery kind %d = %d", i, g)
		}
	}
}

func TestEventCarriesNewFields(t *testing.T) {
	at := time.Unix(100, 0)
	e := Event{Type: EventReceipt, At: at, Media: &Media{State: MediaReady}, Group: &GroupInfo{JID: "g"}, Settings: &Settings{Theme: "dark"}}
	if !e.At.Equal(at) || e.Media.State != MediaReady || e.Group.JID != "g" || e.Settings.Theme != "dark" {
		t.Fatalf("event %+v", e)
	}
	m := Member{JID: "o", IsAdmin: true, IsSuperAdmin: true}
	if !m.IsSuperAdmin {
		t.Fatal("IsSuperAdmin")
	}
}

func TestEntityAliases(t *testing.T) {
	var e Entity = textfmt.Entity{Type: textfmt.Bold, Offset: 1, Length: 2}
	var typ EntityType = e.Type
	if typ != textfmt.Bold {
		t.Fatalf("got %v", typ)
	}
	text, ents := textfmt.Parse("hi *there*", nil)
	m := Message{Text: text, Entities: ents}
	if m.Text != "hi there" || len(m.Entities) != 1 || m.Entities[0] != (Entity{Type: textfmt.Bold, Offset: 3, Length: 5}) {
		t.Fatalf("got %+v", m)
	}
}

func TestBackendComposition(t *testing.T) {
	var b Backend
	var _ Auth = b
	var _ Chats = b
	var _ Messages = b
	var _ Avatars = b
}

func TestLoginStatusIsConnection(t *testing.T) {
	for _, s := range []LoginStatus{LoginConnecting, LoginConnected, LoginDisconnected} {
		if !s.IsConnection() {
			t.Errorf("%q is a connection state", s)
		}
	}
	for _, s := range []LoginStatus{LoginQR, LoginLoggedIn, LoginLoggedOut, LoginTimeout, LoginError, ""} {
		if s.IsConnection() {
			t.Errorf("%q is not a connection state", s)
		}
	}
}

// TestC5Additions pins the C5 model additions (append only).
func TestC5Additions(t *testing.T) {
	if KindPinNotice != 11 {
		t.Fatalf("KindPinNotice = %d, want 11", KindPinNotice)
	}
	c := Chat{MarkedUnread: true}
	lp := LinkPreview{HasPoster: true}
	media := Media{Size: 10, Duration: 3 * time.Second, Voice: true}
	if !c.MarkedUnread || !lp.HasPoster || media.Size != 10 || media.Duration != 3*time.Second || !media.Voice {
		t.Fatal("fields")
	}
	r := RecipientStatus{DeliveredAt: time.Unix(1, 0), ReadAt: time.Unix(2, 0), PlayedAt: time.Unix(3, 0)}
	if r.DeliveredAt.Unix() != 1 || r.ReadAt.Unix() != 2 || r.PlayedAt.Unix() != 3 {
		t.Fatal("receipt times")
	}
	if MaxReplyText != 1024 {
		t.Fatalf("MaxReplyText = %d", MaxReplyText)
	}
}

func TestHasReplySnippet(t *testing.T) {
	cases := []struct {
		m    Message
		want bool
	}{
		{Message{}, false},
		{Message{ReplyToKind: KindImage, ReplyToText: "x"}, false}, // not a reply
		{Message{ReplyToID: "q"}, false},                           // unknown snippet
		{Message{ReplyToID: "q", ReplyToText: "hi"}, true},
		{Message{ReplyToID: "q", ReplyToKind: KindImage}, true}, // image without caption
		{Message{ReplyToID: "q", ReplyToKind: KindDocument, ReplyToText: "f.pdf"}, true},
	}
	for i, c := range cases {
		if got := c.m.HasReplySnippet(); got != c.want {
			t.Errorf("%d: HasReplySnippet = %v, want %v", i, got, c.want)
		}
	}
}
