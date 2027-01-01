// GTK tests of the one width all bubbles of an announcement group have (see
// sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// annSceneBackend is the fake backend with the group M4GroupID as the
// announcement group of a community, showing msgs.
type annSceneBackend struct {
	*fake.Backend
	msgs []model.Message
}

func (b *annSceneBackend) ListChats(ctx context.Context) ([]model.Chat, error) {
	chats, err := b.Backend.ListChats(ctx)
	for i := range chats {
		if chats[i].ID == fake.M4GroupID {
			chats[i].IsDefaultSub, chats[i].ParentJID, chats[i].ParentName = true, fake.M5CommunityID, "Community"
		}
	}
	return chats, err
}

func (b *annSceneBackend) FetchMessages(ctx context.Context, id string, limit int, before *model.Cursor) ([]model.Message, error) {
	if id != fake.M4GroupID {
		return b.Backend.FetchMessages(ctx, id, limit, before)
	}
	if before != nil {
		return nil, nil
	}
	return append([]model.Message(nil), b.msgs...), nil
}

// newAnnScene has received and own messages: every other one is ours.
func newAnnScene(t *testing.T, msgs ...model.Message) *annSceneBackend {
	b := &annSceneBackend{Backend: sceneBackend(t, "m4")}
	at := time.Now().Add(-time.Hour)
	for i, m := range msgs {
		m.ID, m.ChatID, m.At, m.Status = fmt.Sprint(i), fake.M4GroupID, at.Add(time.Duration(i)*time.Second), model.StatusRead
		if m.FromMe = i%2 == 1; !m.FromMe {
			m.SenderID, m.SenderName = "919800040101@s.whatsapp.net", "Ann"
		}
		b.msgs = append(b.msgs, m)
	}
	return b
}

// stepAnnBubbles waits until the first n messages are shown with bubbles
// want px wide, border to border (0: as wide as the row leaves room), all
// in the middle of their rows.
func stepAnnBubbles(name string, n, want int) uiStep {
	last := ""
	return uiStep{name, func(u *ui) bool {
		report := ""
		for i := range n {
			w := u.chatView.bound["m_"+fmt.Sprint(i)]
			if w == nil || w.row.Width() == 0 {
				return false
			}
			r, ok := w.bubble.ComputeBounds(w.row)
			if !ok {
				return false
			}
			width := want
			if width == 0 {
				width = w.row.Width() - 2*bubbleMargin
			}
			middle := float64(r.X()+r.Width()/2) - float64(w.row.Width())/2
			if math.Abs(float64(r.Width())-float64(width)) > 0.5 || math.Abs(middle) > 0.5 {
				report += fmt.Sprintf("message %d: %.1f px wide, want %d; %.1f px beside the middle of %d\n",
					i, r.Width(), width, middle, w.row.Width())
			}
		}
		if report != last {
			last = report
			fmt.Print(report) // why, if it never gets right
		}
		return report == ""
	}}
}

var annTexts = []model.Message{
	{Text: "ok"},
	{Text: "k", Reactions: &model.ReactionSet{Items: []model.Reaction{ // a pill wider than the text
		{Emoji: "👍", SenderID: "1@s.whatsapp.net"}, {Emoji: "❤️", SenderID: "2@s.whatsapp.net"},
		{Emoji: "😂", SenderID: "3@s.whatsapp.net"}, {Emoji: "🎉", SenderID: "4@s.whatsapp.net"}}}},
	{Text: strings.Repeat("A long announcement that needs several lines. ", 12)}, {Text: strings.Repeat("And a long answer. ", 20)},
	{Text: "https://example.com/" + strings.Repeat("averyveryverylongpath", 12)},
	{Text: "مرحبا"},
}

// TestAnnouncementBubblesOneWidth: all bubbles of an announcement group are
// 480 px wide at every UI scale, or as wide as a narrower chat has room
// for, and received and own ones stand in the same place.
func TestAnnouncementBubblesOneWidth(t *testing.T) {
	for _, c := range []struct{ window, percent, want int }{
		{1920, 100, 480}, {1100, 100, 480}, {760, 100, 0}, {1100, 80, 384}, {1700, 150, 720}, {1400, 200, 0},
	} {
		t.Run(fmt.Sprintf("%d px at %d%%", c.window, c.percent), func(t *testing.T) {
			t.Setenv("W4L_TEST_WINDOW", fmt.Sprintf("%dx2600", c.window))
			runUISteps(t, newAnnScene(t, annTexts...), Options{}, steps(patient(stepLoaded, 3), stepUIScale(c.percent),
				stepOpenSlow(fake.M4GroupID), patient(stepAnnBubbles("bubbles", len(annTexts), c.want), 2))...)
		})
	}
}

// TestAnnouncementCardsOneWidth: whatever is in the bubble, it is as wide as
// the others, and pictures and players take all of it. A new UI scale
// reaches what is on screen.
func TestAnnouncementCardsOneWidth(t *testing.T) {
	photo := func(w, h int) *model.Media { return &model.Media{Width: w, Height: h, State: model.MediaRemote} }
	poll := &model.Poll{Question: "Which day?", Options: []string{"Sat", "Sun"}, SelectableCount: 1}
	msgs := []model.Message{
		{Kind: model.KindImage, Media: photo(1600, 400)}, {Kind: model.KindImage, Media: photo(1600, 400), Text: "Ours"},
		{Kind: model.KindVideo, Media: photo(1600, 400)},
		{Kind: model.KindSticker, Media: photo(512, 512), ReplyToID: "0", Quote: &model.Quote{MessageID: "0", Text: "A picture"}},
		{Kind: model.KindAudio, Media: &model.Media{Voice: true, Duration: 7 * time.Second, State: model.MediaRemote}},
		{Kind: model.KindDocument, Media: &model.Media{FileName: "a.pdf", State: model.MediaRemote}},
		{Kind: model.KindPoll, Text: "Which day?", Poll: poll}, {Kind: model.KindPoll, Text: "Which day?", Poll: poll},
	}
	filled := func(name string, want int) uiStep {
		return uiStep{name, func(u *ui) bool {
			for _, i := range []int{0, 1, 2, 4, 5} {
				w := u.chatView.bound["m_"+fmt.Sprint(i)]
				if w == nil {
					return false
				}
				inner := w.parts.box(SlotContent)
				if i != 4 && inner.Width() != want || shownPart(w).Width() != inner.Width() {
					return false
				}
			}
			return true
		}}
	}
	t.Setenv("W4L_TEST_WINDOW", "1700x2400")
	runUISteps(t, newAnnScene(t, msgs...), Options{}, steps(patient(stepLoaded, 3), stepUIScale(100),
		stepOpenSlow(fake.M4GroupID), stepAnnBubbles("cards", len(msgs), 480), filled("pictures", 474),
		stepUIScale(150), stepAnnBubbles("cards at 150%", 1, 720),
		stepUIScale(100), stepAnnBubbles("cards at 100% again", len(msgs), 480), filled("pictures again", 474))...)
}

// TestAnnouncementPicturesFollowWidth: a picture and an album shown again
// under another UI scale, or in an ordinary chat, take the new width.
func TestAnnouncementPicturesFollowWidth(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	registerImagePart()
	pics := make([]model.Message, 3)
	for i := range pics {
		pics[i] = model.Message{ID: fmt.Sprint(i), Kind: model.KindImage, SenderID: "a@s.whatsapp.net", SenderName: "Ann",
			Media: &model.Media{Width: 1600, Height: 1200, State: model.MediaRemote}}
	}
	album := msgRow(pics[0])
	album.Album = pics
	for name, row := range map[string]view.Row{"picture": msgRow(pics[0]), "album": album} {
		chat := annChat
		w := annRow(chat)
		w.chat = func() model.Chat { return chat }
		for _, c := range []struct {
			chat          model.Chat
			percent, want int
		}{{annChat, 100, 474}, {annChat, 150, 711}, {annChat, 100, 474}, {groupChat, 100, view.MediaMaxW}, {annChat, 100, 474}} {
			chat = c.chat
			setTestUIScale(c.percent)
			w.bind(row, true)
			if got := designWidth(shownPart(w)); got != c.want {
				t.Fatalf("%s in %s at %d%%: made for %d px, want %d", name, chat.Name, c.percent, got, c.want)
			}
		}
	}
}

// TestAnnouncementStickers: a sticker has no bubble around it, so the sender,
// the sticker and the time stay together instead of at the ends of 480 px. It
// has the size it has in every chat.
func TestAnnouncementStickers(t *testing.T) {
	sticker := model.Message{Kind: model.KindSticker, Media: &model.Media{Width: 512, Height: 512, State: model.MediaRemote}}
	stickers := func(percent int) []uiStep {
		return steps(stepUIScale(percent), patient(stepAnnBubbles(fmt.Sprintf("stickers at %d%%", percent), 2, view.StickerSize+scaleSize(2*bubblePadX, percent)), 2),
			uiStep{"whole stickers", func(u *ui) bool {
				for _, id := range []string{"m_0", "m_1"} {
					if got := shownPart(u.chatView.bound[id]).Width(); got < view.StickerSize || got > view.StickerSize+1 {
						failf("sticker %s is %d px wide at %d%%, want %d", id, got, percent, view.StickerSize)
					}
				}
				return true
			}})
	}
	t.Setenv("W4L_TEST_WINDOW", "1100x900")
	runUISteps(t, newAnnScene(t, sticker, sticker), Options{}, steps(patient(stepLoaded, 3), stepUIScale(100),
		stepOpenSlow(fake.M4GroupID), stickers(100), stickers(150), stickers(80))...)
}

// shownPart is the widget of the content part w shows.
func shownPart(w *timelineRow) *gtk.Widget {
	part := gtk.BaseWidget(w.parts.box(SlotContent).FirstChild())
	for !part.Visible() {
		part = gtk.BaseWidget(part.NextSibling())
	}
	return part
}

// TestAnnouncementWidthRecycled: a row that showed an announcement is an
// ordinary one again in the next chat, and the other way round.
func TestAnnouncementWidthRecycled(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	registerStickerPart()
	w := annRow(annChat)
	m := msgRow(model.Message{ID: "1", Kind: model.KindText, Text: "x", SenderID: "a@s.whatsapp.net", SenderName: "Ann"})
	sticker := msgRow(model.Message{ID: "2", Kind: model.KindSticker, SenderID: "a@s.whatsapp.net", SenderName: "Ann", Media: &model.Media{Width: 512, Height: 512}})
	for range 2 {
		for _, c := range []struct {
			chat model.Chat
			row  view.Row
			want int
		}{{annChat, m, announcementWidth + 2*bubbleMargin}, {annChat, sticker, view.StickerSize + 2*bubblePadX + 2*bubbleMargin},
			{groupChat, m, 0}, {annChat, m, announcementWidth + 2*bubbleMargin}, {model.Chat{ID: "a@s.whatsapp.net"}, m, 0}} {
			w.chat = func() model.Chat { return c.chat }
			w.bind(c.row, c.chat.Kind == model.ChatGroup)
			if got := designWidth(w.row); got != c.want {
				t.Fatalf("%s: the row is made for %d px, want %d", c.chat.ID, got, c.want)
			}
		}
	}
}
