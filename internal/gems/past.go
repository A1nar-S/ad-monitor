package gems

import (
	"slices"
	"time"
)

// PastPrice is a price a listing asked before, and when it was last seen at
// it.
type PastPrice struct {
	Price float64   `json:"price"`
	Seen  time.Time `json:"seen"`
}

// Past tells since when what it offers has been for sale, zero = not known,
// and the prices it was offered at before, oldest first. others are the other
// stored listings of the same fingerprint: those that ended before the next
// one appeared are its earlier listings. If another is still for sale they are
// two alike (a dealer's), and nothing tells whose the ended ones were.
func (it Item) Past(others []Item) (since time.Time, prices []PastPrice) {
	since, prices = it.OnSaleSince, slices.Clone(it.PastPrices)
	if since.IsZero() {
		return since, prices
	}
	if !slices.ContainsFunc(others, func(o Item) bool { return o.Active }) {
		others = slices.Clone(others)
		slices.SortFunc(others, func(a, b Item) int { return b.LastSeen.Compare(a.LastSeen) })
		first := it.FirstSeen
		for _, o := range others {
			if o.FirstSeen.IsZero() || o.LastSeen.After(first) {
				continue
			}
			before := slices.Clone(o.PastPrices)
			if v := o.Listing.PriceValue; v != nil {
				before = append(before, PastPrice{Price: *v, Seen: o.LastSeen})
			}
			prices = append(before, prices...)
			first = o.FirstSeen
			if o.OnSaleSince.Before(since) {
				since = o.OnSaleSince
			}
		}
	}
	return since, changes(prices, it.Listing.PriceValue)
}

// changes leaves of prices, the last of which gave way to now, those another
// one followed.
func changes(prices []PastPrice, now *float64) []PastPrice {
	var out []PastPrice
	for i, p := range prices {
		next := now
		if i+1 < len(prices) {
			next = &prices[i+1].Price
		}
		if next == nil || *next != p.Price {
			out = append(out, p)
		}
	}
	return out
}
