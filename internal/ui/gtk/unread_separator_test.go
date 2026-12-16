package gtkui

import (
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

func TestUnreadSeparatorInsideAlbum(t *testing.T) {
	a := model.Message{ID: "a", Kind: model.KindImage, Media: &model.Media{AlbumID: "parent"}}
	b := a
	b.ID = "b"
	rows := view.AlbumRows(view.BuildRows([]model.Message{{ID: "read"}, a, b}, time.Now()))
	rows = insertUnreadSeparator(rows, map[string]struct{}{"b": {}})
	if len(rows) != 4 || rows[2].Kind != view.RowSeparator || rows[2].Label != "1 unread message" ||
		!rows[1].LastInGroup || !rows[3].FirstInGroup || len(rows[3].Album) != 2 {
		t.Fatalf("unexpected album boundary: %+v", rows)
	}
}
