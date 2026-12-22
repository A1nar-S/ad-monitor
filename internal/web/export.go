package web

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/A1nar-S/advertisiment-monitoring/internal/gems"
	"github.com/A1nar-S/advertisiment-monitoring/internal/subscriptions"
)

const (
	// Exports read hundreds of rows each. Those not signed in cannot be told
	// apart, so together get exportBurst at once and one more per exportEvery:
	// enough for a whole category in one go.
	exportBurst = 20
	exportEvery = 3 * time.Second
)

// exportLimiter lets the guests' exports through at that rate.
type exportLimiter struct {
	mu   sync.Mutex
	used float64 // of exportBurst, as of at
	at   time.Time
}

// allow counts an export if one may be made now; otherwise it says how long
// until one may.
func (l *exportLimiter) allow(now time.Time) (wait time.Duration, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if passed := now.Sub(l.at); passed > 0 {
		l.used = max(0, l.used-float64(passed)/float64(exportEvery))
		l.at = now
	}
	if over := l.used + 1 - exportBurst; over > 0 {
		return time.Duration(over * float64(exportEvery)), false
	}
	l.used++
	return 0, true
}

// exportGems gives many gems in one answer, for programs: listGems' filters,
// ?limit= (200, at most 500), ?cursor= (the last answer's next_cursor) and
// ?text=1 (the ads' texts too). It reads the database only, never a site.
// Its order is fixed, so it has no sort or page; a parameter it does not
// know is an error, as a filter misspelt would give everything.
func (s *server) exportGems(w http.ResponseWriter, r *http.Request, o subscriptions.Owner) {
	v := r.URL.Query()
	source, cat, ok := s.gemTarget(w, v)
	if !ok {
		return
	}
	p := gemParams{v: v}
	q := gems.ExportQuery{
		Query: p.filters(cat.Spec()), Limit: gems.DefaultExportLimit, Cursor: p.get("cursor"), WithText: p.flag("text"),
	}
	if p.get("limit") != "" {
		q.Limit = int(p.num("limit"))
	}
	for k := range v {
		if !p.read[k] && !slices.Contains([]string{"source", "category", "lang"}, k) {
			p.bad = "unknown parameter " + strconv.Quote(k)
		}
	}
	if p.bad != "" {
		writeError(w, http.StatusBadRequest, p.bad)
		return
	}
	if o.UserID == 0 {
		if wait, ok := s.exports.allow(time.Now()); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(int(wait/time.Second)+1))
			writeError(w, http.StatusTooManyRequests, "Too many exports at once; try again in a few seconds.")
			return
		}
	}
	out, err := s.Gems.Export(r.Context(), source, cat.ID(), q)
	if errors.Is(err, gems.ErrBadQuery) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if s.fail(w, err) {
		return
	}
	writeJSON(w, http.StatusOK, out)
}
