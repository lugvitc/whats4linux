package gtkui

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Files on their way to the server. Each shows as the message it becomes:
// the row has the final kind, media, caption and album from the start, and
// the sent message takes over that row. All that comes and goes is the
// progress ring of a slow upload (mediaOverlay.follow).

// uploadTag makes the IDs of these rows unknown to anybody else: senders
// choose the IDs of their messages.
var uploadTag = rand.Text()[:8]

var uploadSequence atomic.Uint64

// uploadRingDelay: most uploads are over by then, and a ring would only
// flash.
const uploadRingDelay = 500 * time.Millisecond

type uploadJob struct {
	k        *chatController
	ctl      *attachCtl
	item     stagedItem
	opts     model.SendOptions
	msg      model.Message // shown until the sent message takes over
	remoteID string
	batch    string // first local ID of a consecutive photo/video selection
	attempt  *uploadAttempt
	progress int
	slow     bool // uploadRingDelay is over
	adopted  bool // the sent message shows our pictures
	bound    map[*mediaOverlay]bool
}

// sentUpload is the row a sent file was uploaded in.
type sentUpload struct {
	id    string // the row's local ID
	batch string // "" = sent alone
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

func (a *uploadAttempt) BeginSend(id string) bool {
	if !a.claimed.CompareAndSwap(false, true) {
		return false
	}
	a.post(func(j *uploadJob) {
		j.sentAs(id)
		if j.k.chatID() == j.msg.ChatID && j.k.has(id) {
			j.k.publish(updInPlace)
		}
	})
	return true
}

// upload is the file on its way shown as message id, nil for any other
// message.
func (k *chatController) upload(id string) *uploadJob {
	if i := slices.IndexFunc(k.uploads, func(j *uploadJob) bool { return j.msg.ID == id }); i >= 0 {
		return k.uploads[i]
	}
	return nil
}

// uploadOf is upload for the chat view of h.
func uploadOf(h *Host, id string) *uploadJob {
	if h == nil || h.chat == nil || h.chat.ctl == nil {
		return nil
	}
	return h.chat.ctl.upload(id)
}

// stableID is the ID of message id's row: the local one of a file sent in
// this session. What belongs to the bubble rather than the message (its
// playback) is kept by it.
func (k *chatController) stableID(id string) string {
	if s, ok := k.sentUploads[id]; ok {
		return s.id
	}
	return id
}

func stableID(h *Host, id string) string {
	if h == nil || h.chat == nil || h.chat.ctl == nil {
		return id
	}
	return h.chat.ctl.stableID(id)
}

// rowKey is the timeline key of message id.
func (k *chatController) rowKey(id string) string { return "m_" + k.stableID(id) }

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

// timelineRows are the rows of the messages and the files on their way. A
// sent file keeps the row and the album its upload was shown in.
func (k *chatController) timelineRows() []view.Row {
	k.handOver()
	rows := view.BuildRows(k.withUploads(), k.now())
	for i := range rows {
		r := &rows[i]
		if r.Msg == nil || !r.Msg.FromMe {
			continue
		}
		if s, ok := k.sentUploads[r.Msg.ID]; ok {
			r.Key, r.AlbumID = k.rowKey(r.Msg.ID), cmp.Or(s.batch, r.AlbumID)
		} else if j := k.upload(r.Msg.ID); j != nil {
			r.AlbumID = j.batch
		}
	}
	return view.AlbumRows(rows)
}

// handOver lets the messages that replace an upload show its pictures at
// once: they are the same ones in other files.
func (k *chatController) handOver() {
	for _, j := range k.uploads {
		if j.adopted || j.remoteID == "" || j.ctl.h == nil {
			continue
		}
		m, ok := k.message(j.msg.ChatID, j.remoteID)
		if !ok || m.Media == nil {
			continue
		}
		j.adopted = true
		l := mediaLoaderFor(j.ctl.h)
		l.adopt(m.ChatID, j.msg.Media.LocalPath, m.Media.LocalPath)
		l.adopt(m.ChatID, j.msg.Media.ThumbPath, m.Media.ThumbPath)
	}
}

func (k *chatController) queueUploads(ctl *attachCtl, files []batchFile, opts model.SendOptions) {
	chat := k.chatID()
	if k.hasNewer {
		k.returnToLatest()
	}
	_, albums := ctl.service().(model.AlbumSender)
	var batch string
	queued := make([]*uploadJob, 0, len(files))
	for _, f := range files {
		it := f.item
		if !captionless(it.Att.Kind) {
			it.Att.Caption = f.caption
		}
		m := model.Message{ID: fmt.Sprintf("upload-%s-%d", uploadTag, uploadSequence.Add(1)), ChatID: chat, SenderID: ctl.selfJID(),
			FromMe: true, Status: model.StatusPending, At: k.now(), ReplyToID: opts.QuotedID, ReplySelection: opts.QuoteSelection}
		if strings.TrimSpace(it.Att.Caption) != "" {
			m.Text, m.Entities = view.ParseMarkup(it.Att.Caption, ctl.members(chat))
		}
		if q, ok := ctl.quote(opts.QuotedID); ok {
			m.Quote, m.ReplyToSender = &q, q.SenderID
		}
		switch {
		case !albums || it.Animated || !it.Att.AlbumEligible():
			batch = ""
		case batch == "":
			batch = m.ID
		}
		j := &uploadJob{batch: batch, k: k, ctl: ctl, item: it, msg: m, opts: opts, bound: make(map[*mediaOverlay]bool)}
		j.show()
		if it.Still != nil {
			it.Still.ready = func() {
				j.show()
				j.changed()
			}
		}
		queued = append(queued, j)
	}
	k.uploads = append(k.uploads, queued...)
	k.publish(updSent)
	k.nextUpload(chat)
	k.schedule(uploadRingDelay, func() {
		for _, j := range queued {
			j.slow = true
			j.refresh()
		}
	})
}

// selfJID is our JID, "" without a host.
func (c *attachCtl) selfJID() string {
	if c.h == nil {
		return ""
	}
	return c.h.SelfJID()
}

// members are the members of chatID known to the composer.
func (c *attachCtl) members(chatID string) []view.Member {
	if c.h == nil || c.h.chat == nil || c.h.chat.input == nil {
		return nil
	}
	if m := &c.h.chat.input.members; m.chatID == chatID {
		return m.members
	}
	return nil
}

// quote is message id as the reply bar quotes it.
func (c *attachCtl) quote(id string) (model.Quote, bool) {
	if id == "" {
		return model.Quote{}, false
	}
	rb := replyBarOf(c.h)
	if rb == nil || rb.quote.MessageID != id {
		return model.Quote{}, false
	}
	return rb.quote, true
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
					j.ctl.dropItem(j.item)
					continue
				}
				j.attempt = nil
				r := model.AlbumResult{Err: model.ErrOffline}
				if i < len(results) {
					r = results[i]
				}
				// Pending with an error: it could not be stored, so not sent.
				if r.Err != nil && (r.Message.ID == "" || r.Message.Status == model.StatusPending) {
					j.fail()
					failure = r.Err
				} else {
					j.finish(r.Message)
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

// show gives the row the look of the message its file becomes.
func (j *uploadJob) show() { j.showAs(j.item) }

func (j *uploadJob) showAs(it stagedItem) {
	var md model.Media
	j.msg.Kind, md = it.look()
	j.msg.Media, j.msg.FileName = &md, md.FileName
}

// update changes the shown media (copied: a rendered one is never changed).
func (j *uploadJob) update(f func(md *model.Media)) {
	md := *j.msg.Media
	f(&md)
	j.msg.Media = &md
	j.changed()
}

// overlay is what shows over the message meanwhile. A sticker is sent
// before a ring would tell anything.
func (j *uploadJob) overlay() (view.MediaOverlay, int) {
	switch {
	case j.msg.Status == model.StatusFailed:
		return view.OverlayRetry, 0
	case !j.slow || j.remoteID != "" || j.msg.Kind == model.KindSticker:
		return view.OverlayNone, 0
	}
	return view.OverlayProgress, j.progress
}

// sentAs records that message id, sent now, takes over the row.
func (j *uploadJob) sentAs(id string) {
	j.remoteID = id
	if j.k.sentUploads == nil {
		j.k.sentUploads = make(map[string]sentUpload)
	}
	j.k.sentUploads[id] = sentUpload{id: j.msg.ID, batch: j.batch}
}

// fail leaves the row with its buttons to try again and to discard it.
func (j *uploadJob) fail() {
	delete(j.k.sentUploads, j.remoteID)
	j.msg.Status = model.StatusFailed
	j.remoteID, j.batch = "", ""
	j.show()
	j.refresh()
}

// finish ends an upload whose message is m. Normally m has shown for a
// while; it must not be missing until its event arrives either.
func (j *uploadJob) finish(m model.Message) {
	k := j.k
	if m.ID != "" && j.remoteID != m.ID {
		j.sentAs(m.ID)
	}
	if m.ChatID != "" && m.ChatID == k.chatID() && k.loaded && !k.hasNewer && !k.has(m.ID) {
		k.msgs = view.AppendNew(k.msgs, k.withEarly([]model.Message{m})[0])
	}
	k.handOver()
	j.remove()
	j.ctl.dropItem(j.item)
}

func (j *uploadJob) changed() {
	if j.k.chatID() == j.msg.ChatID {
		j.k.publish(updInPlace)
	}
}

// refresh shows the progress, without a rebind of the row.
func (j *uploadJob) refresh() {
	for o := range j.bound {
		o.refresh()
	}
}

func (j *uploadJob) remove() {
	k := j.k
	if i := slices.Index(k.uploads, j); i >= 0 {
		k.uploads = slices.Delete(k.uploads, i, i+1)
	}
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
		j.ctl.dropItem(j.item)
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
			j.ctl.dropItem(j.item)
		}
	}
	k.uploads, k.sentUploads = nil, nil
}
