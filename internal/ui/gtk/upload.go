package gtkui

import (
	"context"
	"fmt"
	"slices"
	"sync/atomic"

	"github.com/lugvitc/whats4linux/internal/model"
)

// kindUpload exists only in the displayed timeline. A local row cannot
// accidentally be forwarded, saved to history or used as a paging cursor.
const kindUpload model.MessageKind = -1

var uploadSequence atomic.Uint64

type uploadJob struct {
	k        *chatController
	ctl      *attachCtl
	item     stagedItem
	opts     model.SendOptions
	msg      model.Message
	remoteID string
	batch    string // first local ID of a consecutive photo/video selection
	attempt  *uploadAttempt
	progress int
	preview  decodedImage
	bound    map[*uploadPart]bool
}

// One attempt may either be cancelled or start delivery. Never both.
// Only the observer methods and the atomic handoff run off the UI thread.
type uploadAttempt struct {
	job     *uploadJob
	cancel  context.CancelFunc
	claimed atomic.Bool
}

func (a *uploadAttempt) post(f func(*uploadJob)) {
	j := a.job
	j.ctl.deps.post(func() {
		if j.attempt == a {
			f(j)
			j.refresh()
		}
	})
}

func (a *uploadAttempt) Progress(percent int) {
	a.post(func(j *uploadJob) { j.progress = max(j.progress, min(percent, 99)) })
}
func (a *uploadAttempt) Preview(data []byte) {
	img, err := decodeBytes(data, 320, 320, fitContain, defaultLimits)
	if err == nil {
		a.post(func(j *uploadJob) { j.preview = img })
	}
}
func (a *uploadAttempt) BeginSend(id string) bool {
	if !a.claimed.CompareAndSwap(false, true) {
		return false
	}
	a.post(func(j *uploadJob) {
		j.remoteID = id
		if j.k.chatID() == j.msg.ChatID && j.k.has(id) {
			j.k.publish(updInPlace)
		}
	})
	return true
}

func (k *chatController) withUploads() []model.Message {
	msgs := k.msgs
	if k.hasNewer || len(k.uploads) == 0 {
		return msgs
	}
	for _, j := range k.uploads {
		if j.msg.ChatID != k.chatID() || (j.remoteID != "" && k.has(j.remoteID)) {
			continue
		}
		if len(msgs) == len(k.msgs) {
			msgs = slices.Clip(msgs)
		}
		msgs = append(msgs, j.msg)
	}
	return msgs
}

func (k *chatController) queueUploads(ctl *attachCtl, files []batchFile, opts model.SendOptions) {
	chat := k.chatID()
	if k.hasNewer {
		k.returnToLatest()
	}
	var batch string
	for _, f := range files {
		it := f.item
		if !captionless(it.Att.Kind) {
			it.Att.Caption = f.caption
		}
		m := model.Message{ID: fmt.Sprintf("upload-%d", uploadSequence.Add(1)), ChatID: chat, Kind: kindUpload,
			FromMe: true, Status: model.StatusPending, At: k.now(), FileName: it.Name, Text: it.Att.Caption, ReplyToID: opts.QuotedID, ReplySelection: opts.QuoteSelection}
		if rb := replyBarOf(ctl.h); rb != nil && opts.QuotedID != "" && rb.quote.MessageID == opts.QuotedID {
			q := rb.quote
			m.Quote = &q
		}
		if it.Animated || !it.Att.AlbumEligible() {
			batch = ""
		} else if batch == "" {
			batch = m.ID
		}
		k.uploads = append(k.uploads, &uploadJob{batch: batch, k: k, ctl: ctl, item: it, msg: m, opts: opts, bound: make(map[*uploadPart]bool)})
	}
	k.publish(updSent)
	k.nextUpload(chat)
}

// Serialize each chat's files so the recipient sees the selection order.
// Failed items are retried individually without replaying earlier files.
func (k *chatController) nextUpload(chat string) {
	var jobs []*uploadJob
	for _, j := range k.uploads {
		if j.msg.ChatID != chat || j.msg.Status == model.StatusFailed {
			continue
		}
		if j.attempt != nil {
			return
		}
		if len(jobs) == 0 || (j.batch != "" && j.batch == jobs[0].batch) {
			jobs = append(jobs, j)
		}
	}
	if len(jobs) == 0 {
		return
	}
	first := jobs[0]
	svc := first.ctl.service()
	album, ok := svc.(model.AlbumSender)
	if !ok {
		jobs = jobs[:1]
	}
	base := first.ctl.deps.ctx()
	attempts := make([]*uploadAttempt, len(jobs))
	items := make([]model.AlbumItem, len(jobs))
	for i, j := range jobs {
		ctx, cancel := context.WithCancel(base)
		a := &uploadAttempt{job: j, cancel: cancel}
		j.attempt = a
		attempts[i] = a
		items[i] = model.AlbumItem{Attachment: j.item.Att, Context: model.WithUpload(ctx, a)}
	}
	item, opts := first.item, first.opts
	first.ctl.deps.run(func() {
		var results []model.AlbumResult
		if len(items) > 1 {
			results = album.SendAlbum(base, chat, items, opts)
		} else if svc != nil {
			m, err := first.ctl.sendMedia(items[0].Context, svc, chat, item, opts)
			results = []model.AlbumResult{{Message: m, Err: err}}
		}
		for _, a := range attempts {
			a.cancel()
		}
		first.ctl.deps.post(func() {
			var failure error
			for i, j := range jobs {
				if j.attempt != attempts[i] {
					j.ctl.drop(tempOf(j.item))
					continue
				}
				j.attempt = nil
				r := model.AlbumResult{Err: model.ErrOffline}
				if i < len(results) {
					r = results[i]
				}
				if r.Err != nil && r.Message.ID == "" {
					j.msg.Status = model.StatusFailed
					j.remoteID, j.batch = "", ""
					j.preview = decodedImage{}
					j.refresh()
					failure = r.Err
				} else {
					j.remove()
					j.ctl.drop(tempOf(j.item))
				}
			}
			if failure != nil {
				first.ctl.deps.toast(sendMediaErrorText(failure))
			}
			first.changed()
			k.nextUpload(chat)
		})
	})
}

func (j *uploadJob) changed() {
	if j.k.chatID() == j.msg.ChatID {
		j.k.publish(updInPlace)
	}
}
func (j *uploadJob) refresh() {
	for part := range j.bound {
		part.render()
	}
}
func (j *uploadJob) remove() {
	k := j.k
	if i := slices.Index(k.uploads, j); i >= 0 {
		k.uploads = slices.Delete(k.uploads, i, i+1)
	}
	j.preview = decodedImage{}
}
func (j *uploadJob) stop() {
	if !slices.Contains(j.k.uploads, j) {
		return
	}
	if a := j.attempt; a != nil {
		if !a.claimed.CompareAndSwap(false, true) {
			return
		}
		j.attempt = nil
		a.cancel()
	} else {
		j.ctl.drop(tempOf(j.item))
	}
	j.remove()
	j.changed()
	j.k.nextUpload(j.msg.ChatID)
}
func (j *uploadJob) retry() {
	if j.msg.Status != model.StatusFailed || !slices.Contains(j.k.uploads, j) {
		return
	}
	j.msg.Status = model.StatusPending
	j.progress = 0
	j.refresh()
	j.changed()
	j.k.nextUpload(j.msg.ChatID)
}
func (k *chatController) clearUploads() {
	for _, j := range k.uploads {
		if a := j.attempt; a != nil {
			j.attempt = nil
			a.claimed.Store(true)
			a.cancel()
		} else {
			j.ctl.drop(tempOf(j.item))
		}
		j.preview = decodedImage{}
	}
	k.uploads = nil
}
