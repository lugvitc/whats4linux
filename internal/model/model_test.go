package model

import (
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
		{"earlier time", Cursor{t0, "z"}, Cursor{t1, "a"}, true},
		{"equal time smaller id", Cursor{t0, "a"}, Cursor{t0, "b"}, true},
		{"equal both", Cursor{t0, "a"}, Cursor{t0, "a"}, false},
		{"equal time larger id", Cursor{t0, "b"}, Cursor{t0, "a"}, false},
		{"later", Cursor{t1, "a"}, Cursor{t0, "z"}, false},
	}
	for _, c := range cases {
		if got := c.a.Before(c.b); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

func TestMessageStatusOrder(t *testing.T) {
	order := []MessageStatus{StatusPending, StatusSent, StatusDelivered, StatusRead, StatusPlayed, StatusFailed}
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
		KindPoll, KindLocation, KindContact, KindDeleted, KindUnsupported}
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
		EventStatusUpdate, EventSettingsChanged}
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
