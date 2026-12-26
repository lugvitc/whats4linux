package model

import "context"

// UploadObserver belongs to one SendMedia call or one item of an album.
// Callbacks run off the UI thread. BeginSend atomically hands off
// cancellation to message delivery. Fail reports an item that SendAlbum
// goes on without; SendMedia's own error says the same.
type UploadObserver interface {
	Progress(percent int)
	BeginSend(messageID string) bool
	Fail(err error)
}

type uploadObserverKey struct{}

func WithUpload(ctx context.Context, observer UploadObserver) context.Context {
	return context.WithValue(ctx, uploadObserverKey{}, observer)
}

func UploadFrom(ctx context.Context) UploadObserver {
	o, _ := ctx.Value(uploadObserverKey{}).(UploadObserver)
	return o
}

// AlbumSender stages the items before announcing the final image/video
// counts. Results correspond one-to-one to input positions.
type AlbumSender interface {
	SendAlbum(ctx context.Context, chatID string, items []AlbumItem, opts SendOptions) []AlbumResult
}

type AlbumItem struct {
	Attachment Attachment
	Context    context.Context // individual cancellation and upload observer
}

type AlbumResult struct {
	Message Message
	Err     error
}

func (a Attachment) AlbumEligible() bool {
	return a.Kind == KindImage || (a.Kind == KindVideo && !a.GIF)
}
