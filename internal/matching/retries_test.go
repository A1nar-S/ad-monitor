package matching

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/A1nar-S/advertisiment-monitoring/internal/events"
	"github.com/A1nar-S/advertisiment-monitoring/internal/sources"
)

// An ad whose page cannot be read is told at once only to searches that do
// not need it; the others wait until it is read, or the tries run out.
func TestRetryAdPages(t *testing.T) {
	src := &enrichingSource{}
	svc, subs := newTestServices(t, src)
	ctx := context.Background()
	alice, aliceDM := user(t, subs, "111")
	search(t, subs, alice, aliceDM, "auto", map[string]any{"gearbox": []any{"Automāts"}})
	search(t, subs, alice, aliceDM, "manual", map[string]any{"gearbox": []any{"Manuāla"}})
	search(t, subs, alice, aliceDM, "cheap", map[string]any{"price": map[string]any{"max": 6000.0}})

	var sent []events.NotificationRequested
	publish := func(_ context.Context, n events.NotificationRequested) error { sent = append(sent, n); return nil }
	// told is who heard since last asked, "!" marking a warning.
	told := func() []string {
		names := []string{}
		for _, n := range sent {
			name := n.SearchName
			if slices.ContainsFunc(n.Listing.Fields, func(f events.Field) bool { return strings.Contains(f.Name, "Nav pārbaudīts") }) {
				name += "!"
			}
			names = append(names, name)
		}
		sent = nil
		slices.Sort(names)
		return names
	}
	handle := func(id string) {
		t.Helper()
		l := events.ListingDiscovered{Source: "ss.com", ExternalID: id, Location: "cars", PriceValue: ptr(5000.0), Attrs: map[string]any{"year": 2015.0}}
		if err := svc.Handle(ctx, l, publish); err != nil {
			t.Fatal(err)
		}
	}
	// due makes the waiting ads due, and tries them.
	due := func() int {
		t.Helper()
		if _, err := svc.pool.Exec(ctx, `UPDATE ad_retries SET next_at = now()`); err != nil {
			t.Fatal(err)
		}
		n, err := svc.RetryAdPages(ctx, publish)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	waiting := func() (n int) {
		t.Helper()
		if err := svc.pool.QueryRow(ctx, `SELECT count(*) FROM ad_retries`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	expect := func(what string, names []string, left int) {
		t.Helper()
		if got, n := told(), waiting(); !slices.Equal(got, names) || n != left {
			t.Errorf("%s: told %v, %d waiting; want %v, %d", what, got, n, names, left)
		}
	}

	// The page fails, then is read: only the search it fits hears.
	src.err = errors.New("timeout")
	handle("1")
	expect("page failed", []string{"cheap"}, 1)
	handle("1") // delivered again
	expect("delivered again", []string{}, 1)
	if n, err := svc.RetryAdPages(ctx, publish); n != 0 || err != nil {
		t.Errorf("tried %d before it was due (err %v)", n, err)
	}
	if due() != 1 {
		t.Error("the due ad was not tried")
	}
	expect("failed again", []string{}, 1)
	src.err = nil
	due()
	expect("read", []string{"auto"}, 0)
	if due() != 0 {
		t.Error("a settled ad was tried again")
	}

	// Removed meanwhile: nobody hears.
	src.err = errors.New("timeout")
	handle("2")
	expect("page failed", []string{"cheap"}, 1)
	src.err = sources.ErrGone
	due()
	expect("removed", []string{}, 0)

	// Never read: after the last try they hear, warned.
	src.err = errors.New("timeout")
	handle("3")
	expect("page failed", []string{"cheap"}, 1)
	for range len(retryAfter) - 1 {
		due()
		expect("failed again", []string{}, 1)
	}
	due()
	expect("last try", []string{"auto!", "manual!"}, 0)

	// The database failing in between loses nothing: the lease runs out.
	handle("4")
	told()
	fail := errors.New("broker down")
	src.err = nil
	if _, err := svc.pool.Exec(ctx, `UPDATE ad_retries SET next_at = now()`); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RetryAdPages(ctx, func(context.Context, events.NotificationRequested) error { return fail }); !errors.Is(err, fail) {
		t.Fatalf("err = %v, want the publish failure", err)
	}
	expect("publish failed", []string{}, 1)
	due()
	expect("after it", []string{"auto"}, 0)

	// An unreadable row is dropped, not tried for ever.
	if _, err := svc.pool.Exec(ctx, `INSERT INTO ad_retries (source, external_id, listing, next_at) VALUES ('ss.com', '5', '[]', now())`); err != nil {
		t.Fatal(err)
	}
	due()
	expect("unreadable", []string{}, 0)
}
