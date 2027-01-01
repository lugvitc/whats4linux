package gtkui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Widget-free parts of the in-chat message search panel (msgsearch.go):
// the query a panel state asks for, the result rows built off the main
// thread, the status texts and the date range rules.

// msgSearchFilters is what the panel searches for. The zero value is no
// search.
type msgSearchFilters struct {
	term          string
	sender        model.SearchSender
	hasSender     bool
	from, through view.CivilDate
}

// query is the model.SearchQuery of f in chatID, with dates as local days
// of loc (nil = time.Local).
func (f msgSearchFilters) query(chatID string, loc *time.Location) model.SearchQuery {
	from, before := view.DayBounds(f.from, f.through, loc)
	q := model.SearchQuery{ChatID: chatID, Term: strings.TrimSpace(f.term), From: from, Before: before,
		Limit: model.MaxSearchResults}
	if f.hasSender {
		q.Sender = f.sender.JID
	}
	return q
}

// msgSearchHit is one result row: the message ID, when it was sent and a
// one-line snippet.
type msgSearchHit struct {
	id, when, snippet string
	kind              model.MessageKind
}

// buildSearchHits turns search results into rows: mentions show as names
// (name, may be nil), placeholders are translated and the snippet starts
// near the term. Linear in the texts: run it off the main thread.
func buildSearchHits(msgs []model.Message, term string, now time.Time, name view.NameFunc) []msgSearchHit {
	if name == nil {
		name = func(string) (string, bool) { return "", false }
	}
	out := make([]msgSearchHit, 0, len(msgs))
	for _, m := range msgs {
		if m.Text != "" && hasMention(m.Entities) {
			m.Text, _ = view.RichTextWithNames(m.Text, m.Entities, name)
		}
		text, placeholder := view.SearchResultText(m)
		if placeholder {
			text = quotePlaceholderT(text) // composed ones ("📄 name") stay as they are
		}
		// A document with a name and caption has a generated prefix
		// even though its combined label is not a translation key.
		if placeholder || (m.Kind == model.KindDocument && text != m.Text) {
			text = mediaLabel(text)
		}
		out = append(out, msgSearchHit{
			kind:    m.Kind,
			id:      m.ID,
			when:    view.VoteTimeLabel(m.At.In(now.Location()), now),
			snippet: view.SearchSnippet(text, term, 0),
		})
	}
	return out
}

func hasMention(ents []model.Entity) bool {
	for _, e := range ents {
		if e.Type == textfmt.Mention && e.Data != "" {
			return true
		}
	}
	return false
}

// searchNames resolves mentioned JIDs for result snippets off the main
// thread: names the chat view already knows (a snapshot), else the same
// lookup chain as chatController.nameOf (group namer, group details, then
// contact namer), each JID asked once.
func searchNames(ctx context.Context, known map[string]string, gn model.GroupNamer, gs model.GroupService, cn model.ContactNamer) view.NameFunc {
	asked := map[string]string{}
	return func(jid string) (string, bool) {
		if n := known[jid]; n != "" {
			return n, true
		}
		n, ok := asked[jid]
		if !ok {
			name, outcome := resolveMentionName(ctx, jid, isGroupJID(jid), gn, gs, cn)
			if outcome == mentionNameFound {
				n = name
			}
			asked[jid] = n
		}
		return n, n != ""
	}
}

// msgSearchState is where a search stands.
type msgSearchState int

const (
	searchIdle   msgSearchState = iota // nothing to search
	searchBusy                         // a search runs
	searchDone                         // results arrived
	searchFailed                       // the search failed
)

// msgSearchTexts are the status line and the footer under the results.
func msgSearchTexts(st msgSearchState, hits int) (status, footer string) {
	switch st {
	case searchBusy:
		return i18n.T("Searching…"), ""
	case searchFailed:
		return i18n.T("Search failed. Try again."), ""
	case searchDone:
		if hits == 0 {
			return i18n.T("No messages found"), ""
		}
		if hits >= model.MaxSearchResults {
			return "", i18n.Tf("Showing the first %d results. Narrow your search to find more.", model.MaxSearchResults)
		}
	}
	return "", ""
}

// msgSearchAnnouncement is what a screen reader hears when results arrive.
func msgSearchAnnouncement(st msgSearchState, hits int) string {
	status, _ := msgSearchTexts(st, hits)
	if st != searchDone || hits == 0 {
		return status
	}
	return fmt.Sprintf(i18n.N("%d result", "%d results", hits), hits)
}

// dateMode is the end of the range the calendar sets.
type dateMode int

const (
	pickFrom dateMode = iota
	pickThrough
)

// dateRange is the date filter: local calendar days, either end open.
type dateRange struct{ from, through view.CivilDate }

// pick applies day d picked in mode (today = the newest pickable day). A
// future day, or a "through" day before "from", is refused. Picking the
// start clears an earlier end and moves to the end; picking the end
// finishes (done: close the popover).
func (r dateRange) pick(d view.CivilDate, mode dateMode, today view.CivilDate) (next dateRange, nextMode dateMode, ok, done bool) {
	if d.IsZero() || today.Before(d) {
		return r, mode, false, false
	}
	if mode == pickFrom {
		r.from = d
		if !r.through.IsZero() && r.through.Before(d) {
			r.through = view.CivilDate{}
		}
		return r, pickThrough, true, false
	}
	if !r.from.IsZero() && d.Before(r.from) {
		return r, mode, false, false
	}
	r.through = d
	return r, mode, true, true
}

// markedDays are the days of month (year, month) the calendar marks: the
// days of a closed range, or the one chosen end of an open one.
func (r dateRange) markedDays(year int, month time.Month) []int {
	lo, hi := r.from, r.through
	switch {
	case lo.IsZero() && hi.IsZero():
		return nil
	case lo.IsZero():
		lo = hi
	case hi.IsZero():
		hi = lo
	}
	var out []int
	for d := 1; d <= daysIn(year, month); d++ {
		day := view.CivilDate{Year: year, Month: month, Day: d}
		if !day.Before(lo) && !hi.Before(day) {
			out = append(out, d)
		}
	}
	return out
}

// daysIn is the number of days of month in year.
func daysIn(year int, month time.Month) int {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// dateEndLabel is a range end's toggle text: the day, or "Any date".
func dateEndLabel(d view.CivilDate) string {
	if d.IsZero() {
		return i18n.T("Any date")
	}
	return d.String()
}

// senderRows is the sender picker's list for query: the matching senders
// (at most view.MaxSenderRows) and whether more match.
func senderRows(list []model.SearchSender, query string) (rows []model.SearchSender, more bool) {
	rows = view.FilterSenders(list, query, view.MaxSenderRows+1)
	if len(rows) > view.MaxSenderRows {
		return rows[:view.MaxSenderRows], true
	}
	return rows, false
}
