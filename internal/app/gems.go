package app

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/A1nar-S/advertisiment-monitoring/internal/events"
	"github.com/A1nar-S/advertisiment-monitoring/internal/gems"
	"github.com/A1nar-S/advertisiment-monitoring/internal/gems/cars"
	"github.com/A1nar-S/advertisiment-monitoring/internal/listings"
	"github.com/A1nar-S/advertisiment-monitoring/internal/platform/config"
	"github.com/A1nar-S/advertisiment-monitoring/internal/platform/kafka"
	"github.com/A1nar-S/advertisiment-monitoring/internal/scraping"
	"github.com/A1nar-S/advertisiment-monitoring/internal/sources"
	"github.com/A1nar-S/advertisiment-monitoring/internal/web"
)

// Gem scans stop at 2000 pages (ss.com's cars for sale are about 850), and
// the scraper looks for requests every 15 seconds. Every request to a site
// waits its gap plus up to half again, at random.
const (
	gemMaxPages   = 2000
	gemPollEvery  = 15 * time.Second
	requestJitter = 0.5
)

// gemCategories are what the gem finder rates: the one place a category
// is added.
func gemCategories() []gems.Category { return []gems.Category{cars.Category{}} }

// gemStore lets the gems slice read the listings slice through its own
// types; what a scan sees goes to ingest as events.
type gemStore struct{ *listings.Service }

func (s gemStore) Stored(ctx context.Context, source, location string) ([]gems.Item, error) {
	return gemItems(s.StoredIn(ctx, source, location))
}

func (s gemStore) ByURL(ctx context.Context, source, url string) ([]gems.Item, error) {
	return gemItems(s.Service.ByURL(ctx, source, url))
}

// Like: every category so far is cars, which compare by make and model.
func (s gemStore) Like(ctx context.Context, location string, l events.ListingDiscovered) ([]gems.Item, error) {
	carMake, _ := l.Str("make")
	model, _ := l.Str("model")
	if carMake == "" || model == "" {
		return nil, nil
	}
	return gemItems(s.StoredLike(ctx, l.Source, location, carMake, model))
}

func gemItems(rows []listings.StoredAd, err error) ([]gems.Item, error) {
	if err != nil {
		return nil, err
	}
	out := make([]gems.Item, len(rows))
	for i, r := range rows {
		out[i] = gems.Item{
			Listing: r.Listing, Active: r.Active, Detailed: r.Detailed, LastSeen: r.LastSeen,
			FirstSeen: r.FirstSeen, OnSaleSince: r.OnSaleSince,
		}
		for _, p := range r.PastPrices {
			out[i].PastPrices = append(out[i].PastPrices, gems.PastPrice(p))
		}
	}
	return out, nil
}

// runGemScans runs the scans admins request, spacing feed and ad-page
// requests with the regular scraping's throttles, and takes ads that ended
// out of the finder.
func runGemScans(ctx context.Context, svc *gems.Service, store *listings.Service, pub publisher, reg sources.Registry,
	throttles map[string]*scraping.Throttle, cfg config.Scraper, wg *sync.WaitGroup) {
	scanner := &gems.Scanner{
		Service: svc, Store: gemStore{store}, Keep: pub.listing, KeepAdPage: pub.adPage, Sources: reg,
		Wait: func(ctx context.Context, source string) bool {
			if t, ok := throttles[source]; ok {
				return t.Wait(ctx)
			}
			return ctx.Err() == nil
		},
		DetailGap: cfg.GemDetailGap, MaxPages: gemMaxPages, PollEvery: gemPollEvery,
		RerateEvery: cfg.GemRerateEvery, FullEvery: cfg.GemFullEvery,
	}
	wg.Add(2)
	go func() {
		defer wg.Done()
		scanner.Run(ctx)
	}()
	// Whoever finds that an ad ended (a checked listing, an alert, a scan)
	// tells ingest; the finder hears it too, and need not wait for a rating.
	go func() {
		defer wg.Done()
		err := kafka.Consume(ctx, subscription(cfg.Common, "scraper-ended", events.TopicListingDetails),
			func(ctx context.Context, r events.AdPageRead) error {
				if !r.Gone {
					return nil
				}
				return scanner.Ended(ctx, r.Listing.Source, r.Listing.ExternalID)
			})
		if err != nil {
			slog.Error("ended ads", "err", err)
		}
	}()
}

// gemSources maps each source that can be scanned to the categories it
// can be scanned for, for the web.
func gemSources(reg sources.Registry, svc *gems.Service) []web.GemSource {
	var out []web.GemSource
	for _, n := range reg.Names() {
		sc, ok := reg.Lookup(n).(sources.Scannable)
		if !ok {
			continue
		}
		var cats []string
		for _, c := range svc.Categories() {
			if _, ok := sc.ScanScope(c.ID()); ok {
				cats = append(cats, c.ID())
			}
		}
		if len(cats) > 0 {
			out = append(out, web.GemSource{ID: n, Name: n, Categories: cats})
		}
	}
	return out
}
