package gtkui

import (
	"context"
	"errors"
	"io/fs"
	"log"
	"os"
	"time"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/misc"
	"github.com/lugvitc/whats4linux/internal/model"
)

// Animated GIFs: WhatsApp animates a GIF only as an MP4 with the GIF
// playback flag. The staged item stays the picked GIF (its first frame is
// the preview, and as a document it goes unchanged); the video exists only
// while it is being sent, so the upload bubble shows the wait and its
// cancel button stops the conversion.

const mimeGIF = "image/gif"

// gifConvertTimeout bounds one conversion (a hundred megabytes take
// seconds), so a stuck FFmpeg cannot block the chat's later files.
const gifConvertTimeout = time.Minute

// animatedGIF reports whether path is a GIF of several frames. Off the
// main thread.
func animatedGIF(path string) bool {
	f, err := attachOpen(path)
	if err != nil {
		return false
	}
	defer f.Close()
	return misc.AnimatedGIF(f)
}

// sendMedia sends it through svc, an animated GIF as a video. When that
// cannot be made (no FFmpeg, or one without an H.264 encoder) the GIF goes
// as a still picture and a toast says so. Off the main thread.
func (c *attachCtl) sendMedia(ctx context.Context, svc model.MediaService, chatID string, it stagedItem, opts model.SendOptions) (model.Message, error) {
	att := it.Att
	// The bubble plays the video as soon as there is one.
	show := func(f func(j *uploadJob)) {
		if a, ok := model.UploadFrom(ctx).(*uploadAttempt); ok {
			a.post(f)
		}
	}
	if it.Animated && att.Kind == model.KindImage {
		video, err := gifVideo(ctx, att.Path)
		switch {
		case err == nil:
			defer removeTemp(video) // the backend keeps its own copy
			att.Kind, att.GIF, att.Path, att.Mime = model.KindVideo, true, video, "video/mp4"
			show(func(j *uploadJob) { j.update(func(md *model.Media) { md.LocalPath = video }) })
		case ctx.Err() != nil:
			return model.Message{}, ctx.Err()
		default:
			var pe *fs.PathError
			if errors.As(err, &pe) {
				err = pe.Err // no file names in the log
			}
			log.Printf("attach: animated GIF: %v", err)
			c.deps.post(func() { c.deps.toast(i18n.T("The GIF can't be animated. It is sent as a picture.")) })
			show(func(j *uploadJob) {
				still := j.item
				still.Animated = false
				j.showAs(still)
				j.changed()
			})
		}
	}
	return svc.SendMedia(ctx, chatID, att, opts)
}

// gifVideo converts the GIF at path to an MP4 in the outbox, which the
// caller deletes.
func gifVideo(ctx context.Context, path string) (string, error) {
	src, err := attachOpen(path)
	if err != nil {
		return "", err
	}
	defer src.Close()
	dst, err := writeOutbox(nil, ".mp4")
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, gifConvertTimeout)
	defer cancel()
	err = misc.GIFToMP4(ctx, src, dst)
	if err == nil {
		// The picked GIF was within the limit, the video may not be.
		var st os.FileInfo
		if st, err = os.Stat(dst); err == nil && st.Size() > maxAttachBytes {
			err = errAttachTooBig
		}
	}
	if err != nil {
		os.Remove(dst)
		return "", err
	}
	return dst, nil
}
