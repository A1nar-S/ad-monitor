package gems

import (
	"testing"
	"time"

	"github.com/A1nar-S/advertisiment-monitoring/internal/events"
)

func TestPast(t *testing.T) {
	start := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	day := func(n int) time.Time { return start.AddDate(0, 0, n) }
	ad := func(price float64, first, last int, active bool, past ...PastPrice) Item {
		return Item{Listing: events.ListingDiscovered{PriceValue: &price}, Active: active,
			FirstSeen: day(first), OnSaleSince: day(first), LastSeen: day(last), PastPrices: past}
	}
	at := func(price float64, seen int) PastPrice { return PastPrice{Price: price, Seen: day(seen)} }
	now := ad(8000, 50, 60, true, at(8500, 55))
	purged := now
	purged.OnSaleSince = day(3)

	for name, tc := range map[string]struct {
		it     Item
		others []Item
		since  time.Time
		prices []float64
	}{
		"not stored":              {it: Item{}, others: []Item{ad(9000, 0, 40, false)}},
		"alone":                   {it: now, since: day(50), prices: []float64{8500}},
		"an earlier one purged":   {it: purged, since: day(3), prices: []float64{8500}},
		"reposted":                {it: now, others: []Item{ad(9000, 20, 49, false)}, since: day(20), prices: []float64{9000, 8500}},
		"reposted twice":          {it: now, others: []Item{ad(9500, 1, 19, false, at(9900, 5)), ad(9000, 20, 49, false)}, since: day(1), prices: []float64{9900, 9500, 9000, 8500}},
		"the same price again":    {it: now, others: []Item{ad(8500, 20, 49, false)}, since: day(20), prices: []float64{8500}},
		"two alike for sale":      {it: now, others: []Item{ad(9000, 20, 49, false), ad(8800, 10, 60, true)}, since: day(50), prices: []float64{8500}},
		"for sale at the time":    {it: now, others: []Item{ad(9000, 20, 52, false)}, since: day(50), prices: []float64{8500}},
		"one of the earlier ones": {it: now, others: []Item{ad(9000, 20, 49, false), ad(9100, 5, 30, false)}, since: day(20), prices: []float64{9000, 8500}},
	} {
		since, prices := tc.it.Past(tc.others)
		if !since.Equal(tc.since) {
			t.Errorf("%s: since %v, want %v", name, since, tc.since)
		}
		got := []float64{}
		for _, p := range prices {
			got = append(got, p.Price)
		}
		if len(got) != len(tc.prices) {
			t.Errorf("%s: prices %v, want %v", name, got, tc.prices)
			continue
		}
		for i := range got {
			if got[i] != tc.prices[i] {
				t.Errorf("%s: prices %v, want %v", name, got, tc.prices)
				break
			}
		}
	}
	// Its own price again after another one was asked: only that one is past.
	back := ad(8000, 50, 60, true, at(8000, 52), at(8000, 54), at(7000, 55))
	if _, prices := back.Past(nil); len(prices) != 2 || !prices[0].Seen.Equal(day(54)) {
		t.Errorf("prices = %+v", prices)
	}
}
