package history

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/A1nar-S/advertisiment-monitoring/internal/deals/vin"
)

// The registers' answers are saved ones, after their documentation, of cars
// that do not exist. Nothing here asks a register.

const (
	aVIN   = "WAUZZZ4FZBN000001"
	aPlate = "16KTR5"
)

func number(t *testing.T, s string) vin.Number {
	t.Helper()
	n, problem := vin.Read(s)
	if problem != "" {
		t.Fatalf("%s: %s", s, problem)
	}
	return n
}

// answers serves one answer and remembers the request.
func answers(t *testing.T, status int, body string) (base string, got *http.Request) {
	t.Helper()
	got = &http.Request{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*got = *r
		if status == http.StatusFound {
			w.Header().Set("Location", "/elsewhere")
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv.URL, got
}

func saved(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSynsbasen(t *testing.T) {
	base, got := answers(t, http.StatusOK, saved(t, "synsbasen.json"))
	r, err := (&synsbasen{client(), base, "test-key"}).Lookup(context.Background(), number(t, aVIN))
	want := Report{Vehicle: "AUDI A6", Registered: "2011-07-14", Readings: []Reading{{Date: "2021-07-07", Km: 371000}, {Date: "2017-06-30", Km: 255000}}}
	if err != nil || !reflect.DeepEqual(r, want) {
		t.Errorf("report = %+v, %v; want %+v", r, err, want)
	}
	if got.URL.Path != "/vehicles/vin/"+aVIN || got.Header.Get("Authorization") != "Bearer test-key" {
		t.Errorf("asked %s with %q", got.URL, got.Header.Get("Authorization"))
	}

	// Without the inspections there is still the last mileage.
	base, _ = answers(t, http.StatusOK, `{"data":{"brand_and_model":"AUDI A6","mileage":371000,"last_inspection_date":"2021-07-07"}}`)
	r, err = (&synsbasen{client(), base, "k"}).Lookup(context.Background(), number(t, aVIN))
	if err != nil || len(r.Readings) != 1 || r.Readings[0] != (Reading{Date: "2021-07-07", Km: 371000}) {
		t.Errorf("without inspections: %+v, %v", r, err)
	}
}

func TestRDW(t *testing.T) {
	base, got := answers(t, http.StatusOK, saved(t, "rdw.json"))
	p := &rdw{client(), base}
	r, err := p.Lookup(context.Background(), number(t, aPlate))
	want := Report{Vehicle: "AUDI A6 AVANT", Registered: "2011-07-14", Odometer: Illogical, OdometerYear: 2022}
	if err != nil || !reflect.DeepEqual(r, want) {
		t.Errorf("report = %+v, %v; want %+v", r, err, want)
	}
	if got.URL.Query().Get("kenteken") != aPlate || got.Header.Get("Authorization") != "" {
		t.Errorf("asked %s", got.URL)
	}
	for body, odometer := range map[string]string{`[{"tellerstandoordeel":"Logisch"}]`: Logical, `[{"tellerstandoordeel":"Geen oordeel"}]`: NoVerdict, `[{}]`: NoVerdict} {
		base, _ := answers(t, http.StatusOK, body)
		if r, err := (&rdw{client(), base}).Lookup(context.Background(), number(t, aPlate)); err != nil || r.Odometer != odometer {
			t.Errorf("%s: %+v, %v", body, r, err)
		}
	}
}

func TestHandles(t *testing.T) {
	for in, want := range map[string][2]bool{aVIN: {true, false}, aPlate: {false, true}, "AB1234": {}, "ABC123": {}} {
		n := number(t, in)
		if got := [2]bool{Synsbasen("k").Handles(n), RDW().Handles(n)}; got != want {
			t.Errorf("%s: Synsbasen, RDW = %v, want %v", in, got, want)
		}
	}
}

// Whatever goes wrong, the error does not say whose car was looked up.
func TestErrorsHoldNoNumber(t *testing.T) {
	for _, tt := range []struct {
		status   int
		body     string
		notFound bool
	}{
		{http.StatusNotFound, "", true}, {http.StatusUnauthorized, "", false}, {http.StatusTooManyRequests, "", false},
		{http.StatusInternalServerError, "", false}, {http.StatusFound, "", false}, {http.StatusOK, "<html>", false}, {0, "", false},
	} {
		base := "http://127.0.0.1:1" // nobody answers
		if tt.status != 0 {
			base, _ = answers(t, tt.status, tt.body)
		}
		for _, p := range []HistoryProvider{&synsbasen{client(), base, "secret-key"}, &rdw{client(), base}} {
			n := number(t, aVIN)
			if !p.Handles(n) {
				n = number(t, aPlate)
			}
			_, err := p.Lookup(context.Background(), n)
			if err == nil || errors.Is(err, ErrNotFound) != tt.notFound {
				t.Errorf("%s, status %d: %v", p.Source(), tt.status, err)
				continue
			}
			for _, secret := range []string{aVIN, aPlate, "secret-key", "/vehicles"} {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("%s, status %d: the error holds %q: %v", p.Source(), tt.status, secret, err)
				}
			}
		}
	}
	for _, body := range []string{`[]`, `{"data":{}}`} {
		base, _ := answers(t, http.StatusOK, body)
		var p HistoryProvider = &rdw{client(), base}
		n := number(t, aPlate)
		if body[0] == '{' {
			p, n = &synsbasen{client(), base, "k"}, number(t, aVIN)
		}
		if _, err := p.Lookup(context.Background(), n); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v, want ErrNotFound", body, err)
		}
	}
}

func TestAgainst(t *testing.T) {
	r := Report{Readings: []Reading{{Km: 371000}, {Km: 337900}, {Km: 255000}}}
	higher := func(r Report) (out []bool) {
		for _, x := range r.Readings {
			out = append(out, x.Higher)
		}
		return out
	}
	// 337 900 against "337 000" is rounding, not a clocked car.
	if got := higher(r.Against(337000)); !reflect.DeepEqual(got, []bool{true, false, false}) {
		t.Errorf("higher = %v", got)
	}
	if got := higher(r.Against(0)); !reflect.DeepEqual(got, []bool{false, false, false}) {
		t.Errorf("an ad without a mileage: %v", got)
	}
	if r.Readings[0].Higher {
		t.Error("the report itself changed")
	}
}

// register is a provider that answers what it is told to.
type register struct {
	calls   int
	err     error
	waiting chan struct{} // told when asked, if not nil
	answer  chan struct{} // waited for then
}

func (*register) Source() string            { return "test" }
func (*register) Handles(n vin.Number) bool { return n.Kind == vin.VIN }
func (p *register) Lookup(context.Context, vin.Number) (Report, error) {
	p.calls++
	if p.waiting != nil {
		p.waiting <- struct{}{}
		<-p.answer
	}
	return Report{Vehicle: "AUDI A6", Readings: []Reading{{Date: "2021-07-07", Km: 371000}}}, p.err
}

// Needs a real Postgres: TEST_DATABASE_URL=postgres://... go test ./internal/history
func newTestService(t *testing.T, perDay int, p HistoryProvider) *Service {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx, `DROP TABLE IF EXISTS history_reports, history_use, history_migrations`); err != nil {
		t.Fatal(err)
	}
	svc := NewService(pool, perDay, p)
	for range 2 { // the second run proves migrations are idempotent
		if err := svc.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	return svc
}

func TestLookup(t *testing.T) {
	p := &register{}
	svc := newTestService(t, 2, p)
	now := time.Date(2026, 12, 1, 23, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return now }
	var logged bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	ask := func(user int64, s, status string, calls int, want error) {
		t.Helper()
		got, err := svc.Lookup(context.Background(), user, number(t, s))
		if !errors.Is(err, want) || p.calls != calls {
			t.Fatalf("err = %v after %d calls, want %v after %d", err, p.calls, want, calls)
		}
		if want == nil && (len(got) != 1 || got[0].Status != status || got[0].Source != "test" || got[0].Asked.IsZero() || got[0].Readings == nil) {
			t.Fatalf("reports = %+v, want one %s", got, status)
		}
	}
	const other, third = "WAUZZZ4FZBN000002", "WAUZZZ4FZBN000003"

	ask(1, aVIN, Found, 1, nil)
	ask(1, aVIN, Found, 1, nil) // kept
	ask(2, aVIN, Found, 1, nil) // for everyone, and not counted
	p.err = ErrNotFound
	ask(1, other, NotFound, 2, nil)
	ask(1, other, NotFound, 2, nil) // kept too
	ask(1, third, "", 2, ErrDailyLimit)
	ask(1, aVIN, Found, 2, nil) // what is kept can still be had
	p.err = errors.New("status 500")
	ask(2, third, Unavailable, 3, nil)
	p.err = nil
	ask(2, third, Found, 4, nil) // asked again: no answer is not kept
	ask(2, "WAUZZZ4FZBN000004", "", 4, ErrDailyLimit)
	ask(1, aPlate, "", 4, ErrNoProvider)

	now = now.Add(2 * time.Hour) // tomorrow
	ask(1, "WAUZZZ4FZBN000004", Found, 5, nil)
	now = now.Add(keepFor - time.Hour)
	ask(1, aVIN, Found, 6, nil) // its answer is too old
	var reports, uses int
	if err := svc.pool.QueryRow(context.Background(), `SELECT (SELECT count(*) FROM history_reports), (SELECT count(*) FROM history_use)`).Scan(&reports, &uses); err != nil {
		t.Fatal(err)
	}
	if reports != 2 || uses != 1 {
		t.Errorf("%d reports and %d days kept, want the old ones gone: 2 and 1", reports, uses)
	}

	// Neither the log nor the tables say which cars were looked up.
	var dump string
	if err := svc.pool.QueryRow(context.Background(), `SELECT string_agg(r::text, ' ') FROM history_reports r`).Scan(&dump); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logged.String(), "register unavailable") || strings.Contains(strings.ToUpper(logged.String()+dump), "WAUZZZ") {
		t.Errorf("log %q, tables %q", logged.String(), dump)
	}
}

func TestOneAtATime(t *testing.T) {
	p := &register{waiting: make(chan struct{}), answer: make(chan struct{})}
	svc := newTestService(t, 5, p)
	done := make(chan error)
	go func() {
		_, err := svc.Lookup(context.Background(), 1, vin.Number{Kind: vin.VIN, Value: aVIN})
		done <- err
	}()
	<-p.waiting
	if _, err := svc.Lookup(context.Background(), 2, number(t, "WAUZZZ4FZBN000002")); !errors.Is(err, ErrBusy) {
		t.Errorf("a second lookup meanwhile: %v, want ErrBusy", err)
	}
	p.answer <- struct{}{}
	if err := <-done; err != nil {
		t.Error(err)
	}
	if off := NewService(svc.pool, 0, p); len(off.Sources(number(t, aVIN))) != 0 {
		t.Error("a limit of 0 does not turn lookups off")
	}
}
