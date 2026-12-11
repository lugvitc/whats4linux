package store

import (
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
	"testing"
)

func TestUnwrapCommunityAnnouncementMessage(t *testing.T) {
	inner := &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: proto.String("Notice")}}
	wrapped := &waE2E.Message{GroupMentionedMessage: &waE2E.FutureProofMessage{Message: inner}}
	if got := UnwrapMessage(wrapped); got.GetImageMessage().GetCaption() != "Notice" {
		t.Fatalf("announcement payload was not unwrapped: %v", got)
	}
}
