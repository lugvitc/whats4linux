package store

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

var galleryMedia = []model.MessageKind{model.KindImage, model.KindVideo}

func kindMsg(chat, id string, ts int64, k model.MessageKind) model.Message {
	m := msg(chat, id, ts, "")
	m.Kind = k
	return m
}

func linkMsg(chat, id string, ts int64, text string, ents ...model.Entity) model.Message {
	m := msg(chat, id, ts, text)
	m.Entities = ents
	return m
}

func galleryIDs(ms []model.Message) string {
	out := make([]string, len(ms))
	for i, m := range ms {
		out[i] = m.ID
	}
	return strings.Join(out, ",")
}

func TestGalleryMessagesKinds(t *testing.T) {
	s := newTestStore(t)
	for i, k := range []model.MessageKind{model.KindImage, model.KindText, model.KindVideo, model.KindDocument,
		model.KindAudio, model.KindSticker, model.KindImage} {
		mustSave(t, s, kindMsg("c", fmt.Sprintf("m%d", i), int64(100+i), k))
	}
	mustExec(t, s, `INSERT INTO message_media (chat_jid, message_id, type, file_name) VALUES ('c', 'm3', 3, 'doc.pdf')`)
	got, err := s.GalleryMessages("c", galleryMedia, false, 50, nil)
	if err != nil || galleryIDs(got) != "m6,m2,m0" {
		t.Fatalf("media %q %v", galleryIDs(got), err)
	}
	got, err = s.GalleryMessages("c", []model.MessageKind{model.KindDocument}, false, 50, nil)
	if err != nil || galleryIDs(got) != "m3" || got[0].FileName != "doc.pdf" {
		t.Fatalf("docs %+v %v", got, err)
	}
	if got, err := s.GalleryMessages("c", nil, false, 50, nil); err != nil || len(got) != 0 {
		t.Fatalf("nothing asked: %v %v", got, err)
	}
	// Deleted media disappears.
	if err := s.MarkDeleted("c", "m6"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GalleryMessages("c", galleryMedia, false, 50, nil); galleryIDs(got) != "m2,m0" {
		t.Fatalf("after delete %q", galleryIDs(got))
	}
}

func TestGalleryMessagesLinks(t *testing.T) {
	s := newTestStore(t)
	url := func(off, n int) model.Entity {
		return model.Entity{Type: textfmt.URL, Offset: off, Length: n, Data: "https://x.io"}
	}
	mustSave(t, s, linkMsg("c", "url", 100, "see x.io", url(4, 4)))
	mustSave(t, s, linkMsg("c", "mention", 101, "@bob", model.Entity{Type: textfmt.Mention, Offset: 0, Length: 4, Data: "b@s.whatsapp.net"}))
	mustSave(t, s, linkMsg("c", "bold", 102, "*hi*", model.Entity{Type: textfmt.Bold, Offset: 0, Length: 2}))
	mustSave(t, s, linkMsg("c", "both", 103, "हिन्दी x.io 😀", model.Entity{Type: textfmt.Bold, Offset: 0, Length: 3}, url(19, 4)))
	mustSave(t, s, linkMsg("c", "gone", 104, "y.io", url(0, 4)))
	img := kindMsg("c", "img", 105, model.KindImage)
	img.Text, img.Entities = "x.io", []model.Entity{url(0, 4)} // caption with a link
	mustSave(t, s, img)
	if err := s.MarkDeleted("c", "gone"); err != nil {
		t.Fatal(err)
	}
	got, err := s.GalleryMessages("c", nil, true, 50, nil)
	if err != nil || galleryIDs(got) != "img,both,url" {
		t.Fatalf("links %q %v", galleryIDs(got), err)
	}
	if len(got[1].Entities) != 2 || got[1].Entities[1].Type != textfmt.URL || got[1].Text != "हिन्दी x.io 😀" {
		t.Fatalf("entities %+v", got[1])
	}
	// Kinds and links together: union.
	got, _ = s.GalleryMessages("c", []model.MessageKind{model.KindText}, true, 50, nil)
	if galleryIDs(got) != "img,both,bold,mention,url" {
		t.Fatalf("union %q", galleryIDs(got))
	}
}

func TestGalleryMessagesCursor(t *testing.T) {
	s := newTestStore(t)
	// Same second, saved out of ID order: arrival order decides.
	for _, id := range []string{"b", "a", "c"} {
		mustSave(t, s, kindMsg("c", id, 100, model.KindImage))
	}
	mustSave(t, s, kindMsg("c", "old", 99, model.KindImage))
	mustSave(t, s, kindMsg("c", "new", 101, model.KindImage))
	all, err := s.GalleryMessages("c", galleryMedia, false, 50, nil)
	if err != nil || galleryIDs(all) != "new,c,a,b,old" {
		t.Fatalf("order %q %v", galleryIDs(all), err)
	}
	// Exact boundary: strictly before.
	for i, m := range all {
		page, err := s.GalleryMessages("c", galleryMedia, false, 50, ptr(model.CursorOf(m)))
		if err != nil || galleryIDs(page) != galleryIDs(all[i+1:]) {
			t.Fatalf("before %s: %q %v", m.ID, galleryIDs(page), err)
		}
	}
	// ID-only cursor (sequence looked up) and unknown ID (ts, id order).
	page, _ := s.GalleryMessages("c", galleryMedia, false, 50, &model.Cursor{At: time.Unix(100, 0), ID: "a"})
	if galleryIDs(page) != "b,old" {
		t.Fatalf("id cursor %q", galleryIDs(page))
	}
	page, _ = s.GalleryMessages("c", galleryMedia, false, 50, &model.Cursor{At: time.Unix(100, 0), ID: "bb"})
	if galleryIDs(page) != "a,b,old" { // (ts, id) order within the second, then arrival order
		t.Fatalf("unknown id cursor %q", galleryIDs(page))
	}
	// Page walk with size 2.
	var walked []string
	var cur *model.Cursor
	for range 10 {
		p, err := s.GalleryMessages("c", galleryMedia, false, 2, cur)
		if err != nil {
			t.Fatal(err)
		}
		if len(p) == 0 {
			break
		}
		walked = append(walked, galleryIDs(p))
		cur = ptr(model.CursorOf(p[len(p)-1]))
	}
	if strings.Join(walked, "|") != "new,c|a,b|old" {
		t.Fatalf("walk %v", walked)
	}
}

func TestGalleryMessagesLimitClamp(t *testing.T) {
	s := newTestStore(t)
	for i := range 250 {
		mustSave(t, s, kindMsg("c", fmt.Sprintf("m%03d", i), int64(i), model.KindVideo))
	}
	for limit, want := range map[int]int{0: 1, -1: 1, 1: 1, 10: 10, 200: 200, 10000: 200} {
		if got, err := s.GalleryMessages("c", galleryMedia, false, limit, nil); err != nil || len(got) != want {
			t.Errorf("limit %d: %d %v", limit, len(got), err)
		}
	}
}

func TestGalleryMessagesIsolation(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, kindMsg("a", "x", 1, model.KindImage))
	mustSave(t, s, kindMsg("b", "x", 2, model.KindImage))
	if got, _ := s.GalleryMessages("a", galleryMedia, true, 50, nil); galleryIDs(got) != "x" || got[0].ChatID != "a" {
		t.Fatalf("chat a %+v", got)
	}
	for _, chat := range []string{"unknown@s.whatsapp.net", "", strings.Repeat("z", 10<<10)} {
		if got, err := s.GalleryMessages(chat, galleryMedia, true, 50, nil); err != nil || len(got) != 0 {
			t.Fatalf("%.20q: %v %v", chat, got, err)
		}
	}
}

func TestGalleryMessagesLarge(t *testing.T) {
	s := newTestStore(t)
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	const n = 10000
	for i := range n {
		kind := model.KindImage
		if i%3 == 0 {
			kind = model.KindText
		}
		// Ten messages per second to exercise same-second ordering.
		if _, err := tx.Exec(`INSERT INTO messages (chat_jid, id, sender_jid, ts, from_me, kind, seq) VALUES ('c', ?, 's', ?, 0, ?, ?)`,
			fmt.Sprintf("id%05d", (i*7919)%n), i/10, int(kind), i+1); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	var cur *model.Cursor
	var last *model.Cursor
	for pages := 0; ; pages++ {
		if pages > n {
			t.Fatal("page walk does not end")
		}
		p, err := s.GalleryMessages("c", galleryMedia, false, 200, cur)
		if err != nil {
			t.Fatal(err)
		}
		if len(p) == 0 {
			break
		}
		for _, m := range p {
			if seen[m.ID] {
				t.Fatalf("%s twice", m.ID)
			}
			seen[m.ID] = true
			c := model.CursorOf(m)
			if last != nil && !c.Before(*last) {
				t.Fatalf("not newest first at %s", m.ID)
			}
			last = &c
		}
		cur = ptr(model.CursorOf(p[len(p)-1]))
	}
	if want := n - (n+2)/3; len(seen) != want {
		t.Fatalf("walked %d of %d", len(seen), want)
	}
}

func TestGalleryMessagesErrors(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, kindMsg("c", "x", 1, model.KindImage))
	_ = s.Close()
	if _, err := s.GalleryMessages("c", galleryMedia, false, 10, nil); err == nil {
		t.Fatal("closed store")
	}
	if _, err := s.GalleryMessages("c", galleryMedia, false, 10, &model.Cursor{ID: "x"}); err == nil {
		t.Fatal("closed store with an ID cursor")
	}
}

func TestGalleryMessagesQueryPlan(t *testing.T) {
	s := newTestStore(t)
	cur := ` AND (m.ts < ? OR (m.ts = ? AND (COALESCE(m.seq, 0) < ? OR (COALESCE(m.seq, 0) = ? AND m.id < ?))))`
	for name, q := range map[string]struct {
		where string
		args  []any
	}{
		"media": {`(m.kind IN (?, ?))` + cur, []any{"c", 1, 2, 5, 5, 3, 3, "x", 50}},
		"links": {`(EXISTS (SELECT 1 FROM message_entities e WHERE e.chat_jid = m.chat_jid AND e.message_id = m.id AND e.type = ?))`,
			[]any{"c", int(textfmt.URL), 50}},
	} {
		rows, err := s.db.Query(`EXPLAIN QUERY PLAN SELECT `+messageCols+` `+messageFrom+`
			WHERE m.chat_jid = ? AND m.deleted = 0 AND `+q.where+`
			ORDER BY m.ts DESC, m.seq DESC, m.id DESC LIMIT ?`, q.args...)
		if err != nil {
			t.Fatal(err)
		}
		var plan []string
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			plan = append(plan, detail)
		}
		_ = rows.Close()
		all := strings.Join(plan, " | ")
		t.Logf("%s plan: %s", name, all)
		if !strings.Contains(all, "SEARCH m USING INDEX messages_") || strings.Contains(all, "TEMP B-TREE") {
			t.Fatalf("%s: no index walk: %s", name, all)
		}
	}
}
