package backend

import (
	"context"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types/events"
)

func init() {
	registerSaveHook(func(_ *Backend, _ *session, m *model.Message, content *waE2E.Message, _ *events.Message, _ bool) {
		if m.ChatID != model.StatusBroadcastJID || m.Kind != model.KindText {
			return
		}
		if ext := content.GetExtendedTextMessage(); ext != nil && (ext.BackgroundArgb != nil || ext.Font != nil) {
			m.StatusStyle = &model.StatusStyle{Background: ext.GetBackgroundArgb(), Font: int32(ext.GetFont())}
		}
	})
	registerStoredHook(func(b *Backend, s *session, m model.Message, _ bool) {
		if m.StatusStyle != nil && s.store != nil {
			if err := s.store.SaveStatusStyle(m.ID, *m.StatusStyle, m.At); err != nil {
				b.log.Warnf("status style: %v", err)
			}
		}
	})
}

func (b *Backend) enrichStatuses(msgs []model.Message) {
	b.enrich(model.StatusBroadcastJID, msgs)
	if err := b.st().LoadStatusStyles(msgs); err != nil {
		b.log.Warnf("status styles: %v", err)
	}
}

func (b *Backend) HiddenStatusSenders(ctx context.Context) (map[string]bool, error) {
	_, done, err := b.op(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	return b.st().HiddenStatusSenders()
}
func (b *Backend) SetStatusHidden(ctx context.Context, jid string, hidden bool) error {
	_, done, err := b.op(ctx)
	if err != nil {
		return err
	}
	defer done()
	return b.st().SetStatusHidden(jid, hidden)
}
