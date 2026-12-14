package backend

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	mtypes "github.com/lugvitc/whats4linux/internal/types"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

var convAt = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

// testCanon maps the LID 111 to the PN 999 like a populated LID store.
func testCanon(j types.JID) types.JID {
	return canonicalJID(context.Background(), newFakeLIDs("111", "999"), j)
}

func info(chat, sender string, fromMe bool) types.MessageInfo {
	return types.MessageInfo{
		MessageSource: types.MessageSource{Chat: jid(chat), Sender: jid(sender), IsFromMe: fromMe,
			IsGroup: strings.HasSuffix(chat, "@g.us")},
		ID:        "M1",
		PushName:  "Alice",
		Timestamp: convAt,
	}
}

func base(chat, sender string, fromMe bool) model.Message {
	return model.Message{
		ID: "M1", ChatID: chat, SenderID: sender, SenderName: "Alice", FromMe: fromMe,
		At: convAt, Kind: model.KindText, Status: model.StatusSent,
	}
}

func with(m model.Message, f func(*model.Message)) model.Message {
	f(&m)
	return m
}

const (
	dm    = "555@s.whatsapp.net"
	group = "123-456@g.us"
)

func ent(t textfmt.EntityType, off, n int, data string) model.Entity {
	return model.Entity{Type: t, Offset: off, Length: n, Data: data}
}

func TestConvertText(t *testing.T) {
	key := func(id string) *waCommon.MessageKey { return &waCommon.MessageKey{ID: proto.String(id)} }
	week := uint32(7 * 24 * 3600)
	cases := []struct {
		name string
		info types.MessageInfo
		in   *waE2E.Message
		want converted
	}{
		{
			name: "conversation with markup",
			info: info(dm, dm, false),
			in:   &waE2E.Message{Conversation: proto.String("hello *world*")},
			want: converted{op: opSave, msg: with(base(dm, dm, false), func(m *model.Message) {
				m.Text, m.Entities = "hello world", []model.Entity{ent(textfmt.Bold, 6, 5, "")}
			})},
		},
		{
			name: "LID chat and sender are canonicalised",
			info: info("111@lid", "111:3@lid", false),
			in:   &waE2E.Message{Conversation: proto.String("hi")},
			want: converted{op: opSave, msg: with(base("999@s.whatsapp.net", "999@s.whatsapp.net", false), func(m *model.Message) {
				m.Text = "hi"
			})},
		},
		{
			name: "own message",
			info: info(dm, "777:4@s.whatsapp.net", true),
			in:   &waE2E.Message{Conversation: proto.String("me")},
			want: converted{op: opSave, msg: with(base(dm, "777@s.whatsapp.net", true), func(m *model.Message) {
				m.Text = "me"
			})},
		},
		{
			name: "extended text with mentions, reply and forward",
			info: info(group, "222@s.whatsapp.net", false),
			in: &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
				Text: proto.String("hi @111 and @222"),
				ContextInfo: &waE2E.ContextInfo{
					MentionedJID: []string{"111@lid", "222@s.whatsapp.net"},
					StanzaID:     proto.String("Q1"),
					Participant:  proto.String("111@lid"),
					IsForwarded:  proto.Bool(true),
				},
			}},
			want: converted{op: opSave, msg: with(base(group, "222@s.whatsapp.net", false), func(m *model.Message) {
				m.Text = "hi @111 and @222"
				m.Entities = []model.Entity{
					ent(textfmt.Mention, 3, 4, "999@s.whatsapp.net"),
					ent(textfmt.Mention, 12, 4, "222@s.whatsapp.net"),
				}
				m.ReplyToID, m.ReplyToSender, m.Forwarded, m.ForwardingScore = "Q1", "999@s.whatsapp.net", true, 1
			})},
		},
		{
			name: "extended text with link preview",
			info: info(dm, dm, false),
			in: &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
				Text:                proto.String("see https://go.dev"),
				MatchedText:         proto.String("https://go.dev"),
				Title:               proto.String("Go"),
				Description:         proto.String("The Go language"),
				JPEGThumbnail:       []byte{1, 2},
				ThumbnailDirectPath: proto.String("/dp"),
				MediaKey:            []byte{3},
				ThumbnailSHA256:     []byte{4},
				ThumbnailEncSHA256:  []byte{5},
			}},
			want: converted{op: opSave, msg: with(base(dm, dm, false), func(m *model.Message) {
				m.Text = "see https://go.dev"
				m.Entities = []model.Entity{ent(textfmt.URL, 4, 14, "https://go.dev")}
			}), preview: &store.LinkPreview{URL: "https://go.dev", Title: "Go", Description: "The Go language",
				Thumbnail: []byte{1, 2}, DirectPath: "/dp", MediaKey: []byte{3}, FileSHA256: []byte{4}, FileEncSHA256: []byte{5}}},
		},
		{
			name: "image with caption and mention",
			info: info(group, "222@s.whatsapp.net", false),
			in: &waE2E.Message{ImageMessage: &waE2E.ImageMessage{
				Caption: proto.String("_look_ @111"), URL: proto.String("u"), Mimetype: proto.String("image/jpeg"),
				DirectPath: proto.String("/d"), MediaKey: []byte{1}, FileSHA256: []byte{2}, FileEncSHA256: []byte{3},
				Width: proto.Uint32(640), Height: proto.Uint32(480), JPEGThumbnail: []byte{9},
				ContextInfo: &waE2E.ContextInfo{MentionedJID: []string{"111@lid"}},
			}},
			want: converted{op: opSave, msg: with(base(group, "222@s.whatsapp.net", false), func(m *model.Message) {
				m.Kind, m.Text = model.KindImage, "look @111"
				m.Entities = []model.Entity{ent(textfmt.Italic, 0, 4, ""), ent(textfmt.Mention, 5, 4, "999@s.whatsapp.net")}
			}), media: &store.Media{Type: int(mtypes.MediaTypeImage), URL: "u", Mimetype: "image/jpeg", DirectPath: "/d",
				MediaKey: []byte{1}, FileSHA256: []byte{2}, FileEncSHA256: []byte{3}, Width: 640, Height: 480, Thumbnail: []byte{9}}},
		},
		{
			name: "gif video",
			info: info(dm, dm, false),
			in: &waE2E.Message{VideoMessage: &waE2E.VideoMessage{
				Mimetype: proto.String("video/mp4"), GifPlayback: proto.Bool(true), Width: proto.Uint32(2), Height: proto.Uint32(3),
				JPEGThumbnail: []byte{7}, ContextInfo: &waE2E.ContextInfo{StanzaID: proto.String("R"), IsForwarded: proto.Bool(true)},
			}},
			want: converted{op: opSave, msg: with(base(dm, dm, false), func(m *model.Message) {
				m.Kind, m.ReplyToID, m.Forwarded, m.ForwardingScore = model.KindVideo, "R", true, 1
			}), media: &store.Media{Type: int(mtypes.MediaTypeVideo), Mimetype: "video/mp4", Width: 2, Height: 3, GifPlayback: true, Thumbnail: []byte{7}}},
		},
		{
			name: "round video note",
			info: info(dm, dm, false),
			in:   &waE2E.Message{PtvMessage: &waE2E.VideoMessage{Mimetype: proto.String("video/mp4"), JPEGThumbnail: []byte{8}}},
			want: converted{op: opSave, msg: with(base(dm, dm, false), func(m *model.Message) { m.Kind = model.KindVideo }),
				media: &store.Media{Type: int(mtypes.MediaTypeVideo), Mimetype: "video/mp4", Thumbnail: []byte{8}, PTV: true}},
		},
		{
			name: "voice note",
			info: info(dm, dm, false),
			in:   &waE2E.Message{AudioMessage: &waE2E.AudioMessage{Mimetype: proto.String("audio/ogg"), ContextInfo: &waE2E.ContextInfo{StanzaID: proto.String("A")}}},
			want: converted{op: opSave, msg: with(base(dm, dm, false), func(m *model.Message) { m.Kind, m.ReplyToID = model.KindAudio, "A" }),
				media: &store.Media{Type: int(mtypes.MediaTypeAudio), Mimetype: "audio/ogg"}},
		},
		{
			name: "document with caption in a wrapper",
			info: info(dm, dm, false),
			in: &waE2E.Message{DocumentWithCaptionMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{
				DocumentMessage: &waE2E.DocumentMessage{FileName: proto.String("a.pdf"), Caption: proto.String("~old~"), Mimetype: proto.String("application/pdf")},
			}}},
			want: converted{op: opSave, msg: with(base(dm, dm, false), func(m *model.Message) {
				m.Kind, m.Text, m.FileName = model.KindDocument, "old", "a.pdf"
				m.Entities = []model.Entity{ent(textfmt.Strike, 0, 3, "")}
			}), media: &store.Media{Type: int(mtypes.MediaTypeDocument), Mimetype: "application/pdf", FileName: "a.pdf"}},
		},
		{
			name: "sticker",
			info: info(dm, dm, false),
			in:   &waE2E.Message{StickerMessage: &waE2E.StickerMessage{Mimetype: proto.String("image/webp"), Width: proto.Uint32(512), Height: proto.Uint32(512)}},
			want: converted{op: opSave, msg: with(base(dm, dm, false), func(m *model.Message) { m.Kind = model.KindSticker }),
				media: &store.Media{Type: int(mtypes.MediaTypeSticker), Mimetype: "image/webp", Width: 512, Height: 512}},
		},
		{
			name: "ephemeral wrapper",
			info: info(dm, dm, false),
			in:   &waE2E.Message{EphemeralMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{Conversation: proto.String("poof")}}},
			want: converted{op: opSave, msg: with(base(dm, dm, false), func(m *model.Message) { m.Text = "poof" })},
		},
		{
			name: "edit",
			info: info(dm, dm, false),
			in: &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
				Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(), Key: key("T1"),
				EditedMessage: &waE2E.Message{Conversation: proto.String("new *b*")},
			}},
			want: converted{op: opEdit, target: "T1", msg: with(base(dm, dm, false), func(m *model.Message) {
				m.ID, m.Text, m.Edited = "T1", "new b", true
				m.Entities = []model.Entity{ent(textfmt.Bold, 4, 1, "")}
			})},
		},
		{
			name: "edit of a caption",
			info: info(dm, dm, false),
			in: &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
				Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(), Key: key("T1"),
				EditedMessage: &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: proto.String("cap")}},
			}},
			want: converted{op: opEdit, target: "T1", msg: with(base(dm, dm, false), func(m *model.Message) {
				m.ID, m.Text, m.Edited, m.Kind = "T1", "cap", true, model.KindImage
			})},
		},
		{
			name: "edit without target is skipped",
			info: info(dm, dm, false),
			in: &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
				Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(), EditedMessage: &waE2E.Message{Conversation: proto.String("x")},
			}},
			want: converted{op: opSkip},
		},
		{
			name: "revoke",
			info: info(dm, dm, false),
			in:   &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_REVOKE.Enum(), Key: key("T2")}},
			want: converted{op: opRevoke, target: "T2", msg: base(dm, dm, false)},
		},
		{
			name: "revoke without target is skipped",
			info: info(dm, dm, false),
			in:   &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_REVOKE.Enum()}},
			want: converted{op: opSkip},
		},
		{
			name: "other protocol message is skipped",
			info: info(dm, dm, false),
			in:   &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_EPHEMERAL_SETTING.Enum()}},
			want: converted{op: opSkip},
		},
		{
			name: "reaction",
			info: info(group, "111@lid", false),
			in:   &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{Key: key("T3"), Text: proto.String("👍")}},
			want: converted{op: opReaction, target: "T3", emoji: "👍", msg: base(group, "999@s.whatsapp.net", false)},
		},
		{
			name: "reaction removal",
			info: info(dm, dm, true),
			in:   &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{Key: key("T3")}},
			want: converted{op: opReaction, target: "T3", msg: base(dm, dm, true)},
		},
		{
			name: "reaction without target is skipped",
			info: info(dm, dm, false),
			in:   &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{Text: proto.String("x")}},
			want: converted{op: opSkip},
		},
		{
			name: "poll vote",
			info: info(group, "222@s.whatsapp.net", false),
			in:   &waE2E.Message{PollUpdateMessage: &waE2E.PollUpdateMessage{PollCreationMessageKey: key("P1")}},
			want: converted{op: opPollVote, target: "P1", msg: base(group, "222@s.whatsapp.net", false)},
		},
		{
			name: "poll vote without poll is skipped",
			info: info(group, "222@s.whatsapp.net", false),
			in:   &waE2E.Message{PollUpdateMessage: &waE2E.PollUpdateMessage{}},
			want: converted{op: opSkip},
		},
		{
			name: "pin for a week",
			info: info(group, "222@s.whatsapp.net", false),
			in: &waE2E.Message{
				PinInChatMessage:   &waE2E.PinInChatMessage{Key: key("T4"), Type: waE2E.PinInChatMessage_PIN_FOR_ALL.Enum()},
				MessageContextInfo: &waE2E.MessageContextInfo{MessageAddOnDurationInSecs: &week},
			},
			want: converted{op: opPin, target: "T4", pin: true, expiry: 7 * 24 * time.Hour, msg: base(group, "222@s.whatsapp.net", false)},
		},
		{
			name: "pin without duration does not panic",
			info: info(group, "222@s.whatsapp.net", false),
			in:   &waE2E.Message{PinInChatMessage: &waE2E.PinInChatMessage{Key: key("T4"), Type: waE2E.PinInChatMessage_PIN_FOR_ALL.Enum()}},
			want: converted{op: opPin, target: "T4", pin: true, msg: base(group, "222@s.whatsapp.net", false)},
		},
		{
			name: "unpin",
			info: info(group, "222@s.whatsapp.net", false),
			in:   &waE2E.Message{PinInChatMessage: &waE2E.PinInChatMessage{Key: key("T4"), Type: waE2E.PinInChatMessage_UNPIN_FOR_ALL.Enum()}},
			want: converted{op: opPin, target: "T4", msg: base(group, "222@s.whatsapp.net", false)},
		},
		{
			name: "pin of unknown type is skipped",
			info: info(group, "222@s.whatsapp.net", false),
			in:   &waE2E.Message{PinInChatMessage: &waE2E.PinInChatMessage{Key: key("T4")}},
			want: converted{op: opSkip},
		},
		{
			name: "poll creation",
			info: info(group, "222@s.whatsapp.net", false),
			in: &waE2E.Message{PollCreationMessageV3: &waE2E.PollCreationMessage{
				Name: proto.String("Lunch?"), SelectableOptionsCount: proto.Uint32(1),
				Options: []*waE2E.PollCreationMessage_Option{{OptionName: proto.String("Pizza")}, {OptionName: proto.String("Sushi")}},
			}},
			want: converted{op: opSave, msg: with(base(group, "222@s.whatsapp.net", false), func(m *model.Message) {
				m.Kind, m.Text = model.KindPoll, "Lunch?"
			}), poll: &store.Poll{Name: "Lunch?", Options: []string{"Pizza", "Sushi"}, SelectableCount: 1}},
		},
		{
			name: "poll creation v1 and v2",
			info: info(dm, dm, false),
			in:   &waE2E.Message{PollCreationMessage: &waE2E.PollCreationMessage{Name: proto.String("Q")}},
			want: converted{op: opSave, msg: with(base(dm, dm, false), func(m *model.Message) {
				m.Kind, m.Text = model.KindPoll, "Q"
			}), poll: &store.Poll{Name: "Q", Options: []string{}}},
		},
		{
			name: "keep in chat is skipped",
			info: info(dm, dm, false),
			in:   &waE2E.Message{KeepInChatMessage: &waE2E.KeepInChatMessage{}},
			want: converted{op: opSkip},
		},
		{
			name: "nil message is skipped",
			info: info(dm, dm, false),
			in:   nil,
			want: converted{op: opSkip},
		},
		{
			name: "sender key distribution only is skipped",
			info: info(group, dm, false),
			in: &waE2E.Message{
				SenderKeyDistributionMessage: &waE2E.SenderKeyDistributionMessage{GroupID: proto.String(group)},
				MessageContextInfo:           &waE2E.MessageContextInfo{},
			},
			want: converted{op: opSkip},
		},
		{
			name: "unknown content is unsupported",
			info: info(dm, dm, false),
			in:   &waE2E.Message{ProductMessage: &waE2E.ProductMessage{}},
			want: converted{op: opSave, msg: with(base(dm, dm, false), func(m *model.Message) { m.Kind = model.KindUnsupported })},
		},
		{
			name: "buttons message text is parsed",
			info: info(dm, dm, false),
			in:   &waE2E.Message{ButtonsMessage: &waE2E.ButtonsMessage{ContentText: proto.String("*Hi*")}},
			want: converted{op: opSave, msg: with(base(dm, dm, false), func(m *model.Message) {
				m.Text, m.Entities = "Hi", []model.Entity{ent(textfmt.Bold, 0, 2, "")}
			}), card: &model.BusinessCard{Format: model.CardButtons}},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := convert(c.info, c.in, testCanon)
			// content is the unwrapped input for every operation (checked
			// here; the table compares the rest).
			if want := unwrapMessage(c.in); (got.op == opSkip) != (got.content == nil) || (got.op != opSkip && got.content != want) {
				t.Errorf("content %p, want %p (op %d)", got.content, want, got.op)
			}
			got.content = nil
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("convert:\n got  %+v\n want %+v", got, c.want)
			}
		})
	}
}

func TestConvertSpecialMessages(t *testing.T) {
	in := info(dm, dm, false)
	cases := []struct {
		name     string
		msg      *waE2E.Message
		kind     model.MessageKind
		contains []string
		urlData  string
	}{
		{"location", &waE2E.Message{LocationMessage: &waE2E.LocationMessage{
			Name: proto.String("Cafe"), Address: proto.String("Main St 1"),
			DegreesLatitude: proto.Float64(12.5), DegreesLongitude: proto.Float64(-3.25),
		}}, model.KindLocation, []string{"Cafe", "Main St 1"}, "https://www.google.com/maps?q=12.500000,-3.250000"},
		{"location without name", &waE2E.Message{LocationMessage: &waE2E.LocationMessage{}}, model.KindLocation,
			[]string{"Location"}, "https://www.google.com/maps?q=0.000000,0.000000"},
		{"live location", &waE2E.Message{LiveLocationMessage: &waE2E.LiveLocationMessage{
			Caption: proto.String("omw"), DegreesLatitude: proto.Float64(1), DegreesLongitude: proto.Float64(2),
		}}, model.KindLocation, []string{"Live location", "omw"}, "https://www.google.com/maps?q=1.000000,2.000000"},
		{"contact", &waE2E.Message{ContactMessage: &waE2E.ContactMessage{
			DisplayName: proto.String("Bob"), Vcard: proto.String("BEGIN:VCARD\nTEL;type=CELL;waid=15550001:+1 555 0001\nEND:VCARD"),
		}}, model.KindContact, []string{"Bob", "+1 555 0001"}, ""},
		{"contact without phone", &waE2E.Message{ContactMessage: &waE2E.ContactMessage{DisplayName: proto.String("Eve")}},
			model.KindContact, []string{"Eve"}, ""},
		{"contacts array", &waE2E.Message{ContactsArrayMessage: &waE2E.ContactsArrayMessage{
			Contacts: []*waE2E.ContactMessage{{DisplayName: proto.String("A")}, {DisplayName: proto.String("B")}},
		}}, model.KindContact, []string{"A", "B"}, ""},
		{"empty contacts array", &waE2E.Message{ContactsArrayMessage: &waE2E.ContactsArrayMessage{DisplayName: proto.String("Team")}},
			model.KindContact, []string{"Team"}, ""},
		{"group invite", &waE2E.Message{GroupInviteMessage: &waE2E.GroupInviteMessage{
			GroupName: proto.String("Club"), InviteCode: proto.String("ABC"), Caption: proto.String("join"),
		}}, model.KindText, []string{"Group invite: Club", "join"}, "https://chat.whatsapp.com/ABC"},
		{"event", &waE2E.Message{EventMessage: &waE2E.EventMessage{
			Name: proto.String("Party"), IsCanceled: proto.Bool(true), StartTime: proto.Int64(convAt.Unix()),
			Location: &waE2E.LocationMessage{Name: proto.String("Hall")}, Description: proto.String("bring snacks"),
		}}, model.KindText, []string{"Party", "canceled", "Hall", "bring snacks"}, ""},
		{"list", &waE2E.Message{ListMessage: &waE2E.ListMessage{Title: proto.String("Menu"), Description: proto.String("pick")}},
			model.KindText, []string{"Menu", "pick"}, ""},
		{"template", &waE2E.Message{TemplateMessage: &waE2E.TemplateMessage{
			HydratedTemplate: &waE2E.TemplateMessage_HydratedFourRowTemplate{HydratedContentText: proto.String("tpl")},
		}}, model.KindText, []string{"tpl"}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := convert(in, c.msg, testCanon)
			if got.op != opSave || got.msg.Kind != c.kind {
				t.Fatalf("op %v kind %v, want save kind %v", got.op, got.msg.Kind, c.kind)
			}
			for _, s := range c.contains {
				if !strings.Contains(got.msg.Text, s) {
					t.Errorf("text %q lacks %q", got.msg.Text, s)
				}
			}
			if strings.ContainsAny(got.msg.Text, "<>") {
				t.Errorf("text %q looks like HTML", got.msg.Text)
			}
			var url string
			for _, e := range got.msg.Entities {
				if e.Offset < 0 || e.Offset+e.Length > len(got.msg.Text) {
					t.Fatalf("entity %+v outside text %q", e, got.msg.Text)
				}
				if e.Type == textfmt.URL {
					url = e.Data
					if got.msg.Text[e.Offset:e.Offset+e.Length] != e.Data {
						t.Errorf("URL entity covers %q, data %q", got.msg.Text[e.Offset:e.Offset+e.Length], e.Data)
					}
				}
			}
			if url != c.urlData {
				t.Errorf("URL entity %q, want %q", url, c.urlData)
			}
		})
	}
	// An empty list or buttons message is unsupported rather than an empty
	// text message (an empty template asks to open it on the phone:
	// TestConvertTemplateNoBody).
	for _, m := range []*waE2E.Message{
		{ListMessage: &waE2E.ListMessage{}},
		{ButtonsMessage: &waE2E.ButtonsMessage{}},
	} {
		if got := convert(in, m, testCanon); got.msg.Kind != model.KindUnsupported {
			t.Errorf("%v: kind %v, want unsupported", m, got.msg.Kind)
		}
	}
}

func TestConvertNilCanonUsesNonAD(t *testing.T) {
	got := convert(info("1:2@s.whatsapp.net", "3:4@s.whatsapp.net", false), &waE2E.Message{Conversation: proto.String("x")}, nil)
	if got.msg.ChatID != "1@s.whatsapp.net" || got.msg.SenderID != "3@s.whatsapp.net" {
		t.Fatalf("got chat %q sender %q", got.msg.ChatID, got.msg.SenderID)
	}
}

func TestConvertInvalidUTF8(t *testing.T) {
	got := convert(info(dm, dm, false), &waE2E.Message{Conversation: proto.String("bad \xff *b*")}, testCanon)
	if !strings.Contains(got.msg.Text, "�") {
		t.Fatalf("invalid UTF-8 kept: %q", got.msg.Text)
	}
}

func TestStatusFromWeb(t *testing.T) {
	cases := map[waWeb.WebMessageInfo_Status]model.MessageStatus{
		waWeb.WebMessageInfo_ERROR:        model.StatusFailed,
		waWeb.WebMessageInfo_PENDING:      model.StatusPending,
		waWeb.WebMessageInfo_SERVER_ACK:   model.StatusSent,
		waWeb.WebMessageInfo_DELIVERY_ACK: model.StatusDelivered,
		waWeb.WebMessageInfo_READ:         model.StatusRead,
		waWeb.WebMessageInfo_PLAYED:       model.StatusPlayed,
		waWeb.WebMessageInfo_Status(99):   model.StatusSent,
	}
	for in, want := range cases {
		if got := statusFromWeb(in); got != want {
			t.Errorf("statusFromWeb(%v) = %v, want %v", in, got, want)
		}
	}
}

func TestReceiptStatus(t *testing.T) {
	cases := []struct {
		in   types.ReceiptType
		want model.MessageStatus
		ok   bool
	}{
		{types.ReceiptTypeDelivered, model.StatusDelivered, true},
		{types.ReceiptTypeRead, model.StatusRead, true},
		{types.ReceiptTypePlayed, model.StatusPlayed, true},
		{types.ReceiptTypeServerError, model.StatusFailed, true},
		{types.ReceiptTypeReadSelf, 0, false},
		{types.ReceiptTypeRetry, 0, false},
		{types.ReceiptTypeSender, 0, false},
	}
	for _, c := range cases {
		got, ok := receiptStatus(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("receiptStatus(%q) = %v,%v want %v,%v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestChatKindFor(t *testing.T) {
	cases := map[string]model.ChatKind{
		dm:                     model.ChatDirect,
		"1@lid":                model.ChatDirect,
		group:                  model.ChatGroup,
		"1@newsletter":         model.ChatNewsletter,
		"status@broadcast":     model.ChatBroadcast,
		"1234567890@broadcast": model.ChatBroadcast,
	}
	for in, want := range cases {
		if got := chatKindFor(jid(in)); got != want {
			t.Errorf("chatKindFor(%s) = %v, want %v", in, got, want)
		}
	}
}

func TestPreviewText(t *testing.T) {
	cases := []struct {
		m    model.Message
		want string
	}{
		{model.Message{Kind: model.KindText, Text: "  hi  "}, "hi"},
		{model.Message{Kind: model.KindImage}, "📷 Photo"},
		{model.Message{Kind: model.KindImage, Text: "cap"}, "📷 cap"},
		{model.Message{Kind: model.KindVideo}, "🎥 Video"},
		{model.Message{Kind: model.KindAudio}, "🎤 Audio"},
		{model.Message{Kind: model.KindDocument, FileName: "a.pdf"}, "📄 a.pdf"},
		{model.Message{Kind: model.KindDocument}, "📄 Document"},
		{model.Message{Kind: model.KindSticker}, "Sticker"},
		{model.Message{Kind: model.KindPoll, Text: "Q"}, "📊 Q"},
		{model.Message{Kind: model.KindLocation, Text: "📍 Cafe\nurl"}, "📍 Cafe"},
		{model.Message{Kind: model.KindContact, Text: "Bob\n+1"}, "👤 Bob"},
		{model.Message{Kind: model.KindDeleted}, "This message was deleted"},
		{model.Message{Kind: model.KindText, Deleted: true, Text: "x"}, "This message was deleted"},
		{model.Message{Kind: model.KindUnsupported}, "Message"},
		{model.Message{Kind: model.KindText}, "Message"},
		{model.Message{Kind: model.KindText, Text: strings.Repeat("é", 200)}, strings.Repeat("é", 120) + "…"},
	}
	for _, c := range cases {
		if got := previewText(c.m); got != c.want {
			t.Errorf("previewText(%+v) = %q, want %q", c.m, got, c.want)
		}
	}
}

func TestUnwrapMessage(t *testing.T) {
	inner := &waE2E.Message{Conversation: proto.String("x")}
	fp := func() *waE2E.FutureProofMessage { return &waE2E.FutureProofMessage{Message: inner} }
	for name, m := range map[string]*waE2E.Message{
		"view once":      {ViewOnceMessage: fp()},
		"view once v2":   {ViewOnceMessageV2: fp()},
		"view once v2x":  {ViewOnceMessageV2Extension: fp()},
		"device sent":    {DeviceSentMessage: &waE2E.DeviceSentMessage{Message: inner}},
		"edited wrapper": {EditedMessage: fp()},
		"nested":         {EphemeralMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{ViewOnceMessage: fp()}}},
	} {
		if got := unwrapMessage(m); got != inner {
			t.Errorf("%s: not unwrapped", name)
		}
	}
	if unwrapMessage(nil) != nil {
		t.Error("nil")
	}
	if pollFromMessage(&waE2E.Message{PollCreationMessageV2: &waE2E.PollCreationMessage{Name: proto.String("v2")}}).GetName() != "v2" {
		t.Error("poll v2")
	}
	if pollFromMessage(nil) != nil {
		t.Error("nil poll")
	}
}

func TestHistoryEdits(t *testing.T) {
	edit := &waE2E.Message{EditedMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(), Key: &waCommon.MessageKey{ID: proto.String("T")},
	}}}}
	if !isEditMessage(edit) || isEditMessage(&waE2E.Message{Conversation: proto.String("x")}) || isEditMessage(nil) {
		t.Fatal("isEditMessage")
	}
	// whatsmeow's history parser yields the edited content under the target ID.
	c := convert(info(dm, dm, false), &waE2E.Message{Conversation: proto.String("*new*")}, testCanon)
	e := asEdit(c)
	if e.op != opEdit || e.target != "M1" || e.msg.ID != "M1" || !e.msg.Edited || e.msg.Text != "new" || len(e.msg.Entities) != 1 {
		t.Fatalf("asEdit %+v", e)
	}
	if skip := asEdit(converted{op: opRevoke, target: "x"}); skip.op != opRevoke {
		t.Fatal("asEdit must leave other operations alone")
	}
	// An edit protocol message without the edited content is skipped.
	bare := &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
		Key: &waCommon.MessageKey{ID: proto.String("T")}}}
	if got := convert(info(dm, dm, false), bare, testCanon); got.op != opSkip {
		t.Fatalf("bare edit %+v", got)
	}
}

func TestConvertEmptySender(t *testing.T) {
	in := info(dm, dm, false)
	in.Sender = types.EmptyJID
	if got := convert(in, &waE2E.Message{Conversation: proto.String("x")}, nil); got.msg.SenderID != "" {
		t.Fatalf("sender %q", got.msg.SenderID)
	}
}
