package matching

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/A1nar-S/advertisiment-monitoring/internal/events"
	"github.com/A1nar-S/advertisiment-monitoring/internal/matching/matchingdb"
)

// An ad whose page could not be read is left waiting for it, for the
// searches that filter on what only the page has: told unchecked, they
// would hear of ads they filter out (another city's). It is tried again
// after each of retryAfter, about an hour in all; past the last one they
// are told, flagged, rather than never. A search made meanwhile hears of it
// too.
var retryAfter = []time.Duration{time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 20 * time.Minute, 30 * time.Minute}

// retryLease is longer than one attempt can take.
const retryLease = 10 * time.Minute

// planRetry leaves l waiting for its page.
func (s *Service) planRetry(ctx context.Context, l events.ListingDiscovered) error {
	raw, err := json.Marshal(l)
	if err != nil {
		return err
	}
	err = s.q.PlanRetry(ctx, matchingdb.PlanRetryParams{
		Source: l.Source, ExternalID: l.ExternalID, Listing: raw, WaitSeconds: retryAfter[0].Seconds(),
	})
	if err != nil {
		return fmt.Errorf("plan retry of %s/%s: %w", l.Source, l.ExternalID, err)
	}
	return nil
}

// RetryAdPages tries the waiting ads that are due once more, handing what
// comes of it to publish as Handle does, and returns how many it tried.
func (s *Service) RetryAdPages(ctx context.Context, publish func(context.Context, events.NotificationRequested) error) (int, error) {
	for n := 0; ; n++ {
		r, err := s.q.ClaimRetry(ctx, retryLease.Seconds())
		if errors.Is(err, pgx.ErrNoRows) {
			return n, nil
		}
		if err != nil {
			return n, fmt.Errorf("claim retry: %w", err)
		}
		if err := s.retry(ctx, r, publish); err != nil {
			return n, err // the lease runs out, and it is tried again
		}
	}
}

func (s *Service) retry(ctx context.Context, r matchingdb.AdRetry, publish func(context.Context, events.NotificationRequested) error) error {
	done := matchingdb.DeleteRetryParams{Source: r.Source, ExternalID: r.ExternalID}
	var l events.ListingDiscovered
	if err := json.Unmarshal(r.Listing, &l); err != nil {
		slog.Error("bad waiting listing, dropping", "source", r.Source, "id", r.ExternalID, "err", err)
		return s.q.DeleteRetry(ctx, done)
	}
	last := int(r.Attempts) >= len(retryAfter)
	ns, waiting, err := s.match(ctx, l, last)
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err() // shutting down is no answer from the site
	}
	if err := s.send(ctx, ns, publish); err != nil {
		return err
	}
	matcherNotifications.WithLabelValues(l.Source).Add(float64(len(ns)))
	slog.Info("waiting listing tried again", "listing", l.ExternalID, "attempt", r.Attempts, "waiting", waiting, "notifications", len(ns))
	if waiting {
		return s.q.PostponeRetry(ctx, matchingdb.PostponeRetryParams{
			Source: r.Source, ExternalID: r.ExternalID, WaitSeconds: retryAfter[r.Attempts].Seconds(),
		})
	}
	return s.q.DeleteRetry(ctx, done)
}
