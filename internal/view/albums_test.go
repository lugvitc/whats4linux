package view

import (
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestAlbumRows(t *testing.T) {
	first := model.Message{ID: "a", SenderID: "person", Kind: model.KindImage, Media: &model.Media{AlbumID: "parent"}}
	last := first
	last.ID = "b"
	last.Text = "caption"
	last.Kind = model.KindVideo
	rows := AlbumRows(BuildRows([]model.Message{first, last}, time.Now()))
	if len(rows) != 2 || len(rows[1].Album) != 2 || !rows[1].ContainsKey("m_b") {
		t.Fatal("missing group")
	}
	if got, _ := AlbumCaptions(rows[1].Album, nil); got != "caption" {
		t.Fatalf("lost caption %q", got)
	}
	for _, change := range []func(*model.Message){
		func(m *model.Message) { m.Media = &model.Media{} },
		func(m *model.Message) { m.Media = &model.Media{AlbumID: "another"} },
		func(m *model.Message) { m.SenderID = "other" },
		func(m *model.Message) { m.Status = model.StatusFailed },
		func(m *model.Message) { m.Deleted = true },
	} {
		separate := last
		change(&separate)
		if got := AlbumRows(BuildRows([]model.Message{first, separate}, time.Now())); len(got) != 3 {
			t.Fatal("incorrect grouping")
		}
	}
}

func TestAlbumLargeGrid(t *testing.T) {
	var msgs []model.Message
	for _, id := range "abcdefghijklmnopqrs" {
		msgs = append(msgs, model.Message{ID: string(id), Kind: model.KindImage, Media: &model.Media{AlbumID: "parent"}})
	}
	rows := AlbumRows(BuildRows(msgs, time.Now()))
	if len(rows) != 4 || len(rows[1].Album) != 9 || len(rows[2].Album) != 8 || len(rows[3].Album) != 2 {
		t.Fatal("expected three grids with no single trailing photo")
	}
}
