package emoji

// RowKind tells the virtualised grid what a LayoutRow renders.
type RowKind uint8

const (
	RowLabel  RowKind = iota // a category heading
	RowEmojis                // up to cols emoji buttons
)

// LayoutRow is one row of the virtualised emoji grid.
type LayoutRow struct {
	Kind     RowKind
	Category Category
	Emojis   []string // RowEmojis: up to cols sequences, tone applied
}

// Group is a category with its emojis, before layout.
type Group struct {
	Category Category
	Emojis   []Emoji
}

// Groups returns the tray content: Recent (from st.Recents; unknown entries
// skipped) followed by every category in picker order. Empty groups are
// omitted.
func Groups(st State) []Group {
	out := make([]Group, 0, numCategories)
	var recent []Emoji
	for _, r := range st.Recents {
		if e, ok := Lookup(r); ok {
			recent = append(recent, e)
		}
	}
	if len(recent) > 0 {
		out = append(out, Group{Category: Recent, Emojis: recent})
	}
	for c := SmileysPeople; c <= Flags; c++ {
		if es := ByCategory(c); len(es) > 0 {
			out = append(out, Group{Category: c, Emojis: es})
		}
	}
	return out
}

// SearchGroups returns the Search matches for query grouped by category in
// picker order, keeping the search ranking inside each group (React shows
// results under their categories). No match or an invalid query returns nil.
func SearchGroups(query string) []Group {
	var byCat [numCategories][]Emoji
	for _, e := range Search(query, 0) {
		byCat[e.Category] = append(byCat[e.Category], e)
	}
	var out []Group
	for c, es := range byCat {
		if len(es) > 0 {
			out = append(out, Group{Category: Category(c), Emojis: es})
		}
	}
	return out
}

// Layout flattens groups into rows: per non-empty group a RowLabel followed
// by RowEmojis rows of at most cols emojis, with tone applied to toneable
// emojis. cols < 1 is treated as 1.
func Layout(groups []Group, cols int, tone Tone) []LayoutRow {
	cols = max(cols, 1)
	n := 0
	for _, g := range groups {
		if len(g.Emojis) > 0 {
			n += 1 + (len(g.Emojis)+cols-1)/cols
		}
	}
	rows := make([]LayoutRow, 0, n)
	for _, g := range groups {
		if len(g.Emojis) == 0 {
			continue
		}
		rows = append(rows, LayoutRow{Kind: RowLabel, Category: g.Category})
		for i := 0; i < len(g.Emojis); i += cols {
			chunk := g.Emojis[i:min(i+cols, len(g.Emojis))]
			seqs := make([]string, len(chunk))
			for j, e := range chunk {
				seqs[j] = e.WithTone(tone)
			}
			rows = append(rows, LayoutRow{Kind: RowEmojis, Category: g.Category, Emojis: seqs})
		}
	}
	return rows
}

// CategoryRow returns the index of c's label row in rows, -1 if absent.
func CategoryRow(rows []LayoutRow, c Category) int {
	for i, r := range rows {
		if r.Kind == RowLabel && r.Category == c {
			return i
		}
	}
	return -1
}

// CategoryAt returns the category of the row at index row (for highlighting
// the active navigation tab). Indexes are clamped to the valid range; empty
// rows return Recent.
func CategoryAt(rows []LayoutRow, row int) Category {
	if len(rows) == 0 {
		return Recent
	}
	row = min(max(row, 0), len(rows)-1)
	return rows[row].Category
}
