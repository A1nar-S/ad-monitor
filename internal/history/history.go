// Package history is the slice that asks foreign vehicle registers what they
// know of a car: when it was seen there and with what mileage. Someone signed
// in asks for one car at a time; nothing here is asked by the program itself.
//
// A VIN or plate identifies someone's car. It goes to the register asked and
// nowhere else: not to a log, an error or, but for its hash, the database.
//
// Schema lives in migrations/ (goose), queries in queries/ and the typed code
// in historydb/ is generated from both by sqlc: run `go generate ./...`.
package history

//go:generate go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1 generate

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/A1nar-S/advertisiment-monitoring/internal/deals/vin"
	"github.com/A1nar-S/advertisiment-monitoring/internal/history/historydb"
	"github.com/A1nar-S/advertisiment-monitoring/internal/platform/db"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// HistoryProvider is one register.
type HistoryProvider interface {
	Source() string // "rdw"
	// Handles reports whether it can be asked for such a number.
	Handles(n vin.Number) bool
	// Lookup asks for one vehicle: ErrNotFound when the register does not
	// have it. No error may hold the number.
	Lookup(ctx context.Context, n vin.Number) (Report, error)
}

var (
	// ErrNotFound: never registered there, or the register has no data. It
	// says nothing good of a car.
	ErrNotFound = errors.New("not in the register")
	// ErrNoProvider: no register can be asked for this number.
	ErrNoProvider = errors.New("no register to ask for this number")
	// ErrBusy: another lookup is running.
	ErrBusy = errors.New("another lookup is running")
	// ErrDailyLimit: the user asked as often as allowed today.
	ErrDailyLimit = errors.New("daily limit of lookups reached")
)

// Report statuses.
const (
	Found       = "found"
	NotFound    = "not_found"
	Unavailable = "unavailable" // the register did not answer
)

// Report is what a register said of a vehicle, or that it said nothing.
type Report struct {
	Source string    `json:"source"`
	Status string    `json:"status"`
	Asked  time.Time `json:"asked"`
	// Vehicle is its make and model as registered, to see it is the same one.
	Vehicle    string `json:"vehicle,omitempty"`
	Registered string `json:"registered,omitempty"` // first registered anywhere: "2011-07-14"
	// Readings are the mileages recorded, the newest first.
	Readings []Reading `json:"readings"`
	// Odometer is a register's own judgement of its readings when it does
	// not publish them, OdometerYear the year of the last.
	Odometer     string `json:"odometer,omitempty"`
	OdometerYear int    `json:"odometerYear,omitempty"`
}

// Judgements of an odometer.
const (
	Logical   = "logical"
	Illogical = "illogical"  // a reading lower than one before it
	NoVerdict = "no_verdict" // too few readings, or not reliable ones
)

// Reading is a mileage recorded on a date.
type Reading struct {
	Date string `json:"date"` // "2021-01-07"
	Km   int    `json:"km"`
	// Higher: more than the ad says the car has now (Against).
	Higher bool `json:"higher,omitempty"`
}

// rounding: registers and sellers round to the thousand.
const rounding = 1000

// Against is r with the readings marked that are higher than an ad's
// mileage; 0 = the ad gives none.
func (r Report) Against(km float64) Report {
	r.Readings = slices.Clone(r.Readings)
	for i, x := range r.Readings {
		r.Readings[i].Higher = km > 0 && float64(x.Km) >= km+rounding
	}
	return r
}

const (
	// keepFor is how long an answer is used again, "not found" too.
	keepFor = 30 * 24 * time.Hour
	// askTimeout bounds one register's answer; the API gives a request 10 s.
	askTimeout = 8 * time.Second
	// maxAnswer is much more than one vehicle takes.
	maxAnswer = 1 << 20
)

// Service asks the registers it was given.
type Service struct {
	q         *historydb.Queries
	pool      *pgxpool.Pool
	providers []HistoryProvider
	perDay    int
	slot      chan struct{} // one lookup at a time, whoever asks
	now       func() time.Time
}

// NewService: perDay is how many lookups a user may make in a day; with 0
// there are none.
func NewService(pool *pgxpool.Pool, perDay int, providers ...HistoryProvider) *Service {
	return &Service{q: historydb.New(pool), pool: pool, providers: providers, perDay: perDay, slot: make(chan struct{}, 1), now: time.Now}
}

// Migrate applies the slice's migrations.
func (s *Service) Migrate(ctx context.Context) error {
	fsys, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		return err
	}
	return db.Migrate(ctx, s.pool, "history", fsys)
}

// Sources names the registers that can be asked for n.
func (s *Service) Sources(n vin.Number) []string {
	out := []string{}
	for _, p := range s.handling(n) {
		out = append(out, p.Source())
	}
	return out
}

func (s *Service) handling(n vin.Number) []HistoryProvider {
	var out []HistoryProvider
	for _, p := range s.providers {
		if s.perDay > 0 && p.Handles(n) {
			out = append(out, p)
		}
	}
	return out
}

// Lookup asks the registers for n on behalf of user. An answer of the last 30
// days is used again and does not count; a register that did not answer is
// reported as Unavailable and counts, as it may have counted it too.
func (s *Service) Lookup(ctx context.Context, user int64, n vin.Number) ([]Report, error) {
	providers := s.handling(n)
	if len(providers) == 0 {
		return nil, ErrNoProvider
	}
	reports := make([]Report, len(providers))
	var ask []int
	for i, p := range providers {
		r, ok, err := s.kept(ctx, p, n)
		if err != nil {
			return nil, err
		}
		if reports[i] = r; !ok {
			ask = append(ask, i)
		}
	}
	if len(ask) == 0 {
		return reports, nil
	}

	select {
	case s.slot <- struct{}{}:
		defer func() { <-s.slot }()
	default:
		return nil, ErrBusy
	}
	now := s.now().UTC()
	counted, err := s.q.CountLookup(ctx, historydb.CountLookupParams{UserID: user, Day: date(now), PerDay: int32(s.perDay)})
	if err != nil {
		return nil, fmt.Errorf("count lookup: %w", err)
	}
	if counted == 0 {
		return nil, ErrDailyLimit
	}
	for _, i := range ask {
		reports[i] = s.ask(ctx, providers[i], n, now)
	}
	return reports, nil
}

// kept is a register's answer about n if it was asked lately.
func (s *Service) kept(ctx context.Context, p HistoryProvider, n vin.Number) (Report, bool, error) {
	raw, err := s.q.Report(ctx, historydb.ReportParams{Source: p.Source(), Vehicle: key(n), Since: stamp(s.now().Add(-keepFor))})
	if errors.Is(err, pgx.ErrNoRows) {
		return Report{}, false, nil
	}
	if err != nil {
		return Report{}, false, fmt.Errorf("kept report: %w", err)
	}
	var r Report
	if err := json.Unmarshal(raw, &r); err != nil {
		return Report{}, false, fmt.Errorf("kept report: %w", err)
	}
	return r, true, nil
}

// ask asks one register and keeps what it says.
func (s *Service) ask(ctx context.Context, p HistoryProvider, n vin.Number, now time.Time) Report {
	actx, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()
	r, err := p.Lookup(actx, n)
	switch {
	case errors.Is(err, ErrNotFound):
		r = Report{Status: NotFound}
	case err != nil:
		slog.Warn("vehicle history: register unavailable", "source", p.Source(), "err", err)
		r = Report{Status: Unavailable}
	default:
		r.Status = Found
	}
	r.Source, r.Asked = p.Source(), now.Truncate(time.Second)
	if r.Readings == nil {
		r.Readings = []Reading{}
	}
	if r.Status != Unavailable {
		s.keep(ctx, r, n, now)
	}
	return r
}

// keep saves r and drops what is too old to be used. The answer is there
// either way, so a failure is only logged.
func (s *Service) keep(ctx context.Context, r Report, n vin.Number, now time.Time) {
	raw, err := json.Marshal(r)
	if err == nil {
		err = errors.Join(
			s.q.SaveReport(ctx, historydb.SaveReportParams{Source: r.Source, Vehicle: key(n), Report: raw, AskedAt: stamp(now)}),
			s.q.ForgetReports(ctx, stamp(now.Add(-keepFor))),
			s.q.ForgetUse(ctx, date(now)),
		)
	}
	if err != nil {
		slog.Warn("vehicle history: keep report", "source", r.Source, "err", err)
	}
}

func key(n vin.Number) []byte {
	h := sha256.Sum256([]byte(n.Kind + ":" + n.Value))
	return h[:]
}

func stamp(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }
func date(t time.Time) pgtype.Date         { return pgtype.Date{Time: t, Valid: true} }

// client asks the registers. It follows no redirect: that would take the
// number, and a key, to an address nobody checked.
func client() *http.Client {
	return &http.Client{Timeout: askTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// getJSON reads a register's answer at address into v. Its errors leave the
// address out, as the number is in it.
func getJSON(ctx context.Context, c *http.Client, address string, header http.Header, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return errors.New("bad address of a register")
	}
	req.Header = header
	res, err := c.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // ue itself says the address
		}
		return err
	}
	defer func() { _ = res.Body.Close() }()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return ErrNotFound
	default:
		return fmt.Errorf("status %d", res.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, maxAnswer)).Decode(v); err != nil {
		return errors.New("an answer that is not the expected JSON")
	}
	return nil
}
