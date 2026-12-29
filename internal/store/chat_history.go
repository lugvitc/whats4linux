package store

import (
	"context"

	"github.com/lugvitc/whats4linux/internal/model"
)

// WalkChat visits the visible history from one local snapshot in timeline
// order. It never asks the linked phone to fetch older messages. The visitor
// must not re-enter the store while the cursor is open.
func (s *Store) WalkChat(ctx context.Context, chat string, visit func(model.Message) error) error {
	rows, err := s.db.QueryContext(ctx, "SELECT "+messageCols+" "+messageFrom+" WHERE m.chat_jid = ? AND "+visibleRow("m")+" ORDER BY m.ts, m.seq, m.id", chat)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return err
		}
		if err = visit(m); err != nil {
			return err
		}
	}
	return rows.Err()
}
