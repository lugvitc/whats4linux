// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// A group mention reads the same wherever a message's text shows, not only
// in its bubble: the raw "@g.us" ending shows nowhere.
func TestGroupMentionPlaces(t *testing.T) {
	m := model.Message{Kind: model.KindImage, Text: "ask @123@g.us https://a.example", At: time.Unix(1700000000, 0), SenderName: "Asha", Media: &model.Media{}}
	const want = "ask @123 https://a.example"
	if got := galleryTileTooltip(m, 0); got != want {
		t.Errorf("gallery tile %q, want %q", got, want)
	}
	if got := galleryLinkBody(m, "https://a.example"); got != want {
		t.Errorf("link row %q, want %q", got, want)
	}
	if got := starredSnippetText(m); got != want {
		t.Errorf("starred message %q, want %q", got, want)
	}
	var b strings.Builder
	if err := writeChatLine(&b, model.Chat{Kind: model.ChatGroup}, m); err != nil || !strings.HasSuffix(b.String(), want+"\n") {
		t.Errorf("exported %q (%v), want it to end in %q", b.String(), err, want)
	}
}

func TestLightboxCaptionMentions(t *testing.T) {
	testUI(t)
	registerLightboxForTest(t)
	fb := lbFake(t)
	h := mediaContext(fb).host()
	msg := m4Message(t, fb, fake.M4ChatID, fake.M4MsgImage)
	msg.Text = "ask @123@g.us"
	lb := testLightbox(t, h, fake.M4ChatID, msg)
	if got := lb.caption.Text(); got != "ask @123" || !lb.caption.Visible() {
		t.Fatalf("caption %q visible %v", got, lb.caption.Visible())
	}
}

func TestTopicGroupMention(t *testing.T) {
	setupChatInfo(t)
	runUISteps(t, newM5(t), Options{}, steps(
		patient(stepLoaded, 3),
		stepInfo(fake.M5GroupID),
		uiStep{"group mention", func(u *ui) bool {
			if s := showTopic(u, "Sister group: @123@g.us *now*"); s.topic.Text() != "Sister group: @123 now" {
				failf("text %q", s.topic.Text())
			}
			return true
		}},
	)...)
}

// An old group's ID starts with its creator's number. A restored draft must
// not show the group as that member.
func TestDraftGroupTokenIsNoMember(t *testing.T) {
	runUISteps(t, m4Fake(t, 20*time.Millisecond), Options{SelectChat: fake.GroupChatID}, steps(
		patient(stepLoaded, 3),
		patient(uiStep{"members loaded", func(u *ui) bool { return u.chatView.input.members.loaded }}, 3),
		uiStep{"restore the draft", func(u *ui) bool {
			k := u.chatView.input
			const draft = "@919800100101 and @919800100101-1500000000@g.us"
			k.setText(draft)
			if got := k.displayText(); got != "@Meera Aunty and @919800100101-1500000000@g.us" {
				failf("draft shows %q", got)
			}
			if k.text() != draft {
				failf("draft sends %q", k.text())
			}
			return true
		}},
	)...)
}
