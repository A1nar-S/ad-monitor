package deals

import (
	"fmt"
	"math"
	"time"
)

// Now is the clock mileage is judged by (a car's age); tests pin it.
var Now = time.Now

const (
	// kmPerYearUsual is what a car usually covers in a year.
	kmPerYearUsual = 18000.0
	// highKm: past this the engine and running gear are worn whatever the
	// age, which costs a little more.
	highKm = 300000.0
	// oldCar: below-usual mileage on a car older than this earns at most
	// half the bonus, as a rolled-back odometer is likelier than a garage
	// queen.
	oldCar = 12.0
)

// MileageRating is how a car's mileage compares with what is usual for its
// age. X is its part of the score, from -1 (far too much for its age) to +1.
type MileageRating struct {
	Km       float64
	Age      float64 // years, at least 1
	ByMonth  bool    // Age is from the month of registration, not only its year
	Expected float64 // usual km at that age
	Ratio    float64 // Km / Expected
	X        float64
	FromText bool    // read from the description, the ad's field is empty
	InText   float64 // the description's figure when it is not Km; 0 otherwise
}

// RateMileage judges c's mileage against its age:
//
//	age      = max(1, years since its month of registration; by the ad's year when that is not known)
//	expected = 18 000 km × age
//	base     = clamp(−log₂(km / expected), −1, 1)     // half → +1, double → −1
//	weight   = clamp(10 / (age + 5), 0.5, 1.5)         // 2 y → 1.43, 5 y → 1, 20 y → 0.5
//	x        = base × weight                           // when over the usual
//	x        = base × min(weight, 1)                   // when under; at most 0.5 past 12 y
//	x       −= 0.25 past 300 000 km
//
// So 150 000 km on a 3-year-old car costs the most there is, while 400 000
// km on a 20-year-old one costs only a little: wear in a few years says
// hard use, over twenty it is ordinary. An ad that gives two mileages gets
// no more than both of them earn: nothing when either is usual or low, the
// milder penalty when both are high. ok is false without a mileage.
func RateMileage(c Car) (MileageRating, bool) {
	m, ok := rateKm(c)
	if !ok {
		return m, false
	}
	m.FromText, m.InText = c.MileageFromText, c.MileageInText
	if c.MileageInText > 0 {
		c.MileageKm = c.MileageInText
		if other, ok := rateKm(c); ok {
			m.X = min(max(m.X, other.X), 0)
		}
	}
	return m, true
}

func rateKm(c Car) (MileageRating, bool) {
	if c.MileageKm <= 0 || c.Year <= 0 {
		return MileageRating{}, false
	}
	age := ageOf(c)
	m := MileageRating{Km: c.MileageKm, Age: age, ByMonth: !c.Registered.IsZero(), Expected: kmPerYearUsual * age}
	m.Ratio = m.Km / m.Expected
	base := clamp(-math.Log2(m.Ratio), -1, 1)
	weight := clamp(10/(age+5), 0.5, 1.5)
	if base < 0 {
		m.X = base * weight
	} else {
		m.X = base * min(weight, 1)
		if age > oldCar {
			m.X = min(m.X, 0.5)
		}
	}
	if m.Km > highKm {
		m.X -= 0.25
	}
	m.X = clamp(m.X, -1.25, 1)
	return m, true
}

// ageOf is c's age in years, at least 1.
func ageOf(c Car) float64 {
	now := Now()
	if r := c.Registered; !r.IsZero() {
		return max(1, float64((now.Year()-r.Year())*12+int(now.Month()-r.Month()))/12)
	}
	return max(1, float64(now.Year()-c.Year)+float64(now.YearDay())/365)
}

// years is the age as people count it: full years when the month is known
// (July 2011 is 15 in December 2026), else to the nearest.
func (m MileageRating) years() int {
	if m.ByMonth {
		return int(m.Age)
	}
	return int(math.Round(m.Age))
}

func clamp(x, lo, hi float64) float64 { return max(lo, min(hi, x)) }

// level is how the mileage reads, by X: 0 low, 1 usual, 2 high, 3 very
// high.
func (m MileageRating) level() int {
	switch {
	case m.X >= 0.4:
		return 0
	case m.X > -0.3:
		return 1
	case m.X > -0.7:
		return 2
	}
	return 3
}

func (m MileageRating) label(l Lang) string {
	if m.InText > 0 {
		return l.ph().mileageUnclear
	}
	return l.ph().mileage[m.level()]
}

func (m MileageRating) tone() Tone {
	if m.InText > 0 {
		return ToneWarn
	}
	return mileageTones[m.level()]
}

// Text is the mileage line of an alert, e.g. "High mileage: 210k km at
// 6 years, 1.9× the usual 108k km for its age."
func (m MileageRating) Text() string { return m.TextIn(En) }

// TextIn is the mileage line in l.
func (m MileageRating) TextIn(l Lang) string {
	p := l.ph()
	if m.InText > 0 {
		return fmt.Sprintf(p.mileageTwo, m.label(l), l.km(m.Km), l.km(m.InText))
	}
	s := fmt.Sprintf(p.mileageLine, m.label(l), l.km(m.Km), p.years(m.years()), l.decimal(m.Ratio), l.km(m.Expected))
	if m.FromText {
		s += p.mileageFromText
	}
	return s
}
