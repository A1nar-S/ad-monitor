package web

import (
	"context"
	"errors"
	"net/http"

	"github.com/A1nar-S/advertisiment-monitoring/internal/deals/vin"
	"github.com/A1nar-S/advertisiment-monitoring/internal/gems"
	"github.com/A1nar-S/advertisiment-monitoring/internal/history"
	"github.com/A1nar-S/advertisiment-monitoring/internal/subscriptions"
)

// A VIN or plate comes in a request's body only: an address ends up in
// logs and in the browser's history.

// History asks foreign vehicle registers about a car.
type History interface {
	Sources(n vin.Number) []string
	Lookup(ctx context.Context, user int64, n vin.Number) ([]history.Report, error)
}

// maxNumber is longer than any VIN or plate, with spaces.
const maxNumber = 40

// checkNumber is checkGem with the car's VIN or plate: {url, number, lang}.
// It is decoded here, so guests may too; registers says which ones lookUpHistory
// can ask for it.
func (s *server) checkNumber(w http.ResponseWriter, r *http.Request, o subscriptions.Owner) {
	var b struct {
		URL    string `json:"url"`
		Number string `json:"number"`
		Lang   string `json:"lang"`
	}
	if !decode(w, r, &b) {
		return
	}
	if len(b.Number) > maxNumber {
		writeError(w, http.StatusBadRequest, "number must be a VIN or a plate")
		return
	}
	c, ok := s.check(w, r, o, b.URL)
	if !ok {
		return
	}
	c, err := s.GemCheck.Identify(r.Context(), c, b.Number)
	if s.fail(w, err) {
		return
	}
	registers := []string{}
	if n, problem := vin.Read(b.Number); problem == "" && s.History != nil {
		registers = s.History.Sources(n)
	}
	writeJSON(w, http.StatusOK, struct {
		gems.Checked
		Registers []string `json:"registers"`
	}{c.In(checkLang(b.Lang)), registers})
}

// lookUpHistory: {number, mileageKm}, the ad's mileage to compare with, 0
// when it gives none. Signed-in users only, so nobody spends the registers'
// quota unnamed.
func (s *server) lookUpHistory(w http.ResponseWriter, r *http.Request, o subscriptions.Owner) {
	var b struct {
		Number    string  `json:"number"`
		MileageKm float64 `json:"mileageKm"`
	}
	if !decode(w, r, &b) {
		return
	}
	n, problem := vin.Read(b.Number)
	if problem != "" {
		writeError(w, http.StatusBadRequest, "number must be a VIN or a plate")
		return
	}
	reports, err := s.History.Lookup(r.Context(), o.UserID, n)
	switch {
	case errors.Is(err, history.ErrNoProvider):
		writeError(w, http.StatusUnprocessableEntity, "No register can be asked for this number.")
		return
	case errors.Is(err, history.ErrBusy):
		writeError(w, http.StatusConflict, "Another lookup is running; try again in a moment.")
		return
	case errors.Is(err, history.ErrDailyLimit):
		writeError(w, http.StatusTooManyRequests, "You have made today's lookups; try again tomorrow.")
		return
	}
	if s.fail(w, err) {
		return
	}
	for i, x := range reports {
		reports[i] = x.Against(b.MileageKm)
	}
	writeJSON(w, http.StatusOK, map[string]any{"reports": reports})
}
