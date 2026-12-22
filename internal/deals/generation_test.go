package deals

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/A1nar-S/advertisiment-monitoring/internal/deals/adtext"
)

func TestGeneration(t *testing.T) {
	for _, tt := range []struct {
		model string
		year  int
		fuel  Fuel
		l     float64
		want  string
	}{
		{"A6", 2011, Diesel, 2.7, "C6"}, // never in a C7
		{"A6", 2011, Petrol, 2.4, "C6"},
		{"A6", 2011, Petrol, 1.8, "C7"},
		{"A6", 2011, Diesel, 3.0, ""}, // both had it
		{"A6", 2011, Diesel, 0, ""},
		{"A6", 2011, "", 2.7, "C6"},     // whatever the fuel
		{"A6", 2012, Diesel, 2.7, "C6"}, // registered late
		{"A6", 2013, Diesel, 2.7, ""},   // no such car
		{"A6", 2012, Diesel, 2.0, "C7"},
		{"A6", 2009, Diesel, 2.0, "C6"},
		{"A6", 2009, "", 0, "C6"},
		{"A6", 2004, Diesel, 2.5, "C5"},
		{"A6", 2005, Diesel, 3.0, "C6"},
		{"A6", 2018, Diesel, 2.0, ""},
		{"A6", 2020, Hybrid, 2.0, "C8"},
		{"A6 Allroad", 2011, Diesel, 2.7, "C6"},
		{"A4", 2008, Diesel, 1.9, "B7"},
		{"A4", 2008, Diesel, 2.0, ""},
		{"A4", 2004, Petrol, 2.4, "B6"},
		{"A4", 2015, Petrol, 1.4, "B9"},
		{"A4", 2015, Petrol, 1.8, "B8"},
		{"A5", 2016, Petrol, 1.8, "8T"},
		{"A5", 2016, Diesel, 2.0, ""},
		{"A5", 2019, Diesel, 2.0, "F5"},
		{"A3", 2011, Diesel, 2.0, ""}, // not listed
	} {
		c := Car{Make: "Audi", Model: tt.model, Year: tt.year, Fuel: tt.fuel, EngineL: tt.l}
		if got := pickGeneration(generationsOf(c), c.Year, c.Fuel, c.EngineL); got != tt.want {
			t.Errorf("%s %d %s %v = %q, want %q", tt.model, tt.year, tt.fuel, tt.l, got, tt.want)
		}
	}
}

// Every trim a generation names is in the equipment codebook, for the same
// model, and overlaps its years.
func TestGenerationTrims(t *testing.T) {
	b, err := loadGenerations()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range b.Models {
		for _, g := range m.List {
			if g.Trim == "" {
				continue
			}
			i := slices.IndexFunc(mustBook(t).Models, func(tr trim) bool { return tr.Name == g.Trim })
			if i < 0 {
				t.Errorf("%v %s: no trim %q", m.Models, g.Name, g.Trim)
				continue
			}
			if tr := mustBook(t).Models[i]; !slices.Equal(tr.Models, m.Models) || !tr.Years.overlap(g.Years) {
				t.Errorf("%v %s: trim %q is for %v %v", m.Models, g.Name, g.Trim, tr.Models, tr.Years)
			}
		}
	}
	for name, raw := range map[string]string{
		"one generation": `{"models":[{"makes":["Audi"],"models":["A6"],"generations":[{"name":"C6","years":[2004,2011],"petrol":[2.0],"diesel":[]}]}]}`,
		"a name twice": `{"models":[{"makes":["Audi"],"models":["A6"],"generations":[{"name":"C6","years":[2004,2011],"petrol":[2.0],"diesel":[]},
			{"name":"C6","years":[2011,2018],"petrol":[2.0],"diesel":[]}]}]}`,
		"a mistyped key": `{"models":[{"make":["Audi"]}]}`,
	} {
		if _, err := newGenerationBook([]byte(raw)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// Known to be of one generation, a car is compared with it alone, and its
// equipment judged by that one's trims; not known, all goes by year.
func TestRateByGeneration(t *testing.T) {
	var peers []Peer
	for range 6 {
		peers = append(peers, Peer{Price: 5000, Year: 2010, Fuel: Diesel, EngineL: 2.7}, // C6
			Peer{Price: 6000, Year: 2011, Fuel: Diesel, EngineL: 3.0},  // either
			Peer{Price: 15000, Year: 2012, Fuel: Diesel, EngineL: 3.0}) // C7
	}
	c := Car{Make: "Audi", Model: "A6", Year: 2011, Fuel: Diesel, EngineL: 2.7, Price: 5000, Generation: "C6", Equipment: []string{"climate control"}}
	r := Rate(c, peers)
	if r.Price == nil || r.Price.Peers != 12 || r.Price.YearMax != 2011 || r.Equipment.Trim != "Audi A6 C6" {
		t.Errorf("C6: price %+v, trim %q", r.Price, r.Equipment.Trim)
	}
	c.Generation = ""
	r = Rate(c, peers)
	if r.Price == nil || r.Price.Peers != nearest || r.Price.YearMax != 2012 || r.Equipment.Trim != "Audi A6 C7" {
		t.Errorf("unknown: price %+v, trim %q", r.Price, r.Equipment.Trim)
	}
	c.Year, c.Generation = 2001, "C4" // one the equipment codebook lacks is no other
	if r = Rate(c, nil); r.Equipment.Trim != "" {
		t.Errorf("C4: judged by the trims of %q", r.Equipment.Trim)
	}
}

// Engines alike first; all when too few are.
func TestRatePriceEngine(t *testing.T) {
	c := Car{Year: 2016, Price: 10000, EngineL: 2.0}
	at := func(n int, price, l float64) (ps []Peer) {
		for range n {
			ps = append(ps, Peer{Price: price, Year: 2016, EngineL: l})
		}
		return
	}
	for _, tt := range []struct {
		name   string
		peers  []Peer
		n      int
		median float64
	}{
		{"enough alike", slices.Concat(at(3, 10000, 2.0), at(2, 10000, 2.2), at(9, 20000, 3.0)), 5, 10000},
		{"too few alike", slices.Concat(at(4, 10000, 2.0), at(9, 20000, 3.0)), 13, 20000},
		{"unknown sizes", slices.Concat(at(4, 10000, 2.0), at(9, 20000, 0)), 13, 20000},
	} {
		if r, ok := RatePrice(c, tt.peers); !ok || r.Peers != tt.n || r.Median != tt.median {
			t.Errorf("%s: %+v %v, want %d at %v", tt.name, r, ok, tt.n, tt.median)
		}
	}
	c.EngineL = 0
	if r, _ := RatePrice(c, slices.Concat(at(5, 10000, 2.0), at(9, 20000, 3.0))); r.Peers != 14 {
		t.Errorf("own size unknown: %d peers, want all 14", r.Peers)
	}
}

// The driven wheels and gears tell which version of a gearbox it is.
func TestGearboxVersion(t *testing.T) {
	audi := Car{Make: "Audi", Model: "A6", Fuel: Diesel, EngineL: 3.0, Gearbox: Automatic}
	golf := Car{Make: "Volkswagen", Model: "Golf 7", Fuel: Petrol, EngineL: 1.8, Gearbox: Automatic}
	peugeot := Car{Make: "Peugeot", Model: "308", Fuel: Petrol, EngineL: 1.6, Gearbox: Automatic}
	for _, tt := range []struct {
		name   string
		car    Car
		year   int
		drive  adtext.Drive
		gears  int
		want   string // Note.Name
		rating Rating
		left   string // the versions it may still be
	}{
		{"quattro, 6 speeds", audi, 2011, adtext.AWD, 6, "Tiptronic", RatingGood, ""},
		{"quattro, 8 speeds", audi, 2013, adtext.AWD, 8, "Tiptronic", RatingGood, ""},
		{"quattro, 7 speeds", audi, 2011, adtext.AWD, 7, "S tronic", RatingOK, ""},
		{"quattro", audi, 2011, adtext.AWD, 0, "Multitronic CVT, Tiptronic or S tronic", RatingMixed, "Tiptronic, S tronic"},
		{"quattro before S tronic", audi, 2006, adtext.AWD, 0, "Tiptronic", RatingGood, ""},
		{"front-wheel drive", audi, 2011, adtext.FWD, 0, "Multitronic CVT, most likely", RatingRisky, ""},
		{"front-wheel drive, 8 steps", audi, 2011, adtext.FWD, 8, "Multitronic CVT, most likely", RatingRisky, ""},
		{"nothing known", audi, 2011, adtext.DriveUnknown, 0, "Multitronic CVT, Tiptronic or S tronic", RatingMixed, "Tiptronic, S tronic, Multitronic CVT"},
		{"6 speeds alone", audi, 2011, adtext.DriveUnknown, 6, "Multitronic CVT, Tiptronic or S tronic", RatingMixed, "Tiptronic, Multitronic CVT"},
		{"1.8 with 7 speeds", golf, 2014, adtext.DriveUnknown, 7, "DQ200", RatingRisky, ""},
		{"1.8 with 6", golf, 2014, adtext.DriveUnknown, 6, "DQ250", RatingOK, ""},
		{"1.8 4x4 with 7: neither", golf, 2014, adtext.AWD, 7, "7-speed dry or 6-speed wet DSG", RatingMixed, "DQ200, DQ250"},
		{"4 speeds", peugeot, 2010, "", 4, "Depends", "", ""},
	} {
		c := tt.car
		c.Year, c.Drive, c.Gears = tt.year, tt.drive, tt.gears
		n, ok := RateGearbox(c)
		var left []string
		for _, v := range n.Versions {
			left = append(left, v.Name)
		}
		if tt.want == "Depends" { // AL4 or a robotised manual, whose gears vary
			if n.Rating != RatingMixed || len(left) != 2 || slices.Contains(left, "AT6/EAT6") {
				t.Errorf("%s: %+v", tt.name, n)
			}
			continue
		}
		if !ok || n.Name != tt.want || n.Rating != tt.rating || strings.Join(left, ", ") != tt.left {
			t.Errorf("%s: %q %s %v, want %q %s [%s]", tt.name, n.Name, n.Rating, left, tt.want, tt.rating, tt.left)
		}
	}
	audi.Year, audi.Drive = 2011, adtext.FWD
	if n, _ := RateGearbox(audi); n.NameIn(Lv) != "Multitronic CVT, visticamāk" {
		t.Errorf("Latvian: %q", n.NameIn(Lv))
	}
}

// Full years from the month of registration, when it is known.
func TestAge(t *testing.T) {
	was := Now
	defer func() { Now = was }()
	Now = func() time.Time { return time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC) }
	month := func(y int, m time.Month) time.Time { return time.Date(y, m, 1, 0, 0, 0, 0, time.UTC) }
	for _, tt := range []struct {
		year       int
		registered time.Time
		age        float64
		years      int
	}{
		{2011, month(2011, time.July), 15 + 5.0/12, 15},
		{2011, month(2011, time.January), 15 + 11.0/12, 15},
		{2011, month(2011, time.December), 15, 15},
		{2011, time.Time{}, 15 + 356.0/365, 16},
		{2026, month(2026, time.October), 1, 1},
	} {
		m, ok := RateMileage(Car{Year: tt.year, Registered: tt.registered, MileageKm: 200000})
		if !ok || !near(m.Age, tt.age) || m.years() != tt.years {
			t.Errorf("%d %v: %v, %d years, want %v, %d", tt.year, tt.registered, m.Age, m.years(), tt.age, tt.years)
		}
	}
	m, _ := RateMileage(Car{Year: 2011, Registered: month(2011, time.July), MileageKm: 337000})
	if !strings.Contains(m.Text(), "at 15 years") {
		t.Errorf("text = %q", m.Text())
	}
}
