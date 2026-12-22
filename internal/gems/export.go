package gems

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"time"

	"github.com/A1nar-S/advertisiment-monitoring/internal/gems/gemsdb"
)

const (
	// DefaultExportLimit and MaxExportLimit are how many gems one export
	// request gets.
	DefaultExportLimit = 200
	MaxExportLimit     = 500
	// maxExportBytes caps the gems of one response: past it the rest are left
	// to the next one. A gem with its text and photos is about 5 KB.
	maxExportBytes = 2 << 20
	// maxCursor is longer than any listing's ID.
	maxCursor = 100
)

// ExportQuery asks for many gems in little: Query's filters (not its Sort,
// Page or Lang), from Cursor on.
type ExportQuery struct {
	Query
	Limit    int    // 1 to MaxExportLimit
	Cursor   string // the last Export's NextCursor; "" = from the start
	WithText bool   // the descriptions too, without contact details
}

// Export is one part of the gems that pass the filters, for programs: no
// verdict texts, translations or facets.
type Export struct {
	Items []json.RawMessage `json:"items"`
	// NextCursor asks for the rest; nil when these were the last.
	NextCursor *string `json:"next_cursor"`
	Total      int     `json:"total"` // that pass the filters
}

// Export returns gems of source's category, by listing ID, newest first. The
// order rests on nothing a scan changes, so the parts of one export never
// repeat a gem, even when the category is rated again between them.
//
// An item is the category's attrs (unknown ones left out) with id, url,
// price, price_diff, score, detailed, photos and last_seen beside them. It
// reads the database only.
func (s *Service) Export(ctx context.Context, source, category string, q ExportQuery) (Export, error) {
	cat, ok := s.Category(category)
	if !ok {
		return Export{}, fmt.Errorf("%w: unknown category %q", ErrBadQuery, category)
	}
	if q.Limit < 1 || q.Limit > MaxExportLimit {
		return Export{}, fmt.Errorf("%w: limit must be from 1 to %d", ErrBadQuery, MaxExportLimit)
	}
	if len(q.Cursor) > maxCursor || clean(q.Cursor) != q.Cursor {
		return Export{}, fmt.Errorf("%w: unknown cursor", ErrBadQuery)
	}
	f, err := q.filters(cat.Spec())
	if err != nil {
		return Export{}, err
	}
	total, err := s.q.CountGems(ctx, gemsdb.CountGemsParams{
		Source: source, Category: category, Buy: q.Buy, MinPrice: q.MinPrice, MaxPrice: q.MaxPrice,
		DetailedOnly: q.DetailedOnly, Choices: f.choices, Ranges: f.ranges, Without: f.without, HasAll: f.having, Known: f.known, Words: f.words,
	})
	if err != nil {
		return Export{}, err
	}
	rows, err := s.q.ExportGems(ctx, gemsdb.ExportGemsParams{
		Source: source, Category: category, Buy: q.Buy, MinPrice: q.MinPrice, MaxPrice: q.MaxPrice,
		DetailedOnly: q.DetailedOnly, Choices: f.choices, Ranges: f.ranges, Without: f.without, HasAll: f.having, Known: f.known, Words: f.words,
		WithText: q.WithText, Before: q.Cursor, Lim: int32(q.Limit) + 1, // one more tells whether there is more
	})
	if err != nil {
		return Export{}, err
	}
	out := Export{Items: make([]json.RawMessage, 0, min(len(rows), q.Limit)), Total: int(total)}
	size := 0
	for i, r := range rows {
		item, err := json.Marshal(exportItem(r))
		if err != nil {
			return Export{}, err
		}
		size += len(item)
		if i == q.Limit || i > 0 && size > maxExportBytes {
			out.NextCursor = &rows[i-1].ExternalID
			break
		}
		out.Items = append(out.Items, item)
	}
	return out, nil
}

func exportItem(r gemsdb.ExportGemsRow) map[string]any {
	attrs := map[string]any{}
	_ = json.Unmarshal(r.Attrs, &attrs)
	var photos []string
	_ = json.Unmarshal(r.Photos, &photos)
	if len(photos) == 0 && r.ImageUrl != "" {
		photos = []string{r.ImageUrl} // until its ad page is read, the list's only one
	}
	x := map[string]any{
		"id": r.ExternalID, "url": r.Url, "price": r.PriceValue, "price_diff": nil, "score": r.DisplayScore,
		"detailed": r.Detailed, "photos": nonNil(photos), "last_seen": nil,
	}
	if r.PriceDiff != nil {
		x["price_diff"] = math.Round(*r.PriceDiff*1000) / 1000
	}
	if r.LastSeen.Valid {
		x["last_seen"] = r.LastSeen.Time.UTC().Format(time.RFC3339)
	}
	if r.Description != "" {
		x["text"] = redact(r.Description)
	}
	maps.Copy(attrs, x)
	return attrs
}
