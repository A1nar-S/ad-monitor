package deals

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/A1nar-S/advertisiment-monitoring/internal/deals/adtext"
)

// Fitment is some of an entry's cars, by what tells its versions apart: two
// engines of one size were often sold side by side for years, in other
// models, other months or with other power. What an ad does not say rules
// nothing out.
type Fitment struct {
	Codes  []string     `json:"codes,omitempty"`  // the engine's: "CDNC"; an ad that names one has it, whatever power it gives
	Models []string     `json:"models,omitempty"` // prefixes, as Cars'; none = any
	Litres []float64    `json:"litres,omitempty"` // none = any
	KW     []kwRange    `json:"kw,omitempty"`     // none = any
	Years  years        `json:"years,omitzero"`   // none = any
	Made   made         `json:"made,omitzero"`    // when the factory fitted it, closer than Years
	Body   Body         `json:"body,omitempty"`   // counts only for a car known to be one
	Drive  adtext.Drive `json:"drive,omitempty"`
	// Never are features these cars could not have: names of equipment, or
	// words of the ad as adtext.Facts.Says takes them. Says are words that
	// name these cars, a trim ("golf r").
	Never []string `json:"never,omitempty"`
	Says  []string `json:"says,omitempty"`
	// Rare: one few cars have (a sports model, one for America), to be
	// thought of only when the ad names it or nothing else fits its power. A
	// trim the ad may have left out makes the others only likely.
	Rare bool `json:"rare,omitempty"`
}

// kwRange is a range of engine power in kW, inclusive; a last of 0 is open.
// In the codebook a number alone is that power.
type kwRange [2]float64

func (r *kwRange) UnmarshalJSON(raw []byte) error {
	var one float64
	if json.Unmarshal(raw, &one) == nil {
		*r = kwRange{one, one}
		return nil
	}
	return json.Unmarshal(raw, (*[2]float64)(r))
}

// How far off a stated power may be, in kW: rounded or converted by hand, or
// right to the kilowatt. Of figures that contradict each other, one counts
// only when it is right.
const (
	kwSlack = 2
	kwExact = 0.6
)

func (r kwRange) has(p adtext.Power, slack float64) bool {
	if p.Disputed {
		slack = kwExact
	}
	return slices.ContainsFunc(p.KW, func(kw float64) bool {
		return kw >= r[0]-slack && (r[1] == 0 || kw <= r[1]+slack)
	})
}

// month counts months; 0 = not given. "2011-11" in the codebook.
type month int

func monthOf(t time.Time) month { return month(t.Year()*12 + int(t.Month()) - 1) }

func (m *month) UnmarshalJSON(raw []byte) error {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil || s == "" {
		return err
	}
	t, err := time.Parse("2006-01", s)
	if err != nil {
		return err
	}
	*m = monthOf(t)
	return nil
}

// made is the first and last month; an open end is "".
type made [2]month

// A car is registered some time after it is made: usually within usualLag
// months of its version's last, at most maxLag. A version made for less than
// fewMonths of a year is not what a car of that year likely is.
const (
	usualLag  = 3
	maxLag    = 12
	fewMonths = 4
)

// chance is how well a car fits a version, the better the higher.
type chance int

const (
	ruledOut chance = iota
	late            // only as one that was long unsold
	early           // only as one of the first
	possible
	named // the ad says so
)

func (m made) chance(c Car) chance {
	from, to := m[0], m[1]
	first, last := month(c.Year*12), month(c.Year*12+11)
	if !c.Registered.IsZero() {
		first = monthOf(c.Registered)
		last = first
	}
	switch {
	case from > 0 && last < from, to > 0 && first > to+maxLag:
		return ruledOut
	case to > 0 && first > to+usualLag:
		return late
	case first == last:
		return possible
	}
	if from > 0 && last-max(first, from+1)+1 < fewMonths {
		return early
	}
	if to > 0 && min(last, to+usualLag)-first+1 < fewMonths {
		return late
	}
	return possible
}

func (f Fitment) validate() error {
	if len(f.Models)+len(f.Litres)+len(f.KW) == 0 && f.Years == (years{}) && f.Made == (made{}) {
		return fmt.Errorf("an empty fitment")
	}
	if slices.Contains(slices.Concat(f.Codes, f.Models, f.Never, f.Says), "") {
		return fmt.Errorf("a blank code, model or phrase")
	}
	if f.Years != (years{}) && !f.Years.valid() {
		return fmt.Errorf("bad years %v", f.Years)
	}
	if f.Made[1] != 0 && f.Made[0] > f.Made[1] {
		return fmt.Errorf("%v: made backwards", f.Codes)
	}
	if f.Body != "" && !Knows("body", string(f.Body)) {
		return fmt.Errorf("unknown body %q", f.Body)
	}
	if f.Drive != "" && f.Drive != adtext.AWD && f.Drive != adtext.FWD {
		return fmt.Errorf("drive %q is not awd or fwd", f.Drive)
	}
	for _, r := range f.KW {
		if r == (kwRange{}) || r[0] < 0 || r[1] != 0 && r[0] > r[1] {
			return fmt.Errorf("bad kw %v", r)
		}
	}
	return nil
}

// evidence is how much of a car's ad to go by.
type evidence struct {
	rare  bool    // think of the rare versions too
	trims bool    // and of those that are a trim
	power bool    // believe the power it gives
	slack float64 // how far off that may be
}

// evidences are what to go by, in turn, until some version fits.
var evidences = []evidence{
	{power: true, slack: kwExact},
	{power: true, slack: kwSlack},
	{power: true, slack: kwSlack, rare: true},
	{},
}

func (f Fitment) chance(c Car, by evidence) chance {
	if len(f.Models) > 0 && !slices.ContainsFunc(f.Models, func(m string) bool { return hasPrefixFold(c.Model, m) }) {
		return ruledOut
	}
	if f.Years != (years{}) && !f.Years.has(c.Year) {
		return ruledOut
	}
	if len(f.Litres) > 0 && c.EngineL > 0 && !slices.ContainsFunc(f.Litres, func(l float64) bool { return sameSize(l, c.EngineL) }) {
		return ruledOut
	}
	if f.Body != "" && f.Body != c.Body || !drives(f.Drive, c.Drive) {
		return ruledOut
	}
	if slices.ContainsFunc(f.Never, func(w string) bool { return slices.Contains(c.Equipment, w) || c.Text.Says(w) }) {
		return ruledOut
	}
	code := slices.ContainsFunc(f.Codes, func(code string) bool { return c.Text.Says(strings.ToLower(code)) })
	p := c.Text.Power
	if by.power && !code && len(f.KW) > 0 && len(p.KW) > 0 && !slices.ContainsFunc(f.KW, func(r kwRange) bool { return r.has(p, by.slack) }) {
		return ruledOut
	}
	ch := f.Made.chance(c)
	if ch == ruledOut {
		return ruledOut
	}
	if code || slices.ContainsFunc(f.Says, c.Text.Says) {
		return named
	}
	if f.Rare && !by.rare && (!by.trims || len(f.Says) == 0) {
		return ruledOut
	}
	return ch
}

// drives reports whether a car with the driven wheels has may be one that
// comes with want.
func drives(want, has adtext.Drive) bool {
	return want == "" || has != adtext.AWD && has != adtext.FWD || want == has
}

// chance is the best of v's fitments; a version that lists none fits all
// cars of its entry.
func (v Version) chance(c Car, by evidence) chance {
	if !drives(v.Drive, c.Drive) || len(v.Gears) > 0 && c.Gears != 0 && !slices.Contains(v.Gears, c.Gears) {
		return ruledOut
	}
	if len(v.In) == 0 {
		return possible
	}
	best := ruledOut
	for _, f := range v.In {
		best = max(best, f.chance(c, by))
	}
	return best
}

// fitting are the versions c may have, by what is known of it: those with
// the best chance. likely: others have a lesser one. None when what is known
// rules them all out.
func (s Spec) fitting(c Car) (fit []Version, likely bool) {
	stated := len(c.Text.Power.KW) > 0
	for _, by := range evidences {
		best := ruledOut
		for _, v := range s.Versions {
			best = max(best, v.chance(c, by))
		}
		if best == ruledOut {
			continue
		}
		for _, v := range s.Versions {
			ch := v.chance(c, by)
			switch {
			case ch == best:
				fit = append(fit, v.fitted(c, by, ch))
			case best == late && by.power && stated && v.chance(c, evidence{}) == possible:
				// Its power is an old version's, its year a newer one's:
				// either may be wrong.
				fit = append(fit, v.fitted(c, evidence{}, possible))
			case ch != ruledOut && best < named,
				!stated && best < named && v.chance(c, evidence{trims: true}) >= possible:
				likely = true
			}
		}
		return fit, likely
	}
	return nil, false
}

// maxMarks is how many powers a version's mark names.
const maxMarks = 4

// fitted is v with the mark that tells it in a car like c, when its fitments
// say: "88 kW (CDHA), 118 kW (CDHB)".
func (v Version) fitted(c Car, by evidence, ch chance) Version {
	codes := map[float64][]string{}
	for _, f := range v.In {
		if f.chance(c, by) != ch {
			continue
		}
		if len(f.Codes) == 0 || len(f.KW) != 1 || f.KW[0][0] != f.KW[0][1] {
			return v
		}
		kw := f.KW[0][0]
		for _, code := range f.Codes {
			if !slices.Contains(codes[kw], code) {
				codes[kw] = append(codes[kw], code)
			}
		}
	}
	if len(codes) == 0 || len(codes) > maxMarks {
		return v
	}
	var marks []string
	for _, kw := range slices.Sorted(maps.Keys(codes)) {
		marks = append(marks, strconv.FormatFloat(kw, 'f', -1, 64)+" kW ("+strings.Join(codes[kw], ", ")+")")
	}
	v.Mark = strings.Join(marks, ", ")
	v.MarkLv = ""
	return v
}

// note is what s says of c: of the version it has, when what is known of the
// car tells, else of those it leaves.
func (s Spec) note(c Car) Note {
	n := Note{Name: s.Name, Rating: s.Rating, Notes: s.Notes, NameLv: s.NameLv, NotesLv: s.NotesLv, Versions: s.Versions}
	fit, likely := s.fitting(c)
	if len(fit) == 0 {
		return n // not what the codebook knows
	}
	if len(fit) > 1 {
		n.Versions = fit
		return n
	}
	v := fit[0]
	n = Note{Name: v.Name, Rating: v.Rating, Notes: v.Notes, NameLv: cmp.Or(v.NameLv, v.Name), NotesLv: v.NotesLv}
	if likely || v.Likely {
		n.Name, n.NameLv = fmt.Sprintf(En.ph().likely, n.Name), fmt.Sprintf(Lv.ph().likely, n.NameLv)
	}
	return n
}
