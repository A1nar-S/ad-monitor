package deals

import (
	_ "embed"
	"fmt"
	"slices"
	"sync"
)

// The generations of models that changed while the old one was still sold: a
// 2011 Audi A6 is a C6 or a C7, two cars with different prices and equipment.
// The year narrows it down, the engine often tells the rest: no C7 had a 2.7
// TDI. Edit the JSON to correct or add models.
//
//go:embed codebook/generations.json
var generationsJSON []byte

type generationBook struct {
	About  string        `json:"about"`
	Models []generations `json:"models"`
}

// generations are one model's, oldest first.
type generations struct {
	Cars
	List []generation `json:"generations"`
}

type generation struct {
	Name   string    `json:"name"`           // "C6"
	Years  years     `json:"years"`          // sold new
	Petrol []float64 `json:"petrol"`         // engine sizes
	Diesel []float64 `json:"diesel"`         // engine sizes
	Trim   string    `json:"trim,omitempty"` // its name in the equipment codebook; "" = not there
}

var loadGenerations = sync.OnceValues(func() (*generationBook, error) { return newGenerationBook(generationsJSON) })

func newGenerationBook(raw []byte) (*generationBook, error) {
	var b generationBook
	if err := decodeBook(raw, &b); err != nil {
		return nil, fmt.Errorf("generations codebook: %w", err)
	}
	for _, m := range b.Models {
		if err := m.validate(); err != nil {
			return nil, fmt.Errorf("generations codebook: %v %v: %w", m.Makes, m.Models, err)
		}
	}
	return &b, nil
}

func (m generations) validate() error {
	if err := m.Cars.validate(); err != nil {
		return err
	}
	if len(m.Models) == 0 || len(m.List) < 2 {
		return fmt.Errorf("needs models and two generations")
	}
	seen := map[string]bool{}
	for _, g := range m.List {
		if g.Name == "" || seen[g.Name] || !g.Years.valid() || len(g.Petrol)+len(g.Diesel) == 0 {
			return fmt.Errorf("generation %q: needs a name of its own, years and engines", g.Name)
		}
		seen[g.Name] = true
	}
	return nil
}

// generationsOf are the generations of c's model; none when they are not
// listed.
func generationsOf(c Car) []generation {
	b, err := loadGenerations()
	if err != nil {
		return nil // a broken codebook fails its test; alerts still go out
	}
	var best []generation
	longest := 0
	for _, m := range b.Models {
		if n, ok := m.cover(c); ok && n > longest {
			best, longest = m.List, n
		}
	}
	return best
}

// pickGeneration is the one of gens a car from year with this engine is; ""
// when more than one fits, or none. The last cars of a generation are
// registered the year after, so one that no engine fits by year may be that.
func pickGeneration(gens []generation, year int, fuel Fuel, litres float64) string {
	for late := range 2 {
		var fits []string
		for _, g := range gens {
			if (g.Years.has(year) || late > 0 && g.Years.has(year-late)) && g.has(fuel, litres) {
				fits = append(fits, g.Name)
			}
		}
		if len(fits) == 1 {
			return fits[0]
		}
		if len(fits) > 1 {
			break
		}
	}
	return ""
}

// has reports whether g was sold with such an engine, as far as it is known.
func (g generation) has(fuel Fuel, litres float64) bool {
	var sizes []float64
	switch {
	case litres <= 0:
		return true
	case fuel == Petrol:
		sizes = g.Petrol
	case fuel == Diesel:
		sizes = g.Diesel
	case fuel == "":
		sizes = slices.Concat(g.Petrol, g.Diesel)
	default:
		return true
	}
	return slices.ContainsFunc(sizes, func(l float64) bool { return sameSize(l, litres) })
}

// sameGeneration are the peers that are not known to be of another
// generation than c; all of them while c's own is not known.
func sameGeneration(c Car, peers []Peer) []Peer {
	if c.Generation == "" {
		return peers
	}
	gens := generationsOf(c)
	if len(gens) == 0 {
		return peers
	}
	var out []Peer
	for _, p := range peers {
		if g := pickGeneration(gens, p.Year, p.Fuel, p.EngineL); g == "" || g == c.Generation {
			out = append(out, p)
		}
	}
	return out
}
