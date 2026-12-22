package deals

import (
	"cmp"
	_ "embed"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"

	"github.com/A1nar-S/advertisiment-monitoring/internal/deals/adtext"
)

// The reliability codebook: what engines and gearboxes are known for, as a
// mechanic or an owners' forum would put it. It is reputation, not an
// inspection of the car, and the list page gives only a make, a year, a
// size and a fuel, not the engine code, so an entry names what such a car
// most likely has; where that is one of several versions, it lists them. It
// is in this package's English vocabulary: sources translate their own
// words into it. Edit the JSON to correct or add entries.
//
//go:embed codebook/reliability.json
var codebookJSON []byte

// Rating is an engine's or gearbox's reputation.
type Rating string

const (
	RatingGood  Rating = "good"  // known as durable
	RatingOK    Rating = "ok"    // fine, with known wear items to check
	RatingMixed Rating = "mixed" // depends on which of its Versions it is or, with none listed, on its upkeep
	RatingRisky Rating = "risky" // known for costly failures
)

// Spec is one codebook entry: the cars it covers and what they are known for.
type Spec struct {
	Cars
	Fuel     Fuel      `json:"fuel,omitempty"`    // petrol, diesel, hybrid or electric; "" = any
	Litres   []float64 `json:"litres,omitempty"`  // engine sizes; none = any
	Years    years     `json:"years"`             // first and last model year, inclusive
	Gearbox  Gearbox   `json:"gearbox,omitempty"` // gearbox entries only: automatic or manual
	Name     string    `json:"name"`              // what it most likely is, e.g. "2.0d N47"
	Rating   Rating    `json:"rating"`
	Notes    string    `json:"notes"`
	NameLv   string    `json:"name_lv,omitempty"` // Name in Latvian, when it has words to translate
	NotesLv  string    `json:"notes_lv"`          // Notes in Latvian
	Versions []Version `json:"versions,omitempty"`
}

// Version is one of several an entry's cars may have, where they differ.
type Version struct {
	Name   string `json:"name"`           // short: "N54"
	Mark   string `json:"mark,omitempty"` // how to tell it: its power, models or years
	Rating Rating `json:"rating"`         // good, ok or risky
	// Drive and Gears are the driven wheels and the numbers of gears it
	// comes with; none = any. Likely: a car they leave with this version
	// alone has it most likely, not surely.
	Drive   adtext.Drive `json:"drive,omitempty"`
	Gears   []int        `json:"gears,omitempty"`
	Likely  bool         `json:"likely,omitempty"`
	Notes   string       `json:"notes"`
	NameLv  string       `json:"name_lv,omitempty"` // as Spec's
	MarkLv  string       `json:"mark_lv,omitempty"`
	NotesLv string       `json:"notes_lv"`
}

type codebook struct {
	About     string `json:"about"`
	Engines   []Spec `json:"engines"`
	Gearboxes []Spec `json:"gearboxes"`
}

var loadCodebook = sync.OnceValues(func() (*codebook, error) { return newCodebook(codebookJSON) })

func newCodebook(raw []byte) (*codebook, error) {
	var cb codebook
	if err := decodeBook(raw, &cb); err != nil {
		return nil, fmt.Errorf("reliability codebook: %w", err)
	}
	for _, list := range [][]Spec{cb.Engines, cb.Gearboxes} {
		for _, s := range list {
			if err := s.validate(); err != nil {
				return nil, fmt.Errorf("reliability codebook: %q: %w", s.Name, err)
			}
		}
	}
	return &cb, nil
}

func (s Spec) validate() error {
	if err := s.Cars.validate(); err != nil {
		return err
	}
	switch {
	case !s.Years.valid():
		return fmt.Errorf("bad years %v", s.Years)
	case !s.Rating.known():
		return fmt.Errorf("unknown rating %q", s.Rating)
	case s.Fuel != "" && !Knows("fuel", string(s.Fuel)):
		return fmt.Errorf("fuel %q is not one of petrol, diesel, hybrid, electric", s.Fuel)
	case s.Gearbox != "" && !Knows("gearbox", string(s.Gearbox)):
		return fmt.Errorf("gearbox %q is not automatic or manual", s.Gearbox)
	case s.Name == "" || s.Notes == "" || s.NotesLv == "":
		return fmt.Errorf("name, notes and notes_lv are required")
	}
	differ := false
	for _, v := range s.Versions {
		switch {
		case !v.Rating.known() || v.Rating == RatingMixed:
			return fmt.Errorf("version %q: rating %q is not good, ok or risky", v.Name, v.Rating)
		case v.Name == "" || v.Notes == "" || v.NotesLv == "":
			return fmt.Errorf("version %q: name, notes and notes_lv are required", v.Name)
		case v.Drive != "" && v.Drive != adtext.AWD && v.Drive != adtext.FWD:
			return fmt.Errorf("version %q: drive %q is not awd or fwd", v.Name, v.Drive)
		}
		differ = differ || v.Rating != s.Versions[0].Rating
	}
	if len(s.Versions) > 0 && !differ {
		return fmt.Errorf("its versions are all rated the same")
	}
	return nil
}

func (r Rating) known() bool {
	_, ok := enPhrases.rating[r]
	return ok
}

// part is what a note is about; it picks among phrases that differ by it.
type part int

const (
	partEngine part = iota
	partGearbox
)

// Note is what the codebook says about one car's engine or gearbox.
type Note struct {
	Name   string
	Rating Rating
	Notes  string
	// In Latvian; NameLv "" = the same as Name.
	NameLv, NotesLv string
	// Versions are the ones it may be, where the codebook tells them apart.
	Versions []Version
}

// text is the note in a line, e.g. "Depends on the version: 2.0d N47 or B47.
// Check the engine code. Good: B47 (X3 from 2014). Much more reliable ...".
func (n Note) text(l Lang, p part) string {
	s := n.head(l, p)
	for _, v := range n.Versions {
		s += fmt.Sprintf(" %s: %s. %s", l.ph().rating[v.Rating][p], v.nameIn(l), v.notesIn(l))
	}
	return s
}

// head is text without the versions, e.g. "Risky: 2.0d N47. Timing chain ...".
func (n Note) head(l Lang, p part) string {
	return fmt.Sprintf("%s: %s. %s", n.label(l, p), n.NameIn(l), n.notesIn(l))
}

// label is the rating in words: "Risky", "Depends on the version".
func (n Note) label(l Lang, p part) string {
	if n.Rating == RatingMixed && len(n.Versions) > 0 {
		return l.ph().mixedVersions[p]
	}
	return l.ph().rating[n.Rating][p]
}

// NameIn is the engine's or gearbox's name in l.
func (n Note) NameIn(l Lang) string { return l.pick(n.Name, n.NameLv) }

func (n Note) notesIn(l Lang) string { return l.pick(n.Notes, n.NotesLv) }

// whyMixed is why a mixed rating costs points, naming the versions by
// rating: "engine depends on the version (good: N52; risky: N53, N54)".
func (n Note) whyMixed(l Lang, p part) string {
	ph := l.ph()
	if len(n.Versions) == 0 {
		return ph.whyUpkeep[p]
	}
	var groups []string
	for _, r := range []Rating{RatingGood, RatingOK, RatingRisky} {
		var names []string
		for _, v := range n.Versions {
			if v.Rating == r {
				names = append(names, l.pick(v.Name, v.NameLv))
			}
		}
		if len(names) > 0 {
			groups = append(groups, uncapitalise(ph.rating[r][p])+": "+strings.Join(names, ", "))
		}
	}
	return fmt.Sprintf(ph.whyVersion[p], strings.Join(groups, "; "))
}

// nameIn is the version's name and how to tell it, in l: "N54 (two turbos)".
func (v Version) nameIn(l Lang) string {
	s := l.pick(v.Name, v.NameLv)
	if mark := l.pick(v.Mark, v.MarkLv); mark != "" {
		s += " (" + mark + ")"
	}
	return s
}

func (v Version) notesIn(l Lang) string { return l.pick(v.Notes, v.NotesLv) }

// pick is lv in Latvian, when there is one, else en.
func (l Lang) pick(en, lv string) string {
	if l == Lv {
		return cmp.Or(lv, en)
	}
	return en
}

// RateEngine looks up the reputation of c's engine.
func RateEngine(c Car) (Note, bool) {
	cb, err := loadCodebook()
	if err != nil {
		return Note{}, false // a broken codebook fails its test; alerts still go out
	}
	return lookup(cb.Engines, c)
}

// RateGearbox looks up the reputation of c's gearbox. Only automatics with
// a known reputation are listed, and the gearbox is known only once the
// ad page was read. An electric car's single gear is none of them.
func RateGearbox(c Car) (Note, bool) {
	cb, err := loadCodebook()
	if err != nil || c.Gearbox == "" || c.Fuel == Electric {
		return Note{}, false
	}
	return lookup(cb.Gearboxes, c)
}

// lookup returns the most specific matching entry: one naming models beats
// one for a whole make, which beats one for any make; ties go to the first.
func lookup(specs []Spec, c Car) (Note, bool) {
	best, bestScore := -1, -1
	for i, s := range specs {
		if !s.matches(c) {
			continue
		}
		if score := specificity(s); score > bestScore {
			best, bestScore = i, score
		}
	}
	if best < 0 {
		return Note{}, false
	}
	s := specs[best]
	return s.note(c), true
}

// note is what s says of c: of the version it has, when its driven wheels and
// gears tell, else of those they leave.
func (s Spec) note(c Car) Note {
	n := Note{Name: s.Name, Rating: s.Rating, Notes: s.Notes, NameLv: s.NameLv, NotesLv: s.NotesLv, Versions: s.Versions}
	var fit []Version
	for _, v := range s.Versions {
		if v.fits(c) {
			fit = append(fit, v)
		}
	}
	switch {
	case len(fit) == 0 || len(fit) == len(s.Versions):
		return n // they rule out nothing, or what the codebook knows
	case len(fit) > 1:
		n.Versions = fit
		return n
	}
	v := fit[0]
	n = Note{Name: v.Name, Rating: v.Rating, Notes: v.Notes, NameLv: cmp.Or(v.NameLv, v.Name), NotesLv: v.NotesLv}
	if v.Likely {
		n.Name, n.NameLv = fmt.Sprintf(En.ph().likely, n.Name), fmt.Sprintf(Lv.ph().likely, n.NameLv)
	}
	return n
}

// fits reports whether c may have v, by what is known of its driven wheels
// and gears.
func (v Version) fits(c Car) bool {
	if v.Drive != "" && (c.Drive == adtext.AWD || c.Drive == adtext.FWD) && v.Drive != c.Drive {
		return false
	}
	return len(v.Gears) == 0 || c.Gears == 0 || slices.Contains(v.Gears, c.Gears)
}

// specificity ranks entries that match the same car: models > make > any.
func specificity(s Spec) int {
	score := 0
	if len(s.Models) > 0 {
		score += 2
	}
	if !slices.Contains(s.Makes, "*") {
		score++
	}
	return score
}

func (s Spec) matches(c Car) bool {
	if !s.Years.has(c.Year) {
		return false
	}
	if s.Fuel != "" && s.Fuel != c.Fuel {
		return false
	}
	if s.Gearbox != "" && s.Gearbox != c.Gearbox {
		return false
	}
	if len(s.Litres) > 0 && !slices.ContainsFunc(s.Litres, func(l float64) bool { return sameSize(l, c.EngineL) }) {
		return false
	}
	_, ok := s.cover(c)
	return ok
}

// sameSize reports whether two engine sizes are the same but for rounding to
// a tenth of a litre: a 1.25 is listed as 1.2 or 1.3.
func sameSize(a, b float64) bool { return math.Abs(a-b) < 0.051 }
