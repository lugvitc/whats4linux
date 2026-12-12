package model

import "context"

// Attachment is a local file to send as a media message.
type Attachment struct {
	Kind     MessageKind // KindImage, KindVideo, KindAudio, KindDocument, KindSticker
	Path     string      // local file to upload
	Mime     string      // "" = detect from content
	FileName string      // documents; "" = base name of Path
	Caption  string      // WhatsApp markup; ignored for audio and stickers
	Voice    bool        // KindAudio: send as a voice note
	GIF      bool        // KindVideo: play as GIF
}

// MediaService downloads, saves and sends message media. All methods
// perform disk and/or network I/O; never call on the GTK main thread.
// Unknown chats or messages, or messages without media, return ErrNotFound.
type MediaService interface {
	// FetchMedia downloads (or returns the cached) file; progress arrives as
	// EventMediaProgress. The returned Media has State MediaReady or an error
	// (ErrExpired when the server no longer has it). Cancel via ctx.
	FetchMedia(ctx context.Context, chatID, messageID string) (Media, error)
	// MediaThumbnail returns the cached thumbnail path, creating it from the
	// embedded preview if needed; "" when the message has none.
	MediaThumbnail(ctx context.Context, chatID, messageID string) (string, error)
	// SaveMediaAs copies the downloaded file to destPath (downloading first).
	SaveMediaAs(ctx context.Context, chatID, messageID, destPath string) error
	// MediaFileName suggests a file name for "Save as" (sanitised, with extension).
	MediaFileName(ctx context.Context, chatID, messageID string) (string, error)
	// SendMedia uploads and sends; EventNewMessage echoes the pending message.
	SendMedia(ctx context.Context, chatID string, att Attachment, opts SendOptions) (Message, error)
}
