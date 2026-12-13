package backend

import (
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	mtypes "github.com/lugvitc/whats4linux/internal/types"
	"go.mau.fi/whatsmeow/proto/waE2E"
)

func TestStoredMediaMessage(t *testing.T) {
	ci := &waE2E.ContextInfo{IsForwarded: boolPtr(true)}
	md := func(typ mtypes.MediaType) *store.Media {
		return &store.Media{Type: int(typ), URL: "https://mmg/u", DirectPath: "/v/p", Mimetype: "m/t", MediaKey: []byte("k"),
			FileSHA256: []byte("s"), FileEncSHA256: []byte("e"), Width: 10, Height: 20, FileName: "f.pdf", GifPlayback: true,
			Thumbnail: []byte("th"), FileLength: 99, Seconds: 7, PTT: true, MediaKeyTimestamp: 1700000000}
	}
	for _, k := range []model.MessageKind{model.KindImage, model.KindVideo, model.KindAudio, model.KindDocument, model.KindSticker} {
		typ := map[model.MessageKind]mtypes.MediaType{model.KindImage: mtypes.MediaTypeImage, model.KindVideo: mtypes.MediaTypeVideo,
			model.KindAudio: mtypes.MediaTypeAudio, model.KindDocument: mtypes.MediaTypeDocument, model.KindSticker: mtypes.MediaTypeSticker}[k]
		msg, _ := storedMediaMessage(k, md(typ), "", nil)
		if ts := mediaKeyTimestampOf(msg); ts != 1700000000 {
			t.Errorf("kind %d: media key timestamp %d", k, ts)
		}
	}
	img, ok := storedMediaMessage(model.KindImage, md(mtypes.MediaTypeImage), "cap", ci)
	if i := img.GetImageMessage(); !ok || i.GetCaption() != "cap" || string(i.GetMediaKey()) != "k" || i.GetURL() != "https://mmg/u" ||
		i.GetDirectPath() != "/v/p" || i.GetHeight() != 20 || i.GetFileLength() != 99 || !i.GetContextInfo().GetIsForwarded() ||
		string(i.GetFileEncSHA256()) != "e" || string(i.GetJPEGThumbnail()) != "th" {
		t.Fatalf("image %v", img)
	}
	vid, _ := storedMediaMessage(model.KindVideo, md(mtypes.MediaTypeVideo), "", nil)
	if v := vid.GetVideoMessage(); v == nil || v.Caption != nil || v.GetSeconds() != 7 || !v.GetGifPlayback() || v.ContextInfo != nil {
		t.Fatalf("video %v", vid)
	}
	aud, _ := storedMediaMessage(model.KindAudio, md(mtypes.MediaTypeAudio), "ignored", nil)
	if a := aud.GetAudioMessage(); a == nil || !a.GetPTT() || a.GetSeconds() != 7 || string(a.GetMediaKey()) != "k" {
		t.Fatalf("audio %v", aud)
	}
	doc, _ := storedMediaMessage(model.KindDocument, md(mtypes.MediaTypeDocument), "c", nil)
	if d := doc.GetDocumentMessage(); d == nil || d.GetFileName() != "f.pdf" || d.GetTitle() != "f.pdf" || d.GetCaption() != "c" {
		t.Fatalf("document %v", doc)
	}
	st, _ := storedMediaMessage(model.KindSticker, md(mtypes.MediaTypeSticker), "", nil)
	if s := st.GetStickerMessage(); s == nil || string(s.GetPngThumbnail()) != "th" || s.GetWidth() != 10 {
		t.Fatalf("sticker %v", st)
	}
	// The stored media type wins over the message kind (a GIF is a video).
	gif, _ := storedMediaMessage(model.KindImage, md(mtypes.MediaTypeVideo), "", nil)
	if gif.GetVideoMessage() == nil {
		t.Fatalf("gif %v", gif)
	}
	// No media row: the bare message of the kind, unset fields nil.
	bare, ok := storedMediaMessage(model.KindDocument, nil, "", nil)
	if d := bare.GetDocumentMessage(); !ok || d == nil || d.URL != nil || d.FileLength != nil || d.Caption != nil {
		t.Fatalf("bare %v", bare)
	}
	zero := &store.Media{Type: int(mtypes.MediaTypeAudio)}
	if a, _ := storedMediaMessage(model.KindAudio, zero, "", nil); a.GetAudioMessage().PTT != nil || a.GetAudioMessage().Seconds != nil ||
		a.GetAudioMessage().MediaKeyTimestamp != nil {
		t.Fatalf("zero audio %v", a)
	}
	for _, k := range []model.MessageKind{model.KindText, model.KindPoll, model.KindContact, model.KindLocation} {
		if msg, ok := storedMediaMessage(k, nil, "x", nil); ok || msg != nil {
			t.Fatalf("kind %d rebuilt as media", k)
		}
	}
}

// mediaKeyTimestampOf is the media key timestamp of msg's media.
func mediaKeyTimestampOf(msg *waE2E.Message) int64 {
	switch {
	case msg.GetImageMessage() != nil:
		return msg.GetImageMessage().GetMediaKeyTimestamp()
	case msg.GetVideoMessage() != nil:
		return msg.GetVideoMessage().GetMediaKeyTimestamp()
	case msg.GetAudioMessage() != nil:
		return msg.GetAudioMessage().GetMediaKeyTimestamp()
	case msg.GetDocumentMessage() != nil:
		return msg.GetDocumentMessage().GetMediaKeyTimestamp()
	}
	return msg.GetStickerMessage().GetMediaKeyTimestamp()
}
