package gtkui

import (
	"context"
	"log"
	"sync/atomic"

	"github.com/lugvitc/whats4linux/internal/misc"
	"github.com/lugvitc/whats4linux/internal/model"
)

// describe notes what it looks like as a message. Off the main thread.
func (it *stagedItem) describe(ctx context.Context, svc model.MediaService) {
	d, ok := svc.(model.AttachmentDescriber)
	if !ok {
		return
	}
	if md, err := d.DescribeAttachment(ctx, it.Att); err == nil {
		it.Media = md // a refused file shows by its name and size
	}
	if it.Att.Kind == model.KindVideo {
		it.Still = &videoStill{}
	}
}

// look is the kind and the media of the message the item is sent as.
func (it stagedItem) look() (model.MessageKind, model.Media) {
	md, kind := it.Media, it.Att.Kind // the kind may have changed since describe
	if md.State != model.MediaReady {
		md = model.Media{Mime: it.Att.Mime, Size: it.Size, GIF: it.Att.GIF, Voice: it.Att.Voice, LocalPath: it.Att.Path, State: model.MediaReady}
	}
	switch {
	case kind == model.KindDocument:
		if md.FileName == "" {
			md.FileName = it.Att.FileName
		}
		if md.FileName == "" {
			md.FileName = it.Name
		}
	case kind == model.KindImage && it.Animated:
		// The video is made while the message shows: until then the GIF is
		// its picture.
		kind, md.GIF, md.Mime = model.KindVideo, true, "video/mp4"
		md.Width, md.Height = misc.GIFVideoSize(md.Width, md.Height)
		md.ThumbPath, md.LocalPath = md.LocalPath, ""
	case it.Still != nil:
		md.ThumbPath = it.Still.path
	}
	return kind, md
}

// videoStill is the still picture of a staged video. Making one takes a
// moment, so it is made while the user looks at the attachment editor.
type videoStill struct {
	dropped atomic.Bool
	path    string // of the picture, in the outbox; "" = none (yet)
	ready   func() // called when path is known
}

// makeStills makes the still pictures of the staged videos, one after another.
// Off the main thread.
func (c *attachCtl) makeStills(ctx context.Context, svc model.MediaService, items []stagedItem) {
	d, ok := svc.(model.AttachmentDescriber)
	if !ok {
		return
	}
	for _, it := range items {
		p := it.Still
		if p == nil || p.dropped.Load() || ctx.Err() != nil {
			continue
		}
		data, err := d.AttachmentPreview(ctx, it.Att)
		path := ""
		if err == nil && len(data) > 0 {
			path, err = writeOutbox(data, ".jpg")
		}
		if err != nil && ctx.Err() == nil {
			log.Print("attach: no picture of a video") // the error names the file
		}
		c.deps.post(func() {
			if p.dropped.Load() {
				c.drop(path)
				return
			}
			p.path = path
			if p.ready != nil {
				p.ready()
			}
		})
	}
}

// dropItem deletes the temp files of an item that is no longer needed.
func (c *attachCtl) dropItem(it stagedItem) {
	c.drop(tempOf(it))
	if p := it.Still; p != nil {
		p.dropped.Store(true)
		c.drop(p.path)
		p.path, p.ready = "", nil
	}
}
