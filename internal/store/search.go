package store

import (
	"context"
	"strings"
	"unicode/utf8"
)

type SearchQuery struct {
	Q         string
	Types     []string
	From      string
	To        string
	TagID     string
	Status    string
	Direction string
	AmountMin *int64
	AmountMax *int64
	Limit     int
	Offset    int
}

type SearchHighlight struct {
	Field string `json:"field"`
	Start int    `json:"start"`
	End   int    `json:"end"`
}

type SearchResult struct {
	ID         string            `json:"id"`
	Type       string            `json:"type"`
	Title      string            `json:"title"`
	BodyMD     string            `json:"body_md,omitempty"`
	Snippet    string            `json:"snippet"`
	Highlights []SearchHighlight `json:"highlights"`
	Rev        int64             `json:"rev"`
	UpdatedAt  string            `json:"updated_at"`
	Data       any               `json:"data,omitempty"`
}

type SearchResponse struct {
	Query   string          `json:"query"`
	Total   int             `json:"total"`
	Backend string          `json:"backend"` // fts5_trigram | like
	Results []*SearchResult `json:"results"`
	Limit   int             `json:"limit"`
	Offset  int             `json:"offset"`
}

func escapeLike(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	s = strings.ReplaceAll(s, `_`, `\_`)
	return s
}

func findRuneHighlights(text, q string) []SearchHighlight {
	if q == "" || text == "" {
		return nil
	}
	ltext := strings.ToLower(text)
	lq := strings.ToLower(q)
	out := []SearchHighlight{}
	offset := 0
	for {
		idx := strings.Index(ltext[offset:], lq)
		if idx < 0 {
			break
		}
		byteStart := offset + idx
		byteEnd := byteStart + len(lq)
		// strings.ToLower maps runes 1:1 but may change byte lengths (e.g. İ),
		// so rune offsets must be computed on the lowered string, not on text.
		startRune := utf8.RuneCountInString(ltext[:byteStart])
		endRune := startRune + utf8.RuneCountInString(ltext[byteStart:byteEnd])
		out = append(out, SearchHighlight{Field: "body_md", Start: startRune, End: endRune})
		offset = byteEnd
		if len(out) >= 8 {
			break
		}
	}
	return out
}

func snippetAround(body, q string, maxRunes int) string {
	if body == "" {
		return ""
	}
	runes := []rune(body)
	if maxRunes <= 0 {
		maxRunes = 80
	}
	if len(runes) <= maxRunes {
		return body
	}
	lbody := strings.ToLower(body)
	lq := strings.ToLower(q)
	idx := strings.Index(lbody, lq)
	if idx < 0 {
		return string(runes[:maxRunes]) + "…"
	}
	byteStart := idx
	runeStart := utf8.RuneCountInString(lbody[:byteStart])
	start := runeStart - maxRunes/2
	if start < 0 {
		start = 0
	}
	end := start + maxRunes
	if end > len(runes) {
		end = len(runes)
		start = end - maxRunes
		if start < 0 {
			start = 0
		}
	}
	prefix := ""
	suffix := ""
	if start > 0 {
		prefix = "…"
	}
	if end < len(runes) {
		suffix = "…"
	}
	return prefix + string(runes[start:end]) + suffix
}

// Search implements v0.4 search: FTS5 trigram for >=3 runes, LIKE fallback for
// short queries (1-2 CJK chars) or when FTS5 is unavailable.
func (s *Store) Search(ctx context.Context, ownerID string, f SearchQuery) (*SearchResponse, error) {
	if f.Limit <= 0 {
		f.Limit = 20
	}
	if f.Limit > 100 {
		f.Limit = 100
	}
	if f.Offset < 0 {
		f.Offset = 0
	}
	q := strings.TrimSpace(f.Q)
	useFTS := s.FTS5 && q != "" && utf8.RuneCountInString(q) >= 3
	backend := "like"
	if useFTS {
		backend = "fts5_trigram"
	}
	needT, needD, needE, needL, needS := false, false, false, false, false
	if f.From != "" || f.To != "" {
		needT, needD, needE, needL, needS = true, true, true, true, true
	}
	if f.Status != "" {
		needT, needS = true, true
	}
	if f.Direction != "" || f.AmountMin != nil || f.AmountMax != nil {
		needL = true
	}
	joinParts := make([]string, 0, 5)
	if needT {
		joinParts = append(joinParts, `LEFT JOIN yice_todos t ON t.item_id=i.id`)
	}
	if needD {
		joinParts = append(joinParts, `LEFT JOIN yice_diaries d ON d.item_id=i.id`)
	}
	if needE {
		joinParts = append(joinParts, `LEFT JOIN yice_events e ON e.item_id=i.id`)
	}
	if needL {
		joinParts = append(joinParts, `LEFT JOIN yice_ledger_entries l ON l.item_id=i.id`)
	}
	if needS {
		joinParts = append(joinParts, `LEFT JOIN yice_subscriptions s ON s.item_id=i.id`)
	}
	joins := strings.Join(joinParts, " ")
	where := []string{`i.owner_id=?`, `i.deleted_at IS NULL`}
	args := []any{ownerID}
	if q != "" {
		if useFTS {
			where = append(where, `i.rowid IN (SELECT rowid FROM yice_items_fts WHERE yice_items_fts MATCH ?)`)
			// Quote the query to keep FTS syntax safe for arbitrary user input.
			ftsQ := `"` + strings.ReplaceAll(q, `"`, `""`) + `"`
			args = append(args, ftsQ)
		} else {
			where = append(where, `(i.title LIKE ? ESCAPE '\' OR i.body_md LIKE ? ESCAPE '\')`)
			like := "%" + escapeLike(q) + "%"
			args = append(args, like, like)
		}
	}
	if len(f.Types) > 0 {
		ph := make([]string, len(f.Types))
		for i, t := range f.Types {
			if !IsValidType(t) {
				return nil, invalidField("types", "unknown type %q", t)
			}
			ph[i] = "?"
			args = append(args, t)
		}
		where = append(where, `i.type IN (`+strings.Join(ph, ",")+`)`)
	}
	dateExpr := `COALESCE(d.diary_date, l.occurred_date, e.start_date, t.due_date, s.start_date,
		CASE WHEN e.starts_at IS NOT NULL THEN date(e.starts_at/1000,'unixepoch') END,
		CASE WHEN t.due_at IS NOT NULL THEN date(t.due_at/1000,'unixepoch') END,
		substr(i.created_at,1,10))`
	if f.From != "" {
		where = append(where, dateExpr+` >= ?`)
		args = append(args, f.From)
	}
	if f.To != "" {
		where = append(where, dateExpr+` <= ?`)
		args = append(args, f.To)
	}
	if f.TagID != "" {
		where = append(where, `EXISTS (SELECT 1 FROM yice_item_tags it WHERE it.item_id=i.id AND it.tag_id=?)`)
		args = append(args, f.TagID)
	}
	if f.Status != "" {
		where = append(where, `COALESCE(t.status, s.status, '') = ?`)
		args = append(args, f.Status)
	}
	if f.Direction != "" {
		where = append(where, `l.direction = ?`)
		args = append(args, f.Direction)
	}
	if f.AmountMin != nil {
		where = append(where, `l.amount_minor >= ?`)
		args = append(args, *f.AmountMin)
	}
	if f.AmountMax != nil {
		where = append(where, `l.amount_minor <= ?`)
		args = append(args, *f.AmountMax)
	}
	whereSQL := strings.Join(where, " AND ")
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM yice_items i `+joins+` WHERE `+whereSQL, args...).Scan(&total); err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+prefixCols("i", itemCols)+` FROM yice_items i `+joins+` WHERE `+whereSQL+` ORDER BY i.updated_at DESC, i.id DESC LIMIT ? OFFSET ?`,
		append(args, f.Limit, f.Offset)...)
	if err != nil {
		return nil, err
	}
	itemRows, err := collectItemRows(rows)
	if err != nil {
		return nil, err
	}
	bulkData, err := loadItemsForSyncBulk(ctx, s.DB, itemRows)
	if err != nil {
		return nil, err
	}
	out := make([]*SearchResult, 0, len(itemRows))
	for _, r := range itemRows {
		data, ok := bulkData[r.ID]
		if !ok || data == nil {
			continue
		}
		highlights := findRuneHighlights(r.BodyMD, q)
		for _, h := range highlights {
			h.Field = "body_md"
		}
		titleHL := findRuneHighlights(r.Title, q)
		for i := range titleHL {
			titleHL[i].Field = "title"
		}
		highlights = append(titleHL, highlights...)
		snippet := snippetAround(r.BodyMD, q, 80)
		if snippet == "" {
			snippet = snippetAround(r.Title, q, 80)
		}
		out = append(out, &SearchResult{
			ID: r.ID, Type: r.Type, Title: r.Title, BodyMD: r.BodyMD, Snippet: snippet,
			Highlights: highlights, Rev: r.Rev, UpdatedAt: r.UpdatedAt, Data: data,
		})
	}
	return &SearchResponse{Query: q, Total: total, Backend: backend, Results: out, Limit: f.Limit, Offset: f.Offset}, nil
}
