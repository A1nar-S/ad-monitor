package deals

import (
	"slices"
	"testing"
	"time"

	"github.com/A1nar-S/advertisiment-monitoring/internal/deals/vin"
	"github.com/A1nar-S/advertisiment-monitoring/internal/events"
)

func decoded(t *testing.T, s string) vin.Car {
	t.Helper()
	n, problem := vin.Read(s)
	if problem != "" {
		t.Fatalf("%s: %s", s, problem)
	}
	return vin.Decode(n, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
}

func TestIdentify(t *testing.T) {
	a6 := func(year int, fuel Fuel, litres float64) Car {
		c := Car{Make: "Audi", Model: "A6", Year: year, Fuel: fuel, EngineL: litres}
		c.Generation = pickGeneration(generationsOf(c), year, fuel, litres)
		return c
	}
	for _, tt := range []struct {
		name, vin string
		car       Car
		gen       string
		year      int
		conflicts []string
	}{
		{"fits", "WAUZZZ4FZBN000001", a6(2011, Diesel, 2.7), "C6", 2011, nil},
		{"the next model year is normal", "WAUZZZ4FZBN000001", a6(2010, Diesel, 2.7), "C6", 2011, nil},
		{"registered the year after", "WAUZZZ4FZAN000001", a6(2011, Diesel, 2.7), "C6", 2010, nil},
		{"tells what the ad leaves open", "WAUZZZ4GZBN000001", a6(2011, Diesel, 3.0), "C7", 2011, nil},
		{"another year", "WAUZZZ4FZ7N000001", a6(2011, Diesel, 2.7), "C6", 2007, []string{OtherYear}},
		{"another generation", "WAUZZZ4GZBN000001", a6(2011, Diesel, 2.7), "C7", 2011, []string{OtherGeneration}},
		{"another model", "WAUZZZ8KZBA000001", a6(2011, Diesel, 2.7), "B8", 2011, []string{OtherModel}},
		{"another make", "TMBZZZ1ZZB2000001", a6(2011, Diesel, 2.7), "", 2011, []string{OtherMake}},
		{"another make, no year told", "WBAAAA00000B00001", a6(2011, Diesel, 2.7), "", 0, []string{OtherMake}},
		{"a maker not known", "ZZZAAAAAABB000001", a6(2011, Diesel, 2.7), "", 0, nil},
		{"a sports version", "WAUZZZ4FZBN000001", Car{Make: "Audi", Model: "RS6", Year: 2011}, "C6", 2011, nil},
		{"one code, two generations", "WAUZZZ8EZ7A000001", Car{Make: "Audi", Model: "A4", Year: 2007}, "B7", 2007, nil},
		{"one code, year in both", "WAUZZZ8EZ4A000001", Car{Make: "Audi", Model: "A4", Year: 2004}, "", 2004, nil},
		{"one code, the engine tells", "WAUZZZ8EZ4A000001", Car{Make: "Audi", Model: "A4", Year: 2004, Fuel: Petrol, EngineL: 2.4}, "B6", 2004, nil},
		{"one maker code, two makes", "VSSZZZ5FZJR000001", Car{Make: "Cupra", Model: "Leon", Year: 2018}, "", 2018, nil},
		{"a make the site does not list", "WAUZZZ4FZBN000001", Car{Make: "Cita marka", Model: "Citi", Year: 2011}, "C6", 2011, nil},
		{"an older Golf", "WVWZZZ1JZ3W000001", Car{Make: "Volkswagen", Model: "Golf 5", Year: 2003}, "", 2003, []string{OtherModel}},
		{"no ad to compare with", "WAUZZZ4FZBN000001", Car{}, "C6", 2011, nil},
		{"an old one", "WAUZZZ4AZSN000001", Car{Make: "Audi", Model: "100", Year: 1994}, "C4", 1995, nil},
	} {
		id := Identify(tt.car, decoded(t, tt.vin))
		if id.Generation != tt.gen || id.Year != tt.year || !slices.Equal(id.Conflicts, tt.conflicts) {
			t.Errorf("%s: %+v, want generation %q, year %d, conflicts %v", tt.name, id, tt.gen, tt.year, tt.conflicts)
		}
	}
}

func TestIdentifyNames(t *testing.T) {
	for model, want := range map[string]string{"A6": "A6", "A7": "A7", "A4": "A6 / A7"} {
		if id := Identify(Car{Make: "Audi", Model: model, Year: 2012}, decoded(t, "WAUZZZ4GZCN000001")); id.Make != "Audi" || id.Model != want {
			t.Errorf("%s: %s %s, want %s", model, id.Make, id.Model, want)
		}
	}
}

// Every generation a VIN can tell is one the codebook has.
func TestVINGenerations(t *testing.T) {
	for _, code := range []string{"4A", "4B", "4F", "4G", "4K", "F2", "8D", "8E", "8H", "8K", "8W", "F4", "8T", "8F", "F5"} {
		v := decoded(t, "WAUZZZ"+code+"ZZN000001")
		gens := generationsOf(Car{Make: "Audi", Model: v.Model.Models[0]})
		if len(v.Model.Generations) == 0 {
			t.Errorf("%s: no generation", code)
		}
		for _, name := range v.Model.Generations {
			if !slices.ContainsFunc(gens, func(g generation) bool { return g.Name == name }) {
				t.Errorf("%s: %s has no generation %s", code, v.Model.Models[0], name)
			}
		}
	}
}

func TestCarOfVINGeneration(t *testing.T) {
	for given, want := range map[string]string{"C7": "C7", "B8": "C6", "": "C6"} {
		c, _ := CarOf(events.ListingDiscovered{Attrs: map[string]any{
			"make": "Audi", "model": "A6", "year": 2011.0, "engine_l": 2.7, VINGenerationAttr: given,
		}}, func(_, v string) string { return v })
		if c.Generation != want {
			t.Errorf("VIN says %q: %s, want %s", given, c.Generation, want)
		}
	}
}
