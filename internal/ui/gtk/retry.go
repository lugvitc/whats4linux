package gtkui

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

func retryVisible(a MessageActionCtx) bool {
	m := a.Msg
	if a.Host == nil || !m.FromMe || m.Deleted || (m.Status != model.StatusFailed && m.Status != model.StatusUnconfirmed) || m.ViewOnce {
		return false
	}
	_, ok := a.Host.Backend().(model.MessageRetrier)
	switch m.Kind {
	case model.KindText, model.KindImage, model.KindVideo, model.KindAudio, model.KindSticker, model.KindDocument, model.KindPoll, model.KindEvent, model.KindContact:
		return ok
	}
	return false
}

func retryFailed(a MessageActionCtx) {
	if a.Msg.Status == model.StatusUnconfirmed {
		showConfirm(a.Host, confirmSpec{Title: i18n.T("Send again?"), Body: i18n.T("This message may already have been sent. Check your phone before sending it again."), Confirm: i18n.T("Send again"), SafeDefault: true}, func(ok, _ bool) {
			if ok {
				retryMessage(a)
			}
		})
		return
	}
	retryMessage(a)
}

func retryMessage(a MessageActionCtx) {
	svc, ok := a.Host.Backend().(model.MessageRetrier)
	if !ok {
		return
	}
	h, c := a.Host, a.Host.Context()
	pending := hostExt(h, "retrying", func() map[mediaKey]bool { return make(map[mediaKey]bool) })
	key := mediaKey{a.Msg.ChatID, a.Msg.ID}
	if pending[key] {
		return
	}
	pending[key] = true
	go func() {
		ctx, cancel := context.WithTimeout(ctxOf(c), 5*time.Minute)
		defer cancel()
		err := svc.RetryMessage(ctx, key.chat, key.msg)
		c.Post(func() {
			delete(pending, key)
			if err != nil && ctxOf(c).Err() == nil {
				if errors.Is(err, model.ErrUnconfirmed) {
					h.Toast(i18n.T("Delivery unconfirmed"))
				} else {
					h.Toast(i18n.T("Message not sent"))
				}
			}
		})
	}()
}

// Fresh destinations never received a stored copy. Existing failures
// must go through RetryMessage, or a new forward would duplicate them.
func forwardSelected(ctx context.Context, f model.MessageForwarder, chat, id string, to []string, ids map[string]string) ([]model.Message, error) {
	if len(ids) == 0 {
		return f.ForwardMessage(ctx, chat, id, to)
	}
	retry, ok := f.(model.MessageRetrier)
	if !ok {
		return nil, model.ErrNotAllowed
	}
	var fresh []string
	var out []model.Message
	var failures []error
	for _, target := range to {
		mid := ids[target]
		if mid == "" {
			fresh = append(fresh, target)
			continue
		}
		err := retry.RetryMessage(ctx, target, mid)
		status := model.StatusSent
		if err != nil {
			status = model.StatusFailed
			if errors.Is(err, model.ErrUnconfirmed) {
				status = model.StatusUnconfirmed
			}
			failures = append(failures, err)
		}
		out = append(out, model.Message{ChatID: target, ID: mid, Status: status})
	}
	if len(fresh) > 0 {
		stored, err := f.ForwardMessage(ctx, chat, id, fresh)
		out = append(out, stored...)
		failures = append(failures, err)
	}
	return out, errors.Join(failures...)
}

func (d *forwardDialog) keepFailures(stored []model.Message) bool {
	ids := map[string]string{}
	remaining := slices.Clone(d.selected)
	for _, m := range stored {
		// An uncertain copy stays in the chat; retrying here would bypass
		// the warning shown by the message's Send again action.
		if m.Status == model.StatusFailed && m.ID != "" {
			ids[m.ChatID] = m.ID
			continue
		}
		remaining = slices.DeleteFunc(remaining, func(id string) bool { return id == m.ChatID })
	}
	if len(remaining) == 0 {
		return false
	}
	d.retryIDs = ids
	d.selected = remaining
	d.all = slices.DeleteFunc(d.all, func(chat model.Chat) bool { return !slices.Contains(remaining, chat.ID) })
	return true
}
