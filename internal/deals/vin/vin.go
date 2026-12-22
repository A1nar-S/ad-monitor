// Package vin reads what someone typed to identify a car: a VIN, decoded
// without asking anyone, or a number plate. A number says whose car it is, so
// it is never logged, stored or put in an address of ours: what Decode
// returns does not hold it.
package vin

import (
	"regexp"
	"strings"
	"time"
)

// Number is a VIN or a plate, in capitals without spaces and dashes.
type Number struct {
	Kind    string // VIN, Plate
	Value   string
	Country string // a plate's: NL, LV; "" = not told by its form
}

// Kinds of numbers.
const (
	VIN   = "vin"
	Plate = "plate"
)

// Problems with what was typed.
const (
	BadLength  = "length"  // neither a plate nor 17 characters
	BadLetters = "letters" // has a character no VIN has: I, O and Q look like 1 and 0
)

var (
	vinRE       = regexp.MustCompile(`^[A-HJ-NPR-Z0-9]{17}$`)
	plateRE     = regexp.MustCompile(`^[A-Z0-9]{2,8}$`)
	latvian     = regexp.MustCompile(`^[A-Z]{2}[0-9]{1,4}$`)
	separators  = strings.NewReplacer(" ", "", "\t", "", "\u00a0", "", "-", "", "–", "", ".", "", "·", "")
	dutchPlates = regexp.MustCompile(`^(` + strings.Join([]string{
		// The series given out since 1965. Those before, AB-12-34, look
		// like today's Latvian plates.
		`\d{4}[A-Z]{2}`, `\d{2}[A-Z]{2}\d{2}`, `[A-Z]{2}\d{2}[A-Z]{2}`, `[A-Z]{4}\d{2}`, `\d{2}[A-Z]{4}`,
		`\d{2}[A-Z]{3}\d`, `\d[A-Z]{3}\d{2}`, `[A-Z]{2}\d{3}[A-Z]`, `[A-Z]\d{3}[A-Z]{2}`,
		`[A-Z]{3}\d{2}[A-Z]`, `[A-Z]\d{2}[A-Z]{3}`, `\d[A-Z]{2}\d{3}`, `\d{3}[A-Z]{2}\d`,
	}, "|") + `)$`)
)

// Read tells what raw is; problem says what is wrong when it is neither a VIN
// nor a plate.
func Read(raw string) (n Number, problem string) {
	v := strings.ToUpper(separators.Replace(strings.TrimSpace(raw)))
	switch {
	case vinRE.MatchString(v):
		return Number{Kind: VIN, Value: v}, ""
	case plateRE.MatchString(v):
		n = Number{Kind: Plate, Value: v}
		switch {
		case latvian.MatchString(v):
			n.Country = "LV"
		case dutchPlates.MatchString(v):
			n.Country = "NL"
		}
		return n, ""
	case len([]rune(v)) == 17:
		return Number{}, BadLetters
	}
	return Number{}, BadLength
}

// Car is what a VIN says of its car.
type Car struct {
	Makes []string // as the sources spell them; several when the maker marks them alike; none = not known
	Model Model    // VW Group only; zero = not known
	// Years are the model years it may be, 30 years apart, the oldest first;
	// none for a maker that puts something else there.
	Years []int
}

// Model is what a model code of the VW Group stands for.
type Model struct {
	Name        string   // "A6"
	Models      []string // prefixes of the sources' names for it
	Generations []string // its possible ones in the generations codebook
}

// Decode reads a VIN Read returned.
func Decode(n Number, now time.Time) Car {
	if n.Kind != VIN {
		return Car{}
	}
	m, ok := makers[n.Value[:3]]
	if !ok {
		return Car{}
	}
	c := Car{Makes: m.makes, Model: models[m.makes[0]][n.Value[6:8]]}
	if !m.years {
		return c
	}
	// A model year may start in the year before.
	if i := strings.IndexByte(yearCodes, n.Value[9]); i >= 0 {
		for y := 1980 + i; y <= now.Year()+1; y += len(yearCodes) {
			c.Years = append(c.Years, y)
		}
	}
	return c
}

// yearCodes are position 10's, from 1980 on and again from 2010 on.
const yearCodes = "ABCDEFGHJKLMNPRSTVWXY123456789"

// Knows reports whether some VIN is known to be make's: only then does one of
// another make say an ad is wrong ("other make" is no make).
func Knows(make string) bool {
	for _, m := range makers {
		for _, x := range m.makes {
			if strings.EqualFold(x, make) {
				return true
			}
		}
	}
	return false
}

// KnowsModel is the same for a model of one of the VW Group's makes.
func KnowsModel(make, model string) bool {
	for _, m := range models[make] {
		if m.Is(model) {
			return true
		}
	}
	return false
}

// Is reports whether a source's model name may be this one.
func (m Model) Is(name string) bool {
	for _, p := range m.Models {
		if len(name) >= len(p) && strings.EqualFold(name[:len(p)], p) {
			return true
		}
	}
	return false
}
