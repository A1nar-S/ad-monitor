package deals

import (
	"fmt"
	"math"
	"time"

	"github.com/A1nar-S/advertisiment-monitoring/internal/platform/textutil"
)

const (
	// longDays: a car unsold for this long is one buyers passed over, or
	// one priced too high.
	longDays = 60
	// An ever longer time counts for more, up to this.
	maxLongDays = 120.0
	// A cut within cutDays, of at least minCut of the price, says that the
	// seller gives way.
	cutDays = 30
	minCut  = 0.02
)

// AskedPrice is a price a car was for sale at before, and when it was last
// seen at it.
type AskedPrice struct {
	Price float64
	Seen  time.Time
}

// OnSaleRating is what the time a car has been for sale says: that it has
// not sold for long, that its price was cut lately, or both.
type OnSaleRating struct {
	Days  int     // full days, at least: it was for sale before it was first seen
	Cheap bool    // costs less than similar ads
	Cut   float64 // euros the price fell by lately; 0 = it did not
	From  float64 // the price before the cut
}

// Long reports whether the car has not sold for long.
func (r OnSaleRating) Long() bool { return r.Days >= longDays }

// X is its part in the score. A cheap car nobody took in that time is the
// worst sign: others have looked at it.
func (r OnSaleRating) X() float64 {
	switch {
	case !r.Long():
		return 0
	case r.Cheap:
		return -1
	}
	return -clamp(float64(r.Days)/maxLongDays, 0, 1)
}

// RateOnSale judges a car for sale since then, now at price, asked past
// before (oldest first); p is how the price compares. ok is false when there
// is nothing to say: it is not long on sale and its price was not cut lately.
func RateOnSale(since, now time.Time, price float64, past []AskedPrice, p *PriceRating) (r OnSaleRating, ok bool) {
	if since.IsZero() {
		return OnSaleRating{}, false
	}
	r = OnSaleRating{Days: int(now.Sub(since) / (24 * time.Hour)), Cheap: p != nil && p.Verdict <= Good}
	for _, a := range past {
		if now.Sub(a.Seen) > cutDays*24*time.Hour {
			continue
		}
		// The oldest of these is the price the last weeks began at.
		if cut := a.Price - price; cut >= minCut*a.Price && cut > 0 {
			r.Cut, r.From = cut, a.Price
		}
		break
	}
	return r, r.Long() || r.Cut > 0
}

// cut is by how much the price fell, e.g. "500 € (6%)".
func (r OnSaleRating) cut() string {
	return fmt.Sprintf("%s (%d%%)", textutil.Euros(r.Cut), int(math.Round(r.Cut/r.From*100)))
}

func (r OnSaleRating) tone() Tone {
	switch {
	case !r.Long():
		return ToneGood
	case r.Cheap:
		return ToneBad
	}
	return ToneMixed
}

// TextIn is the verdict line in l.
func (r OnSaleRating) TextIn(l Lang) string {
	p := l.ph()
	if !r.Long() {
		return fmt.Sprintf(p.onSaleCut, r.cut())
	}
	line := p.onSaleLong
	if r.Cheap {
		line = p.onSaleCheap
	}
	s := fmt.Sprintf(line, p.days(r.Days))
	if r.Cut > 0 {
		s += fmt.Sprintf(p.onSaleAlsoCut, r.cut())
	}
	return s
}

func (r OnSaleRating) why(l Lang) string {
	p := l.ph()
	switch {
	case !r.Long():
		return fmt.Sprintf(p.whyCut, r.cut())
	case r.Cheap:
		return fmt.Sprintf(p.whyCheapUnsold, p.days(r.Days))
	}
	return fmt.Sprintf(p.whyLongOnSale, p.days(r.Days))
}
