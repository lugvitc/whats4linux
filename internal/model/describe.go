package model

import "context"

// AttachmentDescriber tells what a file looks like as a message before it
// is sent, so that the bubble of a file on its way is the bubble of the
// sent message. Both methods read the disk only (never call them on the
// GTK main thread) and refuse what SendMedia would refuse (ErrInvalid).
type AttachmentDescriber interface {
	// DescribeAttachment returns the Media of the message SendMedia makes
	// of att, Ready with att.Path as its file.
	DescribeAttachment(ctx context.Context, att Attachment) (Media, error)
	// AttachmentPreview returns the JPEG preview of a photo or video; nil
	// when there is none.
	AttachmentPreview(ctx context.Context, att Attachment) ([]byte, error)
}
