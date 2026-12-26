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

// A photo of ours belongs to the album its upload showed it in, whatever
// ID the album got from the server, and is found by the key of its row.
func TestAlbumRowsFollowTheRow(t *testing.T) {
	photo := func(id, album string) model.Message {
		return model.Message{ID: id, FromMe: true, Kind: model.KindImage, Media: &model.Media{AlbumID: album}}
	}
	rows := BuildRows([]model.Message{photo("a", "server"), photo("b", "local")}, time.Now())
	if rows[1].AlbumID != "server" || rows[2].AlbumID != "local" || rows[0].AlbumID != "" {
		t.Fatalf("albums of the rows: %+v", rows)
	}
	rows[1].Key, rows[1].AlbumID = "m_up-a", "local"
	rows[2].Key = "m_up-b"
	rows = AlbumRows(rows)
	if len(rows) != 2 || len(rows[1].Album) != 2 || rows[1].Key != "m_up-a" {
		t.Fatalf("not one album: %+v", rows)
	}
	for key, want := range map[string]bool{"m_up-a": true, "m_up-b": true, "m_b": false, "m_c": false, "": false} {
		if got := rows[1].ContainsKey(key); got != want {
			t.Errorf("ContainsKey(%q) = %v", key, got)
		}
	}
	if rows[0].ContainsKey("m_up-a") {
		t.Error("the day separator contains the album")
	}
}

// Our own messages are one sender's, sent from any of our devices or not
// sent yet.
func TestOwnMessagesAreOneGroup(t *testing.T) {
	at := time.Now()
	own := func(id, sender, album string) model.Message {
		return model.Message{ID: id, FromMe: true, SenderID: sender, At: at, Kind: model.KindImage, Media: &model.Media{AlbumID: album}}
	}
	rows := BuildRows([]model.Message{own("a", "1@s.whatsapp.net", ""), own("b", "", ""), own("c", "2@lid", "")}, at)
	if !rows[1].FirstInGroup || rows[1].LastInGroup || rows[2].FirstInGroup || rows[2].LastInGroup || rows[3].FirstInGroup || !rows[3].LastInGroup {
		t.Fatalf("groups %+v", rows)
	}
	if rows = AlbumRows(BuildRows([]model.Message{own("a", "1@s.whatsapp.net", "x"), own("b", "", "x")}, at)); len(rows) != 2 {
		t.Fatalf("an album of ours in %d rows", len(rows)-1)
	}
}
