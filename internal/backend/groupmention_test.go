package backend

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

const (
	bookClub  = "120363000000000009@g.us"
	chessClub = "120363000000000010@g.us"
	oldClub   = "46700000001-1500000000@g.us" // the creator's number and a time
)

// groupText is a text whose app sent along the names of the groups it
// mentions (pairs of JID and name).
func groupText(s string, pairs ...string) *waE2E.Message {
	ci := &waE2E.ContextInfo{}
	for i := 0; i+1 < len(pairs); i += 2 {
		ci.GroupMentions = append(ci.GroupMentions, &waE2E.GroupMention{GroupJID: proto.String(pairs[i]), GroupSubject: proto.String(pairs[i+1])})
	}
	return &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String(s), ContextInfo: ci}}
}

// groupNames lists the GroupName entities of m as "<covered text>=<name>".
func groupNames(t *testing.T, m model.Message) []string {
	t.Helper()
	var out []string
	for i, e := range m.Entities {
		if e.Type != textfmt.GroupName {
			continue
		}
		if i == 0 || m.Entities[i-1].Type != textfmt.Mention || m.Entities[i-1].Offset != e.Offset || m.Entities[i-1].Length != e.Length {
			t.Fatalf("name without its mention: %+v", m.Entities)
		}
		out = append(out, m.Text[e.Offset:e.Offset+e.Length]+"="+e.Data)
	}
	return out
}

func TestGroupMentionNames(t *testing.T) {
	for _, tc := range []struct {
		name string
		msg  *waE2E.Message
		want []string
	}{
		{"name", groupText("see @"+bookClub+" now", bookClub, "Book club"), []string{"@" + bookClub + "=Book club"}},
		{"old group", groupText("see @"+oldClub+" now", oldClub, "Old club"), []string{"@" + oldClub + "=Old club"}},
		{"bold", groupText("see *@"+bookClub+"* now", bookClub, "Book club"), []string{"@" + bookClub + "=Book club"}},
		{"two groups", groupText("@"+chessClub+" or @"+bookClub, bookClub, "Böcker 📚", chessClub, "שחמט"),
			[]string{"@" + chessClub + "=שחמט", "@" + bookClub + "=Böcker 📚"}},
		{"twice", groupText("@"+bookClub+" @"+bookClub, bookClub, "Book club"),
			[]string{"@" + bookClub + "=Book club", "@" + bookClub + "=Book club"}},
		{"first name counts", groupText("@"+bookClub, bookClub, "", bookClub, "Book club", bookClub, "Other"), []string{"@" + bookClub + "=Book club"}},
		{"a number is a name", groupText("@"+bookClub, bookClub, "2024"), []string{"@" + bookClub + "=2024"}},
		{"one line", groupText("@"+bookClub, bookClub, " Book\r\nclub\x00 "), []string{"@" + bookClub + "=Book club"}},
		{"no direction overrides", groupText("@"+bookClub, bookClub, "Book\u202e club\u2066"), []string{"@" + bookClub + "=Book club"}},
		{"long", groupText("@"+bookClub, bookClub, strings.Repeat("é", 5000)), []string{"@" + bookClub + "=" + strings.Repeat("é", maxGroupName) + "…"}},
		{"invalid UTF-8", groupText("@"+bookClub, bookClub, "Book\xffclub"), []string{"@" + bookClub + "=Book\uFFFDclub"}},
		{"invisible", groupText("@"+bookClub, bookClub, "\u200b\u3164 \n"), nil},
		{"another group's name", groupText("@"+bookClub, chessClub, "Chess"), nil},
		{"no name", groupText("@" + bookClub), nil},
		{"not in the text", groupText("hello", bookClub, "Book club"), nil},
		{"in code", groupText("```@"+bookClub+"```", bookClub, "Book club"), nil},
		{"a person's number", groupText("@120363000000000009 hi", bookClub, "Book club"), nil},
		{"caption", &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: proto.String("@" + bookClub),
			ContextInfo: groupText("", bookClub, "Book club").GetExtendedTextMessage().GetContextInfo()}}, []string{"@" + bookClub + "=Book club"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := convertContent(types.MessageInfo{}, tc.msg, nil).msg
			if got := groupNames(t, m); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("names %q, want %q", got, tc.want)
			}
			if raw := tc.msg.GetExtendedTextMessage().GetText(); raw != "" && textfmt.Format(m.Text, m.Entities) != raw {
				t.Fatalf("the message is no longer as sent: %q", m.Text)
			}
		})
	}
}

// A long text of short tokens with a long name for them must stay small.
func TestGroupMentionNamesBounded(t *testing.T) {
	m := convertContent(types.MessageInfo{}, groupText(strings.Repeat("@1@g.us ", 5000), "1@g.us", strings.Repeat("x", 100000)), nil).msg
	total := 0
	for _, e := range m.Entities {
		if e.Type == textfmt.GroupName {
			total += len(e.Data)
		}
	}
	if total == 0 || total > maxGroupMentions*(maxGroupName+len("…")) {
		t.Fatalf("%d bytes of names", total)
	}
}

// The name survives the store and shows in the notification and the chat
// list; an edit brings its own.
func TestGroupMentionNameStored(t *testing.T) {
	b, _ := newTestBackend(t)
	b.handleEvent(msgEvent(group, "999@s.whatsapp.net", "1", false, t0, groupText("see @"+bookClub, bookClub, "Book club")))
	check := func(want string) {
		t.Helper()
		m, err := b.st().Message(group, "1")
		if err != nil {
			t.Fatal(err)
		}
		if got := groupNames(t, m); !reflect.DeepEqual(got, []string{"@" + bookClub + "=" + want}) {
			t.Fatalf("stored names %q, want %q", got, want)
		}
		if got := notificationFor(m, model.Chat{ID: group, Name: "Family", Kind: model.ChatGroup}).Body; !strings.HasSuffix(got, "see @"+want) {
			t.Fatalf("notification %q", got)
		}
		chats, err := b.ListChats(context.Background())
		if err != nil || len(chats) != 1 || !reflect.DeepEqual(chats[0].LastEntities, m.Entities) {
			t.Fatalf("chat list %+v, %v", chats, err)
		}
	}
	check("Book club")
	edited := groupText("see @"+bookClub, bookClub, "Readers")
	b.handleEvent(msgEvent(group, "999@s.whatsapp.net", "2", false, t0.Add(time.Minute), &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Key: mkey("1"), Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(), EditedMessage: edited}}))
	check("Readers")
}

func TestPreviewTextGroupNames(t *testing.T) {
	ents := func(at, n int, name string) []model.Entity {
		return []model.Entity{{Type: textfmt.Mention, Offset: at, Length: n, Data: bookClub}, {Type: textfmt.GroupName, Offset: at, Length: n, Data: name}}
	}
	for _, tc := range []struct {
		m    model.Message
		want string
	}{
		{model.Message{Text: "hé @1@g.us ok", Entities: ents(4, 7, "Book club")}, "hé @Book club ok"},
		{model.Message{Kind: model.KindImage, Text: "@1@g.us", Entities: ents(0, 7, "Book club")}, "📷 @Book club"},
		{model.Message{Text: "one\n@1@g.us", Entities: ents(4, 7, "Book club")}, "one"},
		{model.Message{Text: "@1@g.us @1@g.us", Entities: append(ents(0, 7, "A"), ents(8, 7, "B")...)}, "@A @B"},
		{model.Message{Text: "see @1@g.us"}, "see @1"}, // no name came along, or stored before we kept them
		{model.Message{Text: "`@1@g.us`", Entities: []model.Entity{{Type: textfmt.Code, Length: 9}}}, "`@1@g.us`"},
		{model.Message{Text: "hi", Entities: ents(1, 7, "Book club")}, "hi"},
		{model.Message{Text: "hi", Entities: ents(-3, 7, "Book club")}, "hi"},
	} {
		if got := previewText(tc.m); got != tc.want {
			t.Errorf("previewText(%q) = %q, want %q", tc.m.Text, got, tc.want)
		}
	}
}

// Any text can name any group, so a lookup stays in the store: one message
// with hundreds of group IDs must not send a single query.
func TestContactNameOfGroups(t *testing.T) {
	b, g, _ := newGroupFake(t)
	ctx := context.Background()
	b.storeGroup(bookClub, " Book club ", types.EmptyJID, false, false)
	b.storeGroup("46700000001-1500000000@g.us", "2024", types.EmptyJID, true, false)
	b.storeGroup(chessClub, "\u3164", types.EmptyJID, false, false)
	for jid, want := range map[string]string{
		bookClub: "Book club", "46700000001-1500000000@g.us": "2024", chessClub: "", "120363000000000011@g.us": "",
	} {
		if got, err := b.ContactName(ctx, jid); err != nil || got != want {
			t.Errorf("ContactName(%s) = %q, %v, want %q", jid, got, err, want)
		}
	}
	for i := range 300 {
		if got, err := b.ContactName(ctx, fmt.Sprintf("1203631%011d@g.us", i)); err != nil || got != "" {
			t.Fatalf("unknown group: %q, %v", got, err)
		}
	}
	if n, sub := g.count("GetGroupInfo"), g.count("GetSubGroups"); n+sub != 0 {
		t.Fatalf("%d group and %d community queries", n, sub)
	}
	b.storeGroup(bookClub, "Readers", types.EmptyJID, false, false)
	if got, _ := b.ContactName(ctx, bookClub); got != "Readers" {
		t.Errorf("after a rename: %q", got)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := b.ContactName(canceled, bookClub); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled: %v", err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if got, err := b.ContactName(ctx, bookClub); !errors.Is(err, ErrClosed) || got != "" {
		t.Errorf("closed: %q, %v", got, err)
	}
}

// A forward, a retry and an edit take the name along that came with the
// message (each is stored from what was sent), but never one that only we
// know.
func TestGroupMentionNamesSentAlong(t *testing.T) {
	sent := convertContent(types.MessageInfo{}, groupText("*hi* @"+bookClub+" @"+bookClub+" @"+chessClub, bookClub, "Book club"), nil).msg
	want := []string{bookClub + "=Book club"}
	names := func(m *waE2E.Message) []string {
		var out []string
		for _, g := range anyContextInfo(m).GetGroupMentions() {
			out = append(out, g.GetGroupJID()+"="+g.GetGroupSubject())
		}
		return out
	}

	b, _, _, sends := newActionFake(t)
	b.storeGroup(chessClub, "Our secret chess club", types.EmptyJID, false, false)
	m := theirRow("t1", sent.Text)
	m.Entities = sent.Entities
	seedRow(t, b, m)
	out, err := b.ForwardMessage(context.Background(), actDM, "t1", []string{fwdB})
	if err != nil || len(out) != 1 {
		t.Fatalf("forward %+v, %v", out, err)
	}
	all := sends.all()
	if got := names(all[0].msg); !reflect.DeepEqual(got, want) {
		t.Errorf("forwarded names %q, want %q", got, want)
	}
	if stored, err := b.st().Message(out[0].ChatID, out[0].ID); err != nil || len(groupNames(t, stored)) != 2 {
		t.Errorf("our copy of the forward %+v, %v", stored, err)
	}

	own := ownRow(actDM, "o1", b.serverNow().Add(-time.Minute), sent.Text)
	own.Entities = sent.Entities
	seedRow(t, b, own)
	for _, tc := range []struct {
		markup string
		want   []string
	}{
		{"hello @" + bookClub, want},
		{"nobody", nil},
	} {
		if _, err := b.EditMessage(context.Background(), actDM, "o1", tc.markup); err != nil {
			t.Fatal(err)
		}
		all := sends.all()
		if got := names(sentEdit(t, all[len(all)-1]).GetEditedMessage()); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("edit to %q sends names %q, want %q", tc.markup, got, tc.want)
		}
	}
}
