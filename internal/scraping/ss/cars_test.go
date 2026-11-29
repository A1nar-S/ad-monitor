package ss

import (
	"slices"
	"strings"
	"testing"
	"time"

	carrating "github.com/A1nar-S/advertisiment-monitoring/internal/deals"
)

// The deal codebooks name cars as ss.com does: a make or model it spells
// otherwise ("Infiniti") would never match.
func TestDealCodebookNames(t *testing.T) {
	cb, err := CarsCodebook()
	if err != nil {
		t.Fatal(err)
	}
	cars, err := carrating.CodebookCars()
	if err != nil {
		t.Fatal(err)
	}
	if len(cars) < 300 {
		t.Fatalf("%d entries", len(cars))
	}
	for _, c := range cars {
		var models []string
		for _, name := range c.Makes {
			if name == "*" {
				continue
			}
			m, ok := cb.MakeByName(name)
			if !ok {
				t.Errorf("ss.com has no make %q", name)
				continue
			}
			for _, o := range m.Models {
				models = append(models, strings.ToLower(o.Name))
			}
		}
		for _, p := range slices.Concat(c.Models, c.Except) {
			if !slices.ContainsFunc(models, func(m string) bool { return strings.HasPrefix(m, strings.ToLower(p)) }) {
				t.Errorf("ss.com has no model %q of %v", p, c.Makes)
			}
		}
	}
}

// Every translated name must still be one of the codebook's (a codebook
// refresh may rename options), and every translation a term deals knows.
func TestCarTerms(t *testing.T) {
	cb, err := CarsCodebook()
	if err != nil {
		t.Fatal(err)
	}
	for key, terms := range carTerms {
		f, ok := cb.Field(key)
		if !ok {
			t.Errorf("no codebook field %q", key)
			continue
		}
		for name, term := range terms {
			if _, ok := f.Option(name); !ok {
				t.Errorf("%s %q is not a codebook option", key, name)
			}
			if !carrating.Knows(key, term) {
				t.Errorf("%s %q -> %q, which deals does not know", key, name, term)
			}
		}
	}

	c := NewClient(time.Second)
	if got := c.CarTerm("fuel", "Benzīns/gāze"); got != "petrol" {
		t.Errorf("petrol/gas = %q, want petrol", got)
	}
	if got := c.CarTerm("equipment", "Spoileris"); got != "" {
		t.Errorf("a spoiler = %q, want nothing: it says nothing about the spec", got)
	}
}
