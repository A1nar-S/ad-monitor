package deals

import (
	"slices"
	"strings"

	"github.com/A1nar-S/advertisiment-monitoring/internal/deals/vin"
)

// VINGenerationAttr is the attr a car's generation goes in when its VIN told
// it, for CarOf to take over the one worked out from its year and engine. It
// is only for a car being rated: no source gives it and nothing stores it.
const VINGenerationAttr = "vin_generation"

// Identity is what a VIN says of an advertised car, and in what it
// contradicts the ad.
type Identity struct {
	Make       string // "" = not known
	Model      string // "" = not told
	Generation string // "" = not told
	Year       int    // the model year; 0 = not told
	Conflicts  []string
}

// Conflicts of a VIN with the ad.
const (
	OtherMake       = "make"
	OtherModel      = "model"
	OtherGeneration = "generation"
	OtherYear       = "year"
)

// maxYearGap: a model year begins the summer before, so a car's is often its
// build year's next one; one sold late is registered the year after.
const maxYearGap = 1

// Identify compares what a VIN says with the ad's car, one CarOf read; the
// zero Car when the ad does not say which it is.
func Identify(c Car, v vin.Car) Identity {
	var id Identity
	if len(v.Makes) == 0 {
		return id
	}
	id.Make, id.Model = v.Makes[0], v.Model.Name
	id.Year = closestYear(v.Years, c.Year)
	other := false // the VIN of another car: its engine and year are not this one's
	switch {
	case c.Make == "":
	case slices.ContainsFunc(v.Makes, func(m string) bool { return strings.EqualFold(m, c.Make) }):
		id.Make = c.Make // a Cupra's VIN starts like a Seat's
		switch {
		case v.Model.Is(c.Model):
			id.Model = c.Model // an A6 and an A7 share a code
		case v.Model.Name != "" && vin.KnowsModel(v.Makes[0], c.Model):
			other = true
			id.Conflicts = append(id.Conflicts, OtherModel)
		}
	case vin.Knows(c.Make):
		other = true
		id.Conflicts = append(id.Conflicts, OtherMake)
	}
	if gap := id.Year - c.Year; !other && id.Year > 0 && c.Year > 0 && (gap > maxYearGap || gap < -maxYearGap) {
		id.Conflicts = append(id.Conflicts, OtherYear)
	}

	car := c
	if other || c.Year == 0 {
		car = Car{Year: id.Year}
	}
	id.Generation = vinGeneration(car, v)
	if !other && c.Generation != "" && id.Generation != "" && c.Generation != id.Generation {
		id.Conflicts = append(id.Conflicts, OtherGeneration)
	}
	return id
}

// vinGeneration is the generation v's model code stands for; where one code
// covers two, the one that also fits c's year and engine.
func vinGeneration(c Car, v vin.Car) string {
	var gens []generation
	if len(v.Model.Generations) > 0 {
		for _, g := range generationsOf(Car{Make: v.Makes[0], Model: v.Model.Models[0]}) {
			if slices.Contains(v.Model.Generations, g.Name) {
				gens = append(gens, g)
			}
		}
	}
	if len(gens) == 1 {
		return gens[0].Name
	}
	return pickGeneration(gens, c.Year, c.Fuel, c.EngineL)
}

// closestYear is the one of years closest to year; the last when it is not known.
func closestYear(years []int, year int) int {
	best := 0
	for _, y := range years {
		if best == 0 || year == 0 || abs(y-year) < abs(best-year) {
			best = y
		}
	}
	return best
}

func abs(n int) int { return max(n, -n) }
