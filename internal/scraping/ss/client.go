package ss

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/A1nar-S/advertisiment-monitoring/internal/events"
	"github.com/A1nar-S/advertisiment-monitoring/internal/platform/metrics"
)

const (
	userAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0 Safari/537.36"
)

// StatusError is returned for HTTP responses >= 400. The scraper uses the
// code to decide whether to back off (429, 403, 5xx).
type StatusError struct {
	URL  string
	Code int
}

func (e *StatusError) Error() string { return fmt.Sprintf("fetch %s: status %d", e.URL, e.Code) }

// Client fetches and parses ss.com pages.
type Client struct {
	http *http.Client
	base string

	// gap spaces out requests the client throttles itself: ad pages and
	// codebook builds. Feed pages are paced by the scraper's runner.
	gap     time.Duration
	mu      sync.Mutex
	lastReq time.Time

	// retryWait is the pause before a failed request is made again, three
	// times as long before the last one; tests shorten it.
	retryWait time.Duration
}

func NewClient(timeout time.Duration) *Client {
	return &Client{http: &http.Client{Timeout: timeout}, base: baseURL, retryWait: time.Second}
}

// WithBaseURL points the client at another host (a local fake in tests).
func (c *Client) WithBaseURL(u string) *Client {
	c.base = strings.TrimRight(u, "/")
	return c
}

// FeedURL builds the URL of one page of a feed. A feed is SS.com's own
// category path below /lv/, e.g. "real-estate/flats/riga/centre/hand_over" or
// "transport/cars/audi/a4".
func FeedURL(feed string, page int) string { return feedURL(baseURL, feed, page) }

func feedURL(base, feed string, page int) string {
	u := base + "/lv/" + strings.Trim(feed, "/") + "/"
	if page > 1 {
		u += fmt.Sprintf("page%d.html", page)
	}
	return u
}

// FetchFeed GETs one page of a feed and parses it. Feed pages list the newest
// (or most recently refreshed) ads first, 30 per page.
func (c *Client) FetchFeed(ctx context.Context, feed string, page int) ([]events.ListingDiscovered, error) {
	body, err := c.get(ctx, feedURL(c.base, feed, page))
	if err != nil {
		return nil, err
	}
	ads, err := Parse(bytes.NewReader(body), time.Now())
	deal := parseFeed(feed).deal
	for i := range ads {
		ads[i].Fingerprint = fingerprint(ads[i], deal)
	}
	return ads, err
}

// WithGap makes the client wait at least gap between the requests it
// throttles itself (ad pages, codebook builds).
func (c *Client) WithGap(gap time.Duration) *Client {
	c.gap = gap
	return c
}

func (c *Client) withGap(gap time.Duration) *Client {
	if gap > c.gap {
		c.gap = gap
	}
	return c
}

// throttle waits until gap has passed since the previous throttled request.
func (c *Client) throttle(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if wait := c.gap - time.Since(c.lastReq); wait > 0 {
		t := time.NewTimer(wait)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
	c.lastReq = time.Now()
	return nil
}

// maxPage caps a page read; ss.com pages are well under 1 MB.
const maxPage = 4 << 20

// getTries is how often get asks for a page before it gives up.
const getTries = 3

// get GETs url, throttled by gap when one is set. A request that timed out,
// broke off or met a broken server is made again: the site does that now
// and then. One it refused (403, 429, 503) is not: the caller backs off.
func (c *Client) get(ctx context.Context, url string) ([]byte, error) {
	wait := c.retryWait
	for try := 1; ; try++ {
		body, err := c.getOnce(ctx, url)
		if err == nil || try == getTries || ctx.Err() != nil || !retryable(err) {
			return body, err
		}
		slog.Debug("request failed, trying again", "url", url, "try", try, "err", err)
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil, err
		case <-t.C:
		}
		wait *= 3
	}
}

// retryable: the failure is likely a passing one, not an answer.
func retryable(err error) bool {
	var se *StatusError
	if !errors.As(err, &se) {
		return true // no (whole) answer
	}
	return se.Code == http.StatusInternalServerError || se.Code == http.StatusBadGateway || se.Code == http.StatusGatewayTimeout
}

func (c *Client) getOnce(ctx context.Context, url string) ([]byte, error) {
	if c.gap > 0 {
		if err := c.throttle(ctx); err != nil {
			return nil, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept-Language", "lv,en;q=0.8")

	resp, err := c.http.Do(req)
	if err != nil {
		metrics.SiteRequestFailed(Source)
		return nil, fmt.Errorf("fetch %s: %w", url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	metrics.SiteRequest(Source, resp.StatusCode)

	if resp.StatusCode >= 400 {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil, &StatusError{URL: url, Code: resp.StatusCode}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPage))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", url, err)
	}
	return body, nil
}

// Name implements sources.Source.
func (c *Client) Name() string { return Source }

// HTTPStatus lets the scraper tell "the site is pushing back" from other errors.
func (e *StatusError) HTTPStatus() int { return e.Code }
