package gems

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/A1nar-S/advertisiment-monitoring/internal/events"
	"github.com/A1nar-S/advertisiment-monitoring/internal/sources"
)

// CheckStore is what checking one listing reads of the stored ones.
type CheckStore interface {
	// ByURL lists the ads of source stored at an address, the one seen last
	// first.
	ByURL(ctx context.Context, source, url string) ([]Item, error)
	// Like lists the stored ads of l's source under location to compare l
	// with; it may hold l itself.
	Like(ctx context.Context, location string, l events.ListingDiscovered) ([]Item, error)
}

// Checker rates one listing given its address, as a scan would: "is this ad
// any good?". It reads the ad's page now, and so also finds out which ad the
// address shows: a stored one that ended, or that another ad took the
// address of, is reported gone.
type Checker struct {
	Service *Service
	Store   CheckStore
	Sources sources.Registry
	// KeepAdPage tells ingest, and the finder (Scanner.Ended), an ad is gone.
	KeepAdPage func(context.Context, events.AdPageRead) error
	// Timeout bounds the read of the page; 0 = 8 seconds.
	Timeout time.Duration
}

var (
	// ErrNotAd: the address is not one of an ad that can be checked.
	ErrNotAd = errors.New("not the address of a listing that can be checked")
	// ErrUnreachable: the site did not answer and the ad is not stored.
	ErrUnreachable = errors.New("the site did not answer")
)

// Check statuses.
const (
	CheckActive   = "active"
	CheckArchived = "archived" // ended; the site still shows it
	CheckGone     = "gone"     // removed
)

// Checked is what checking a listing found.
type Checked struct {
	Source   string `json:"source"`
	Category string `json:"category"`
	URL      string `json:"url"`
	Status   string `json:"status"`
	// Live: read from the site just now; else the ad as stored, the site not
	// answering.
	Live bool `json:"live"`
	// Gem is the ad; null when it is gone and was never stored. Rated says
	// whether it has a verdict; ForSale whether it is one of the category's
	// (a wanted ad is not).
	Gem     *Gem `json:"gem"`
	Rated   bool `json:"rated"`
	ForSale bool `json:"forSale"`
	// Replaced is the stored ad that had the address before this one.
	Replaced *Replaced `json:"replaced,omitempty"`
	// Identity is what the number given with the listing says (Identify).
	Identity *Identity `json:"identity,omitempty"`

	translations map[string]Text
	item         Item // the ad, to rate again; zero without a Gem
}

// In is c with its texts in lang, where it has them; c stays as it is.
func (c Checked) In(lang string) Checked {
	if c.Gem == nil {
		return c
	}
	g := *c.Gem
	g.Components = slices.Clone(g.Components)
	g.translate(c.translations, lang)
	c.Gem = &g
	return c
}

// Replaced is a stored ad whose address shows another one now.
type Replaced struct {
	Title string `json:"title"`
	Price string `json:"price"`
}

// Address returns the canonical form of a listing's address, the source and
// the category it is of; ErrNotAd if it cannot be checked.
func (c *Checker) Address(raw string) (url, source, category string, err error) {
	for _, n := range c.Sources.Names() {
		src := c.Sources.Lookup(n)
		r, ok := src.(sources.AdReader)
		if !ok {
			continue
		}
		url, category, ok := r.AdURL(raw)
		if !ok {
			continue
		}
		if _, known := c.Service.Category(category); known {
			return url, n, category, nil
		}
	}
	return "", "", "", ErrNotAd
}

// Check reads and rates the listing at url, an address Address returned. Its
// texts are English; see Checked.In.
func (c *Checker) Check(ctx context.Context, url, source, category string) (Checked, error) {
	cat, ok := c.Service.Category(category)
	src := c.Sources.Lookup(source)
	reader, readable := src.(sources.AdReader)
	scan, scannable := src.(sources.Scannable)
	if !ok || !readable || !scannable {
		return Checked{}, ErrNotAd
	}
	scope, ok := scan.ScanScope(category)
	if !ok {
		return Checked{}, ErrNotAd
	}
	stored, err := c.Store.ByURL(ctx, source, url)
	if err != nil {
		return Checked{}, fmt.Errorf("stored at %s: %w", url, err)
	}

	out := Checked{Source: source, Category: category, URL: url, Live: true}
	limit := c.Timeout
	if limit <= 0 {
		limit = 8 * time.Second
	}
	rctx, cancel := context.WithTimeout(ctx, limit)
	page, err := reader.ReadAd(rctx, url)
	cancel()
	var it Item
	var gone []Item // stored ones the address no longer shows
	switch {
	case errors.Is(err, sources.ErrGone):
		out.Status = CheckGone
		if len(stored) == 0 {
			return out, nil
		}
		it, gone = stored[0], stored
	case err != nil:
		slog.Warn("check listing: page unavailable", "source", source, "err", err)
		if len(stored) == 0 {
			return Checked{}, ErrUnreachable
		}
		out.Live, it = false, stored[0]
		out.Status = CheckActive
		if !it.Active {
			out.Status = CheckGone
		}
	default:
		it = Item{Listing: page.Listing, Detailed: true}
		out.Status = CheckActive
		if page.Archived {
			out.Status = CheckArchived
		}
		id := it.Listing.ExternalID
		for _, s := range stored {
			if id == "" {
				break // not said which ad this is: nothing to say about them
			}
			if s.Listing.ExternalID != id || page.Archived {
				gone = append(gone, s)
			}
			switch {
			case s.Listing.ExternalID == id:
				it.Listing.Fingerprint = s.Listing.Fingerprint // made of the list's data, as the others'
				it.FirstSeen, it.OnSaleSince, it.PastPrices = s.FirstSeen, s.OnSaleSince, s.PastPrices
				if v := s.Listing.PriceValue; v != nil { // the page may ask another one by now
					it.PastPrices = append(slices.Clone(it.PastPrices), PastPrice{Price: *v, Seen: s.LastSeen})
				}
			case out.Replaced == nil:
				out.Replaced = &Replaced{Title: s.Listing.Title, Price: s.Listing.Price}
			}
		}
	}

	if out.Status != CheckActive {
		// It is not for sale any more: the time since says nothing.
		it.FirstSeen, it.OnSaleSince, it.PastPrices = time.Time{}, time.Time{}, nil
	}

	out.ForSale = cat.Belongs(src, it.Listing)
	x, rated, err := c.rate(ctx, cat, src, scope.Location, it)
	if err != nil {
		return Checked{}, err
	}
	g := gemOf(it, x)
	out.Gem, out.Rated, out.translations, out.item = &g, rated, x.Translations, it
	c.reportGone(ctx, gone)
	return out, nil
}

// Identify is ch, what Check found, with what the ad's identity number says
// and a verdict that goes by it. It asks no site. The number is not kept:
// neither the answer nor an error holds it.
func (c *Checker) Identify(ctx context.Context, ch Checked, number string) (Checked, error) {
	cat, _ := c.Service.Category(ch.Category)
	idf, ok := cat.(Identifier)
	if !ok {
		return ch, nil
	}
	src := c.Sources.Lookup(ch.Source)
	id, l := idf.Identify(src, ch.item.Listing, number)
	id.Conflicts = nonNil(id.Conflicts)
	ch.Identity = &id
	if ch.Gem == nil || id.Generation == "" {
		return ch, nil // nothing the verdict did not know
	}
	scan, ok := src.(sources.Scannable)
	if !ok {
		return ch, nil
	}
	scope, _ := scan.ScanScope(ch.Category)
	it := ch.item
	it.Listing = l
	x, rated, err := c.rate(ctx, cat, src, scope.Location, it)
	if err != nil {
		return Checked{}, err
	}
	g := gemOf(it, x)
	ch.Gem, ch.Rated, ch.translations = &g, rated, x.Translations
	return ch, nil
}

// reportTimeout bounds how long an answer waits for the gone to be reported.
const reportTimeout = 2 * time.Second

// reportGone tells ingest the active ones of items are gone.
func (c *Checker) reportGone(ctx context.Context, items []Item) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), reportTimeout)
	defer cancel()
	for _, s := range items {
		if !s.Active {
			continue
		}
		if err := c.KeepAdPage(ctx, events.AdPageRead{Listing: s.Listing, Gone: true}); err != nil {
			slog.Warn("check listing: report gone", "listing", s.Listing.ExternalID, "err", err)
		}
	}
}

// rate rates it against the stored ads like it; rated is false when there is
// too little to go on, and x then only says what it is.
func (c *Checker) rate(ctx context.Context, cat Category, src sources.Source, location string, it Item) (x Rated, rated bool, err error) {
	it.Active = true // what it is worth, also if it ended
	like, err := c.Store.Like(ctx, location, it.Listing)
	if err != nil {
		return Rated{}, false, fmt.Errorf("similar listings: %w", err)
	}
	items := []Item{it}
	for _, x := range like {
		if x.Listing.ExternalID != it.Listing.ExternalID {
			items = append(items, x)
		}
	}
	if r, ok := cat.Rater(src, items); ok {
		if x, ok := r.Rate(0); ok {
			return x, true, nil
		}
	}
	heading, attrs := cat.Brief(src, it.Listing)
	return Rated{Heading: heading, Attrs: attrs}, false, nil
}

// gemOf is a rated item as List returns it, in English.
func gemOf(it Item, x Rated) Gem {
	l := it.Listing
	g := Gem{
		ExternalID: l.ExternalID, Heading: x.Heading, Title: l.Title, URL: l.URL, ImageURL: l.ImageURL,
		Price: l.Price, PriceDiff: x.PriceDiff, Buy: x.Buy, Score: x.Display, Overall: x.Overall,
		Fields: nonNil(x.Fields), Lines: nonNil(x.Lines), Detailed: it.Detailed,
		Components: nonNil(x.Components), Attrs: x.Attrs,
	}
	if l.PriceValue != nil {
		g.PriceValue = *l.PriceValue
	}
	if !it.LastSeen.IsZero() {
		g.LastSeen = &it.LastSeen
	}
	if g.Attrs == nil {
		g.Attrs = map[string]any{}
	}
	return g
}
