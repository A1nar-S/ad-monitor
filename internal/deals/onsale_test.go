package deals

import (
	"strings"
	"testing"
	"time"
)

func TestRateOnSale(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	ago := func(days float64) time.Time { return now.Add(-time.Duration(days * 24 * float64(time.Hour))) }
	fair, good := &PriceRating{Verdict: Fair}, &PriceRating{Verdict: Good}
	for name, tc := range map[string]struct {
		since time.Time
		past  []AskedPrice
		price *PriceRating
		ok    bool
		x     float64
		cut   float64
		says  string
	}{
		"not known":            {past: []AskedPrice{{9000, ago(1)}}},
		"new":                  {since: ago(59.9), price: fair},
		"long":                 {since: ago(60), price: fair, ok: true, x: -0.5, says: "at least 60 days"},
		"longer":               {since: ago(90.5), price: fair, ok: true, x: -0.75, says: "at least 90 days"},
		"longest":              {since: ago(400), price: fair, ok: true, x: -1},
		"price not compared":   {since: ago(60), ok: true, x: -0.5},
		"cheap, yet unsold":    {since: ago(60), price: good, ok: true, x: -1, says: "find out why"},
		"cut":                  {since: ago(10), past: []AskedPrice{{8800, ago(5)}}, price: fair, ok: true, cut: 800, says: "800 € (9%)"},
		"cut twice":            {since: ago(20), past: []AskedPrice{{9000, ago(9)}, {8500, ago(2)}}, ok: true, cut: 1000},
		"cut long ago":         {since: ago(50), past: []AskedPrice{{9000, ago(31)}}},
		"cut by next to none":  {since: ago(10), past: []AskedPrice{{8100, ago(5)}}},
		"raised":               {since: ago(10), past: []AskedPrice{{7000, ago(5)}}},
		"long, and cut lately": {since: ago(120), past: []AskedPrice{{9900, ago(99)}, {8800, ago(5)}}, price: fair, ok: true, x: -1, cut: 800, says: "fell by 800 €"},
	} {
		r, ok := RateOnSale(tc.since, now, 8000, tc.past, tc.price)
		if ok != tc.ok {
			t.Errorf("%s: ok = %v, want %v", name, ok, tc.ok)
			continue
		}
		if !ok {
			continue
		}
		if x := r.X(); x < tc.x-0.01 || x > tc.x+0.01 {
			t.Errorf("%s: x = %v, want %v", name, x, tc.x)
		}
		if r.Cut != tc.cut {
			t.Errorf("%s: cut = %v, want %v", name, r.Cut, tc.cut)
		}
		if s := strings.ReplaceAll(r.TextIn(En), "\u00a0", " "); !strings.Contains(s, tc.says) {
			t.Errorf("%s: %q does not say %q", name, s, tc.says)
		}
		for _, l := range Langs {
			if s := r.TextIn(l) + r.why(l); strings.Contains(s, "%!") || !strings.Contains(r.TextIn(l), ": ") {
				t.Errorf("%s in %s: %q", name, l, s)
			}
		}
	}
}

// The time on sale takes a little from the score, and alone with one other
// part says nothing.
func TestOnSaleScore(t *testing.T) {
	r := Ratings{Price: &PriceRating{Verdict: Fair}, Engine: &Note{Rating: RatingGood}}
	before := r.Score()
	r.OnSale = &OnSaleRating{Days: 60}
	if got := r.Score(); got != before-0.5 {
		t.Errorf("score = %v, want %v less a half", got, before)
	}
	if lines := LinesIn(r, En); lines[len(lines)-1].Key != "on_sale" || len(FieldsIn(r, En)) != len(lines)+1 || len(AlertFieldsIn(r, En)) != len(lines)+1 {
		t.Errorf("lines = %+v", lines)
	}
	r.Engine = nil
	if _, _, ok := r.Overall(); ok {
		t.Error("rated from the price and the time on sale alone")
	}
}
