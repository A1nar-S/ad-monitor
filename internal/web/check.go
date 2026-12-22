package web

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/A1nar-S/advertisiment-monitoring/internal/gems"
	"github.com/A1nar-S/advertisiment-monitoring/internal/subscriptions"
)

// GemCheck rates one listing given its address, reading its page now.
type GemCheck interface {
	Address(raw string) (url, source, category string, err error)
	Check(ctx context.Context, url, source, category string) (gems.Checked, error)
	// Identify adds what the car's VIN or plate says; it asks no site.
	Identify(ctx context.Context, c gems.Checked, number string) (gems.Checked, error)
}

const (
	// maxCheckURL is longer than any listing's address.
	maxCheckURL = 500
	// Each check is a request to someone else's site: one a user per
	// checkGap, one a site per checkSiteGap. Those not signed in cannot be
	// told apart, so together count as one user.
	checkGap      = 3 * time.Second
	checkSiteGap  = 2 * time.Second
	checkGuestGap = 10 * time.Second
	// A check is kept this long, so a shared or reloaded link, or another
	// language, asks the site once.
	checkKeep = 5 * time.Minute
	checkKept = 500
)

// checkLimiter spaces the checks.
type checkLimiter struct {
	mu     sync.Mutex
	byUser map[int64]time.Time // 0 = guests
	bySite map[string]time.Time
}

// allow reports whether user may check an ad of source now, and if so
// counts it.
func (l *checkLimiter) allow(user int64, source string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.byUser == nil {
		l.byUser, l.bySite = map[int64]time.Time{}, map[string]time.Time{}
	}
	gap := checkGap
	if user == 0 {
		gap = checkGuestGap
	}
	if t, seen := l.byUser[user]; seen && now.Sub(t) < gap {
		return false
	}
	if t, seen := l.bySite[source]; seen && now.Sub(t) < checkSiteGap {
		return false
	}
	l.byUser[user], l.bySite[source] = now, now
	return true
}

// checkCache keeps what checks found for a while.
type checkCache struct {
	mu   sync.Mutex
	kept map[string]keptCheck // by address
}

type keptCheck struct {
	at time.Time
	c  gems.Checked
}

func (c *checkCache) get(url string, now time.Time) (gems.Checked, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	k, ok := c.kept[url]
	return k.c, ok && now.Sub(k.at) < checkKeep
}

func (c *checkCache) put(url string, v gems.Checked, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.kept) >= checkKept {
		for k, x := range c.kept {
			if now.Sub(x.at) >= checkKeep {
				delete(c.kept, k)
			}
		}
	}
	if c.kept == nil || len(c.kept) >= checkKept {
		c.kept = map[string]keptCheck{}
	}
	c.kept[url] = keptCheck{now, v}
}

// checkGem: ?url= (a listing's address, as copied from the site) &lang=.
func (s *server) checkGem(w http.ResponseWriter, r *http.Request, o subscriptions.Owner) {
	if c, ok := s.check(w, r, o, r.URL.Query().Get("url")); ok {
		writeJSON(w, http.StatusOK, c.In(checkLang(r.URL.Query().Get("lang"))))
	}
}

func checkLang(lang string) string {
	if !langCode.MatchString(lang) {
		return ""
	}
	return lang
}

// check is what is known of the listing at raw, asking its site if that was
// not done lately. When ok is false it has answered.
func (s *server) check(w http.ResponseWriter, r *http.Request, o subscriptions.Owner, raw string) (c gems.Checked, ok bool) {
	if raw == "" || len(raw) > maxCheckURL {
		writeError(w, http.StatusBadRequest, "url must be a listing's address")
		return
	}
	url, source, category, err := s.GemCheck.Address(raw)
	if errors.Is(err, gems.ErrNotAd) {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if s.fail(w, err) {
		return
	}
	if c, ok := s.checks.get(url, time.Now()); ok {
		return c, true
	}
	if !s.checking.allow(o.UserID, source, time.Now()) {
		writeError(w, http.StatusTooManyRequests, "Wait a few seconds before checking another listing.")
		return
	}
	c, err = s.GemCheck.Check(r.Context(), url, source, category)
	if errors.Is(err, gems.ErrUnreachable) {
		writeError(w, http.StatusBadGateway, source+" didn't answer; try again in a moment.")
		return
	}
	if s.fail(w, err) {
		return
	}
	if c.Live { // one the site did not answer for is asked again
		s.checks.put(url, c, time.Now())
	}
	return c, true
}
