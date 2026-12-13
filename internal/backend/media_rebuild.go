package backend

import (
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	mtypes "github.com/lugvitc/whats4linux/internal/types"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

// storedMediaMessage rebuilds the protobuf of a stored media message of
// kind from its media row: the server reference (URL, direct path, media
// key, hashes, length) so the file is not uploaded again, the metadata
// (size, duration, voice or video note, GIF, file name), the media key timestamp
// and the thumbnail, with
// caption (images, videos and documents) and ci (nil = none). A missing
// media row (nil) gives the bare message of its kind. ok is false for
// kinds that are not media.
func storedMediaMessage(kind model.MessageKind, media *store.Media, caption string, ci *waE2E.ContextInfo) (msg *waE2E.Message, ok bool) {
	md := store.Media{}
	if media != nil {
		md = *media
	}
	str := func(s string) *string {
		if s == "" {
			return nil
		}
		return proto.String(s)
	}
	u64 := func(v int64) *uint64 {
		if v <= 0 {
			return nil
		}
		return proto.Uint64(uint64(v))
	}
	u32 := func(v int) *uint32 {
		if v <= 0 {
			return nil
		}
		return proto.Uint32(uint32(v))
	}
	capt := str(caption)
	var keyTS *int64
	if md.MediaKeyTimestamp > 0 {
		keyTS = proto.Int64(md.MediaKeyTimestamp)
	}
	switch kindOfMedia(kind, md.Type) {
	case model.KindImage:
		return &waE2E.Message{ImageMessage: &waE2E.ImageMessage{
			URL: str(md.URL), DirectPath: str(md.DirectPath), Mimetype: str(md.Mimetype), MediaKey: md.MediaKey,
			FileSHA256: md.FileSHA256, FileEncSHA256: md.FileEncSHA256, FileLength: u64(md.FileLength), MediaKeyTimestamp: keyTS,
			Width: u32(md.Width), Height: u32(md.Height), JPEGThumbnail: md.Thumbnail, Caption: capt, ContextInfo: ci,
		}}, true
	case model.KindVideo:
		vid := &waE2E.VideoMessage{
			URL: str(md.URL), DirectPath: str(md.DirectPath), Mimetype: str(md.Mimetype), MediaKey: md.MediaKey,
			FileSHA256: md.FileSHA256, FileEncSHA256: md.FileEncSHA256, FileLength: u64(md.FileLength), MediaKeyTimestamp: keyTS,
			Width: u32(md.Width), Height: u32(md.Height), Seconds: u32(md.Seconds), GifPlayback: boolPtr(md.GifPlayback),
			JPEGThumbnail: md.Thumbnail, Caption: capt, ContextInfo: ci,
		}
		if md.PTV {
			return &waE2E.Message{PtvMessage: vid}, true // a video note stays one
		}
		return &waE2E.Message{VideoMessage: vid}, true
	case model.KindAudio:
		return &waE2E.Message{AudioMessage: &waE2E.AudioMessage{
			URL: str(md.URL), DirectPath: str(md.DirectPath), Mimetype: str(md.Mimetype), MediaKey: md.MediaKey,
			FileSHA256: md.FileSHA256, FileEncSHA256: md.FileEncSHA256, FileLength: u64(md.FileLength), MediaKeyTimestamp: keyTS,
			Seconds: u32(md.Seconds), PTT: boolPtr(md.PTT), ContextInfo: ci,
		}}, true
	case model.KindDocument:
		return &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{
			URL: str(md.URL), DirectPath: str(md.DirectPath), Mimetype: str(md.Mimetype), MediaKey: md.MediaKey,
			FileSHA256: md.FileSHA256, FileEncSHA256: md.FileEncSHA256, FileLength: u64(md.FileLength), MediaKeyTimestamp: keyTS,
			FileName: str(md.FileName), Title: str(md.FileName), JPEGThumbnail: md.Thumbnail, Caption: capt, ContextInfo: ci,
		}}, true
	case model.KindSticker:
		return &waE2E.Message{StickerMessage: &waE2E.StickerMessage{
			URL: str(md.URL), DirectPath: str(md.DirectPath), Mimetype: str(md.Mimetype), MediaKey: md.MediaKey,
			FileSHA256: md.FileSHA256, FileEncSHA256: md.FileEncSHA256, FileLength: u64(md.FileLength), MediaKeyTimestamp: keyTS,
			Width: u32(md.Width), Height: u32(md.Height), PngThumbnail: md.Thumbnail, ContextInfo: ci,
		}}, true
	}
	return nil, false
}

// kindOfMedia is the media kind to rebuild: the stored media type when
// known (a GIF stored as video stays a video), else the message kind.
func kindOfMedia(kind model.MessageKind, mediaType int) model.MessageKind {
	switch mtypes.MediaType(mediaType) {
	case mtypes.MediaTypeImage:
		return model.KindImage
	case mtypes.MediaTypeVideo:
		return model.KindVideo
	case mtypes.MediaTypeAudio:
		return model.KindAudio
	case mtypes.MediaTypeDocument:
		return model.KindDocument
	case mtypes.MediaTypeSticker:
		return model.KindSticker
	}
	return kind
}

// boolPtr is nil for false (the field stays unset), else a pointer to true.
func boolPtr(v bool) *bool {
	if !v {
		return nil
	}
	return proto.Bool(true)
}
