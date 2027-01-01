package deals

import (
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/A1nar-S/advertisiment-monitoring/internal/deals/adtext"
	"github.com/A1nar-S/advertisiment-monitoring/internal/events"
)

func price(v float64) *float64 { return &v }

// english is a source that already writes this package's words.
func english(key, value string) string {
	if Knows(key, value) {
		return value
	}
	return ""
}

func TestCarOf(t *testing.T) {
	l := events.ListingDiscovered{PriceValue: price(8900), Attrs: map[string]any{
		"make": "BMW", "model": "520", "year": 2016.0, "engine_l": 2.0, "fuel": "diesel", "registered": "2016-04", "gears": 8.0,
		"mileage_km": 189000.0, "gearbox": "automatic", "equipment": []any{"cruise control", "spoiler", "xenon lights"},
	}}
	c, ok := CarOf(l, english)
	want := Car{Make: "BMW", Model: "520", Fuel: Diesel, Gearbox: Automatic, Year: 2016, EngineL: 2.0, MileageKm: 189000, Price: 8900,
		Registered: time.Date(2016, 4, 1, 0, 0, 0, 0, time.UTC), Gears: 8,
		Equipment: []string{"cruise control", "xenon lights"},
		Drive:     adtext.DriveUnknown, Text: adtext.Facts{Seller: adtext.SellerUnknown, Drive: adtext.DriveUnknown}}
	if !ok || !reflect.DeepEqual(c, want) {
		t.Fatalf("CarOf = %+v %v, want %+v", c, ok, want)
	}

	for _, month := range []string{"2015-12", "soon"} { // of another year, or none
		l.Attrs["registered"] = month
		if c, _ := CarOf(l, english); !c.Registered.IsZero() {
			t.Errorf("registered %q = %v, want unknown", month, c.Registered)
		}
	}
	l.Attrs["fuel"], l.Attrs["gearbox"] = "hydrogen", "sequential"
	if c, _ := CarOf(l, english); c.Fuel != "" || c.Gearbox != "" {
		t.Errorf("untranslatable = %q, %q; want unknown", c.Fuel, c.Gearbox)
	}
	for _, drop := range []string{"make", "model", "year"} {
		l := events.ListingDiscovered{Attrs: map[string]any{"make": "BMW", "model": "520", "year": 2016.0}}
		delete(l.Attrs, drop)
		if _, ok := CarOf(l, english); ok {
			t.Errorf("without %s: got a car", drop)
		}
	}
}

// What the description says is added to the fields, never put over them.
func TestCarOfText(t *testing.T) {
	for _, tt := range []struct {
		name      string
		field     float64
		text      string
		equipment []any
		km        float64
		fromText  bool
		inText    float64
		drive     adtext.Drive
	}{
		{"no mileage in the field", 0, "Nobraukums 147000 km", nil, 147000, true, 0, adtext.DriveUnknown},
		{"the same in both", 337000, "Nobraukums 337 tūkst. km", nil, 337000, false, 0, adtext.DriveUnknown},
		{"two mileages", 337000, "quattro, nobraukums 370 000 km", nil, 337000, false, 370000, adtext.AWD},
		{"a service interval", 0, "eļļa mainīta pirms 1000km", nil, 0, false, 0, adtext.DriveUnknown},
		{"4x4 ticked", 0, "", []any{"4x4"}, 0, false, 0, adtext.AWD},
		{"4x4 ticked, the text denies it", 0, "nav quattro", []any{"4x4"}, 0, false, 0, adtext.DriveUnknown},
		{"front-wheel drive", 0, "priekšpiedziņa", nil, 0, false, 0, adtext.FWD},
	} {
		a := map[string]any{"make": "Audi", "model": "A6", "year": 2011.0, TextAttr: tt.text, "equipment": tt.equipment}
		if tt.field > 0 {
			a["mileage_km"] = tt.field
		}
		c, ok := CarOf(events.ListingDiscovered{Attrs: a}, english)
		if !ok || c.MileageKm != tt.km || c.MileageFromText != tt.fromText || c.MileageInText != tt.inText || c.Drive != tt.drive {
			t.Errorf("%s: %+v", tt.name, c)
		}
	}
}

func peersAt(prices ...float64) []Peer {
	ps := make([]Peer, len(prices))
	for i, p := range prices {
		ps[i] = Peer{Price: p, Year: 2016, MileageKm: 180000, Fuel: Diesel}
	}
	return ps
}

func TestRatePrice(t *testing.T) {
	car := Car{Year: 2016, MileageKm: 189000, Price: 7500}

	r, ok := RatePrice(car, peersAt(10000, 10200, 10000, 9800, 10500))
	if !ok {
		t.Fatal("no rating from 5 peers")
	}
	if r.Median != 10000 || r.Peers != 5 || r.Verdict != Steal {
		t.Errorf("rating = %+v, want median 10000 over 5, a steal", r)
	}
	if want := "Steal: 2 500 € (25%) below the median of 5 similar ads (10 000 €; 2016, 180k km)"; r.Text() != want {
		t.Errorf("text = %q\nwant   %q", r.Text(), want)
	}

	if _, ok := RatePrice(car, peersAt(10000, 10000, 10000, 10000)); ok {
		t.Error("rated from 4 peers; too few to mean anything")
	}
	if _, ok := RatePrice(car, peersAt(10000, 10000, 10000, 10000, 1)); ok {
		t.Error("a 1 € placeholder counted as a peer")
	}
	if _, ok := RatePrice(Car{Year: 2016, Price: 1}, peersAt(1e4, 1e4, 1e4, 1e4, 1e4)); ok {
		t.Error("rated a 1 € placeholder price")
	}
	if _, ok := RatePrice(Car{Year: 2016, Price: 9000, Fuel: Petrol}, peersAt(1e4, 1e4, 1e4, 1e4, 1e4)); ok {
		t.Error("a petrol car priced against diesels")
	}
}

// The median is over the most similar ads, so cheap old wrecks don't make a
// newer car look overpriced.
func TestRatePriceNearest(t *testing.T) {
	var peers []Peer
	for range 15 {
		peers = append(peers, Peer{Price: 10000, Year: 2016, MileageKm: 150000})
	}
	for range 15 {
		peers = append(peers, Peer{Price: 3000, Year: 2014, MileageKm: 350000})
	}
	r, ok := RatePrice(Car{Year: 2016, MileageKm: 150000, Price: 10000}, peers)
	if !ok || r.Median != 10000 || r.Peers != 15 || r.YearMin != 2016 {
		t.Errorf("rating = %+v %v, want the 15 like it at 10 000", r, ok)
	}
}

func TestRatePriceWithoutMileage(t *testing.T) {
	r, ok := RatePrice(Car{Year: 2016, Price: 10000}, []Peer{
		{Price: 10000, Year: 2015}, {Price: 10000, Year: 2016}, {Price: 10000, Year: 2017},
		{Price: 10000, Year: 2016}, {Price: 10000, Year: 2016},
	})
	if !ok {
		t.Fatal("no rating")
	}
	if want := "Fair: about the median of 5 similar ads (10 000 €; 2015–2017). Mileage unknown, so compared on year only."; r.Text() != want {
		t.Errorf("text = %q\nwant   %q", r.Text(), want)
	}
}

func TestTolerance(t *testing.T) {
	for median, want := range map[float64]float64{1500: 949, 15000: 3000, 22500: 3674, 50000: 6000} {
		if got := tolerance(median); math.Abs(got-want) > 1 {
			t.Errorf("tolerance(%v) = %.0f, want %.0f", median, got, want)
		}
	}
}

// The same share of the price means less on a cheap car than on a dear one.
func TestPriceVs(t *testing.T) {
	tests := []struct {
		median, price float64
		want          Verdict
	}{
		// At 15 000 € the tolerance is 20%: −40 / −15 / −5 / +8 / +20%.
		{15000, 9000, Suspicious}, {15000, 12750, Steal}, {15000, 14250, Good}, {15000, 15000, Fair},
		{15000, 16050, Fair}, {15000, 16200, Pricey}, {15000, 17850, Pricey}, {15000, 18000, Overpriced},
		// 300–500 € over a 1 500 € car is a haggle, not a rip-off.
		{1500, 1800, Fair}, {1500, 2000, Pricey}, {1500, 3000, Overpriced},
		// 600 € under it is a cheap car, not a scam; 1 000 € under is odd.
		{1500, 900, Good}, {1500, 500, Suspicious},
		// 2 500 € on a 22 500 € car is a lot.
		{22500, 25000, Pricey}, {22500, 20000, Good},
	}
	for _, tt := range tests {
		if got := priceVs(tt.median, tt.price); got.Verdict != tt.want {
			t.Errorf("%v against %v = %v (z %.2f), want %v", tt.price, tt.median, got.Verdict, got.Z, tt.want)
		}
	}
}

func TestSuspiciousText(t *testing.T) {
	r, _ := RatePrice(Car{Year: 2016, MileageKm: 180000, Price: 4000}, peersAt(1e4, 1e4, 1e4, 1e4, 1e4))
	if r.Verdict != Suspicious || !strings.HasSuffix(r.Text(), "Check for damage, a scam or a price typo.") {
		t.Errorf("60%% below: %q", r.Text())
	}
}

func TestCodebookLoads(t *testing.T) {
	cb, err := loadCodebook()
	if err != nil {
		t.Fatal(err)
	}
	if len(cb.Engines) == 0 || len(cb.Gearboxes) == 0 {
		t.Fatalf("%d engines, %d gearboxes", len(cb.Engines), len(cb.Gearboxes))
	}
	for _, s := range cb.Gearboxes {
		if s.Gearbox == "" {
			t.Errorf("gearbox entry %q names no gearbox", s.Name)
		}
	}
	if _, err := loadEquipmentBook(); err != nil {
		t.Fatal(err)
	}
}

func TestCodebookIsEnglish(t *testing.T) {
	bmw := Cars{Makes: []string{"BMW"}}
	for _, s := range []Spec{
		{Cars: bmw, Years: years{2000, 2001}, Name: "x", Notes: "x", NotesLv: "x", Rating: RatingOK, Fuel: "gasoline"},
		{Cars: bmw, Years: years{2000, 2001}, Name: "x", Notes: "x", NotesLv: "x", Rating: RatingOK, Gearbox: "tiptronic"},
	} {
		if s.validate() == nil {
			t.Errorf("%+v passed; the codebook takes this package's words only", s)
		}
	}
}

func TestRateEngine(t *testing.T) {
	tests := []struct {
		name string
		car  Car
		want string // Note.Name; "" = no entry
		rate Rating
	}{
		{"N47 years", Car{Make: "BMW", Model: "520", Fuel: Diesel, EngineL: 2.0, Year: 2011}, "2.0d N47", RatingRisky},
		{"N47 to B47 switch", Car{Make: "Bmw", Model: "320", Fuel: Diesel, EngineL: 2.0, Year: 2015}, "2.0d N47 or B47", RatingMixed},
		{"B47 years", Car{Make: "BMW", Model: "520", Fuel: Diesel, EngineL: 2.0, Year: 2017}, "2.0d B47", RatingGood},
		{"M54 before N52", Car{Make: "BMW", Model: "330", Fuel: Petrol, EngineL: 3.0, Year: 2004}, "2.2/2.5/3.0 M54 6-cylinder", RatingGood},
		{"N52 after M54", Car{Make: "BMW", Model: "330", Fuel: Petrol, EngineL: 3.0, Year: 2006}, "2.5/3.0 M54/N52 6-cylinder", RatingGood},
		{"N52 or N53", Car{Make: "BMW", Model: "330", Fuel: Petrol, EngineL: 3.0, Year: 2007}, "3.0 N52/N53/N54", RatingMixed},
		{"no VR6 in a 911", Car{Make: "Porsche", Model: "911", Fuel: Petrol, EngineL: 3.6, Year: 2010}, "", ""},
		{"a 335 of those years is the N54", Car{Make: "BMW", Model: "335", Fuel: Petrol, EngineL: 3.0, Year: 2007}, "3.0 N54 twin-turbo", RatingRisky},
		{"model entry beats make entry", Car{Make: "Volkswagen", Model: "Touareg", Fuel: Diesel, EngineL: 2.5, Year: 2005}, "2.5 TDI 5-cylinder", RatingRisky},
		{"make entry", Car{Make: "Volkswagen", Model: "Passat (B5)", Fuel: Diesel, EngineL: 2.5, Year: 2003}, "2.5 TDI V6", RatingRisky},
		{"a van's 2.5 is no V6", Car{Make: "Volkswagen", Model: "T4", Fuel: Diesel, EngineL: 2.5, Year: 2001}, "2.5 TDI 5-cylinder (T4, LT)", RatingGood},
		{"nor an unlisted van's", Car{Make: "Volkswagen", Model: "Crafter", Fuel: Diesel, EngineL: 2.5, Year: 2006}, "", ""},
		{"the A4's 3.2 sits lengthways", Car{Make: "Audi", Model: "A4", Fuel: Petrol, EngineL: 3.2, Year: 2008}, "2.8/3.2 V6 FSI", RatingMixed},
		{"the TT's is the VR6", Car{Make: "Audi", Model: "TT", Fuel: Petrol, EngineL: 3.2, Year: 2008}, "3.2/3.6 VR6", RatingMixed},
		{"the Aygo's engine in a C1", Car{Make: "Citroen", Model: "C1", Fuel: Petrol, EngineL: 1.0, Year: 2015}, "1.0 (Toyota engine)", RatingGood},
		{"not in a 208", Car{Make: "Peugeot", Model: "208", Fuel: Petrol, EngineL: 1.0, Year: 2015}, "1.0/1.2 PureTech", RatingRisky},
		{"GM's 1.2 in the last Astra K", Car{Make: "Opel", Model: "Astra", Fuel: Petrol, EngineL: 1.2, Year: 2020}, "1.2 Turbo (GM 3-cylinder)", RatingOK},
		{"Peugeot's in a Corsa", Car{Make: "Opel", Model: "Corsa", Fuel: Petrol, EngineL: 1.2, Year: 2020}, "1.2 PureTech (Peugeot engine)", RatingRisky},
		{"and early in a Grandland", Car{Make: "Opel", Model: "Grandland X", Fuel: Petrol, EngineL: 1.2, Year: 2018}, "1.2 PureTech (Peugeot engine)", RatingRisky},
		{"camshaft chain years", Car{Make: "Peugeot", Model: "308", Fuel: Diesel, EngineL: 1.5, Year: 2019}, "1.5 BlueHDi (DV5)", RatingRisky},
		{"the 1.6 is not it", Car{Make: "Peugeot", Model: "308", Fuel: Diesel, EngineL: 1.6, Year: 2017}, "1.6 HDi/BlueHDi (later)", RatingOK},
		{"hybrid needs no size", Car{Make: "Toyota", Model: "Prius", Fuel: Hybrid, Year: 2012}, "Toyota/Lexus hybrid", RatingGood},
		{"electric of any make", Car{Make: "Tesla", Model: "Model 3", Fuel: Electric, Year: 2021}, "Electric", RatingOK},
		{"size rounding", Car{Make: "Ford", Model: "Fiesta", Fuel: Petrol, EngineL: 1.25, Year: 2008}, "1.25/1.4 Zetec/Duratec", RatingGood},
		{"Mazda's own 1.5 diesel", Car{Make: "Mazda", Model: "CX-3", Fuel: Diesel, EngineL: 1.5, Year: 2016}, "1.5 Skyactiv-D", RatingMixed},
		{"unknown make", Car{Make: "Lada", Model: "Niva", Fuel: Petrol, EngineL: 1.7, Year: 2010}, "", ""},
		{"unknown fuel", Car{Make: "BMW", Model: "520", EngineL: 2.0, Year: 2011}, "", ""},
		{"out of years", Car{Make: "BMW", Model: "520", Fuel: Diesel, EngineL: 2.0, Year: 1995}, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n, ok := RateEngine(tt.car)
			if ok != (tt.want != "") || n.Name != tt.want || n.Rating != tt.rate {
				t.Errorf("RateEngine = %+v %v, want %q %q", n, ok, tt.want, tt.rate)
			}
		})
	}
}

// Engines sold side by side: the model, year and power tell which one it is,
// and where they do not, both are named.
func TestEngineVersion(t *testing.T) {
	const (
		ea888  = "1.8/2.0 TSI, TFSI or FSI"
		gen2   = "EA888 gen 1–2"
		gen3   = "EA888 gen 3"
		likely = ", most likely"
	)
	for _, tt := range []struct {
		make, model string
		fuel        Fuel
		litres      float64
		year        int
		kw          float64 // 0 = the ad does not say
		want        string  // Note.Name
		left        string  // the versions it may still be
	}{
		{"Audi", "A4", Petrol, 1.8, 2010, 125, gen2, ""},
		{"Audi", "A4", Petrol, 1.8, 2012, 0, ea888, gen3 + ", " + gen2},
		{"Audi", "A4", Petrol, 1.8, 2012, 118, gen2, ""},
		{"Audi", "A4", Petrol, 1.8, 2012, 125, gen3, ""},
		{"Audi", "A4", Petrol, 1.8, 2014, 88, gen2, ""}, // CDHA, to the end of 2015
		{"Audi", "A4 Allroad", Petrol, 2.0, 2013, 155, gen2, ""},
		{"Audi", "A4", Petrol, 2.0, 2013, 165, gen3, ""},
		{"Audi", "A4", Petrol, 2.0, 2013, 132, gen2, ""},                // CDNB
		{"Audi", "A4", Petrol, 1.8, 2011, 0, gen2 + likely, ""},         // the gen 3 came in November
		{"Audi", "A5", Petrol, 1.8, 2011, 0, ea888, gen3 + ", " + gen2}, // and in August here
		{"Audi", "Q5", Petrol, 2.0, 2012, 132, gen2 + likely, ""},       // CDNB to September, CNCB from November
		{"Audi", "Q5", Petrol, 2.0, 2013, 132, gen3 + likely, ""},
		{"Audi", "Q3", Petrol, 2.0, 2015, 0, ea888, gen3 + ", " + gen2},
		{"Volkswagen", "Jetta", Petrol, 2.0, 2014, 155, gen3, ""},
		{"Audi", "A5", Petrol, 1.8, 2015, 0, gen3, ""},
		{"Audi", "A6", Petrol, 2.0, 2014, 132, gen2, ""},
		{"Audi", "A6", Petrol, 2.0, 2015, 185, gen3, ""},
		{"Audi", "Q3", Petrol, 2.0, 2013, 0, gen2, ""},
		{"Audi", "S3", Petrol, 2.0, 2011, 0, "2.0 TFSI (EA113, belt-driven)", ""},
		{"Audi", "S3", Petrol, 2.0, 2015, 0, gen3, ""},
		{"Skoda", "Superb", Petrol, 1.8, 2013, 0, gen2, ""},
		{"Skoda", "Superb", Petrol, 1.8, 2015, 118, gen2, ""},
		{"Skoda", "Octavia", Petrol, 1.8, 2013, 132, gen3, ""},
		{"Volkswagen", "Golf 6", Petrol, 2.0, 2014, 155, gen2, ""},
		{"Volkswagen", "Golf 7", Petrol, 2.0, 2014, 0, gen3, ""},
		{"Volkswagen", "Passat (B7)", Petrol, 2.0, 2013, 155, gen2, ""},
		{"Volkswagen", "Passat (B8)", Petrol, 1.8, 2015, 0, gen3, ""},
		{"Volkswagen", "Golf 7", Petrol, 2.0, 2018, 0, "1.8/2.0 TSI (EA888 gen 3)", ""},

		{"Volkswagen", "Tiguan", Diesel, 2.0, 2008, 0, "2.0 TDI common-rail", ""},
		{"Volkswagen", "Golf 5", Diesel, 2.0, 2008, 0, "2.0 TDI pump-injector (PD)", "BKP, BLB, BRE, BMN, BMR, BRD, BKD, AZV, BMM"},
		{"Volkswagen", "Golf 5", Diesel, 2.0, 2009, 0, "2.0 TDI pump-injector (PD) or common-rail", "BMM, BKD, AZV"},
		{"Skoda", "Octavia", Diesel, 2.0, 2010, 81, "common-rail", ""},
		{"Skoda", "Octavia", Diesel, 2.0, 2011, 0, "2.0 TDI common-rail", ""},
		{"Volkswagen", "Golf 6", Petrol, 1.4, 2011, 59, "plain 1.4", ""},
		{"Volkswagen", "Scirocco", Petrol, 1.4, 2010, 0, "1.4 TSI", ""}, // never the plain one
		{"Ford", "Focus", Petrol, 1.6, 2012, 110, "1.6 EcoBoost", ""},

		{"BMW", "320", Diesel, 2.0, 2007, 0, "2.0d M47 or N47", "M47, N47"},
		{"BMW", "320", Diesel, 2.0, 2007, 120, "M47", ""},
		{"BMW", "320", Diesel, 2.0, 2007, 130, "N47", ""},
		{"BMW", "320", Diesel, 2.0, 2014, 0, "N47", ""},
		{"BMW", "320", Diesel, 2.0, 2015, 140, "B47", ""},
		{"BMW", "520", Diesel, 2.0, 2014, 135, "N47", ""},
		{"BMW", "520", Diesel, 2.0, 2014, 120, "2.0d N47 or B47", "B47, N47"},
		{"BMW", "520", Petrol, 2.0, 2012, 0, "N20", ""},
		{"BMW", "320", Petrol, 2.0, 2012, 0, "2.0 N43/N46, N20 or B48", "N43/N46, N20"},
		{"BMW", "320", Petrol, 2.0, 2012, 125, "N43/N46", ""},
		{"BMW", "330", Petrol, 2.0, 2016, 185, "B48", ""},
		{"BMW", "530", Petrol, 3.0, 2008, 200, "3.0 N52/N53/N54", "N52, N53"},
		{"Mini", "Cooper S", Petrol, 2.0, 2015, 0, "2.0 B48 turbo", ""},
	} {
		c := Car{Make: tt.make, Model: tt.model, Fuel: tt.fuel, EngineL: tt.litres, Year: tt.year}
		if tt.kw > 0 {
			c.Text.Power.KW = []float64{tt.kw}
		}
		n, _ := RateEngine(c)
		var left []string
		for _, v := range n.Versions {
			left = append(left, v.Name)
		}
		if n.Name != tt.want || strings.Join(left, ", ") != tt.left {
			t.Errorf("%s %s %v of %d, %v kW: %q %v, want %q [%s]", tt.make, tt.model, tt.litres, tt.year, tt.kw, n.Name, left, tt.want, tt.left)
		}
	}
}

// The ad's text, its month of registration and its equipment tell engines
// apart that the model, year and power do not.
func TestEngineEvidence(t *testing.T) {
	const (
		ea888  = "1.8/2.0 TSI, TFSI or FSI"
		gen2   = "EA888 gen 1–2"
		gen3   = "EA888 gen 3"
		ea113  = "2.0 TFSI (EA113)"
		likely = ", most likely"
	)
	for _, tt := range []struct {
		model  string
		litres float64
		year   int
		month  time.Month // of registration; 0 = the ad does not say
		text   string
		equip  string
		want   string
	}{
		{"A4", 1.8, 2012, 0, "", "", ea888},
		{"A4", 1.8, 2012, 0, "1.8 TFSI quattro", "", ea888}, // CDHB to March, CJEB
		{"A4", 1.8, 2014, 0, "1.8 TFSI quattro", "", gen3},  // the 88 kW one drives the front wheels
		{"A4", 1.8, 2012, time.October, "", "", ea888},
		{"A4", 1.8, 2012, 0, "Motors CJEB", "", gen3},
		{"A4", 2.0, 2013, 0, "CDNC, 165 kW", "", gen2}, // tuned: the code tells
		{"Golf 6", 2.0, 2012, 0, "GTI, maiņa pret Golf R", "", gen2 + likely},
		{"Tiguan", 2.0, 2016, 0, "132 kW, nav adaptīvā kruīza", "", ea888},
		{"Beetle", 2.0, 2008, 0, "", "", "1.8 T or 2.0 8V"},
		{"A4", 2.0, 2013, 0, "163Kw/211Zs", "", gen2}, // 211 hp is 155 kW; no 163 kW was made
		{"A4", 2.0, 2013, 0, "165 kW / 221 zs", "", gen3},
		{"A4", 2.0, 2013, 0, "162 kW, no ASV", "", gen2}, // CAED, made for America
		{"Q5", 2.0, 2011, 0, "205 zs", "", gen2},         // no such power: go by the year
		{"Q5", 2.0, 2012, time.March, "", "", gen2},
		{"Q5", 2.0, 2014, 0, "155 kW", "", gen2}, // the hybrid's
		{"Q5", 2.0, 2014, 0, "", "", gen3},
		{"A4", 1.8, 2008, 0, "118 kW", "", gen2},
		{"A4", 1.8, 2008, 0, "163 zs", "", "1.8 T or 2.0 8V"}, // 120 kW
		{"Golf 6", 2.0, 2010, 0, "", "", gen2 + likely},       // or an R,
		{"Golf 6", 2.0, 2010, 0, "Golf R, 4motion", "", ea113},
		{"Golf 6", 2.0, 2011, 0, "199 kW", "", ea113},
		{"Golf 6", 2.0, 2011, 0, "GTI R-Line 155 kW", "", gen2},
		{"Scirocco", 2.0, 2012, 0, "Scirocco R 265 zs", "", ea113},
		{"Scirocco", 2.0, 2012, 0, "", "", gen2 + likely},
		{"Golf 5", 2.0, 2007, 0, "", "", ea888},
		{"Golf 5", 2.0, 2007, 0, "GTI 147 kW", "", ea113},
		{"Golf 5", 2.0, 2007, 0, "110 kw", "", "2.0 FSI"},
		{"Tiguan", 2.0, 2016, 0, "132 kW", "", ea888},
		{"Tiguan", 2.0, 2016, time.February, "132 kW", "", gen2},
		{"Tiguan", 2.0, 2016, time.September, "132 kW", "", gen3 + likely},
		{"Tiguan", 2.0, 2016, 0, "132 kW", "adaptive cruise control", gen3}, // the old one had none
		{"Tiguan", 2.0, 2012, 0, "132 kW", "adaptive cruise control", gen2}, // a mistake: the new one came in 2016
		{"Tiguan", 2.0, 2016, 0, "132 kW, CarPlay", "", ea888},              // added later
		{"Tiguan", 2.0, 2016, 0, "132 kW, Head-up display", "", gen3},
	} {
		c := Car{Make: "Volkswagen", Model: tt.model, Fuel: Petrol, EngineL: tt.litres, Year: tt.year, Text: adtext.Read(tt.text)}
		if tt.model[0] == 'A' || tt.model[0] == 'Q' {
			c.Make = "Audi"
		}
		c.Drive = c.Text.Drive
		if tt.month != 0 {
			c.Registered = time.Date(tt.year, tt.month, 1, 0, 0, 0, 0, time.UTC)
		}
		if tt.equip != "" {
			c.Equipment = []string{tt.equip}
		}
		if n, _ := RateEngine(c); n.Name != tt.want {
			t.Errorf("%s %v of %d-%d, %q %s: %q, want %q", tt.model, tt.litres, tt.year, tt.month, tt.text, tt.equip, n.Name, tt.want)
		}
	}
}

// An engine code is one engine: where entries repeat it, they must agree.
func TestEngineCodes(t *testing.T) {
	cb, err := loadCodebook()
	if err != nil {
		t.Fatal(err)
	}
	type engine struct {
		rating Rating
		kw     kwRange
	}
	seen := map[string]engine{}
	for _, s := range cb.Engines {
		for _, v := range s.Versions {
			for _, f := range v.In {
				for _, code := range f.Codes {
					if len(f.KW) != 1 {
						t.Errorf("%s: %d powers", code, len(f.KW))
						continue
					}
					e := engine{v.Rating, f.KW[0]}
					if was, ok := seen[code]; ok && was != e {
						t.Errorf("%s is both %v and %v", code, was, e)
					}
					seen[code] = e
				}
			}
		}
	}
	if len(seen) < 100 {
		t.Errorf("only %d codes", len(seen))
	}
}

// What stays open is listed with the powers and codes a car like it has.
func TestVersionMarks(t *testing.T) {
	n, _ := RateEngine(Car{Make: "Audi", Model: "A4", Fuel: Petrol, EngineL: 1.8, Year: 2013})
	var marks []string
	for _, v := range n.Versions {
		marks = append(marks, v.Name+": "+v.Mark)
	}
	want := []string{"EA888 gen 3: 125 kW (CJEB)", "EA888 gen 1–2: 88 kW (CDHA)"}
	if !slices.Equal(marks, want) {
		t.Errorf("marks %q, want %q", marks, want)
	}
}

func TestRateGearbox(t *testing.T) {
	golf := Car{Make: "Volkswagen", Model: "Golf 6", Fuel: Petrol, EngineL: 1.4, Year: 2011}
	if _, ok := RateGearbox(golf); ok {
		t.Error("rated an unknown gearbox; only the ad page tells it")
	}
	golf.Gearbox = Manual
	if _, ok := RateGearbox(golf); ok {
		t.Error("rated a manual")
	}
	golf.Gearbox = Automatic
	if n, ok := RateGearbox(golf); !ok || n.Rating != RatingRisky || !strings.Contains(n.Name, "DQ200") {
		t.Errorf("1.4 automatic Golf = %+v %v, want the DQ200", n, ok)
	}

	for _, tt := range []struct {
		name string
		car  Car
		want string // Note.Name; "" = no entry
	}{
		{"a Tiguan 1.4 has the wet one", Car{Make: "Volkswagen", Model: "Tiguan", Fuel: Petrol, EngineL: 1.4, Year: 2016}, "6-speed DSG (DQ250, wet clutch)"},
		{"an Amarok has no DSG", Car{Make: "Volkswagen", Model: "Amarok", Fuel: Diesel, EngineL: 2.0, Year: 2014}, ""},
		{"an A-Class has no 7G-Tronic", Car{Make: "Mercedes", Model: "A180", Fuel: Petrol, EngineL: 1.7, Year: 2008}, "Autotronic CVT"},
		{"an E-Class has", Car{Make: "Mercedes", Model: "E220", Fuel: Diesel, EngineL: 2.1, Year: 2010}, "7G-Tronic / 9G-Tronic"},
		{"a diesel Focus 2.0 has the wet one", Car{Make: "Ford", Model: "Focus", Fuel: Diesel, EngineL: 2.0, Year: 2012}, "PowerShift (wet dual-clutch)"},
		{"an electric car has one gear", Car{Make: "Subaru", Model: "Solterra", Fuel: Electric, Year: 2023}, ""},
	} {
		tt.car.Gearbox = Automatic
		if n, _ := RateGearbox(tt.car); n.Name != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, n.Name, tt.want)
		}
	}
}

// What is still made covers the model years to come too.
func TestOpenYears(t *testing.T) {
	next := Now().Year() + 2
	for _, c := range []Car{
		{Make: "Toyota", Model: "Corolla", Fuel: Petrol, EngineL: 1.8, Year: next},
		{Make: "BMW", Model: "520", Fuel: Diesel, EngineL: 2.0, Year: next},
	} {
		if _, ok := RateEngine(c); !ok {
			t.Errorf("%s %s of %d: no engine note", c.Make, c.Model, next)
		}
	}
	book := mustBook(t)
	if tr, ok := book.trimOf(Car{Make: "Volkswagen", Model: "Golf 8", Year: next}); !ok {
		t.Errorf("Golf 8 of %d: %q, %v", next, tr.Name, ok)
	}
	for class := range book.Classes {
		if len(book.expectedFor(class, next)) == 0 {
			t.Errorf("nothing expected of a %s car of %d", class, next)
		}
	}
}

// Versions are for what differs: they say so in the line and the reason.
func TestVersions(t *testing.T) {
	n, _ := RateEngine(Car{Make: "BMW", Model: "320", Fuel: Diesel, EngineL: 2.0, Year: 2015})
	want := "Depends on the version: 2.0d N47 or B47. Check the engine code (registration papers or a VIN decoder). " +
		"Good: B47 (X3 and 5 Series from 2014, 1 and 3 Series from 2015). Much more reliable than the N47. " +
		"Risky: N47. The timing chain at the back of the engine can fail; ask for proof it was done."
	if got := n.text(En, partEngine); got != want {
		t.Errorf("text = %q\nwant   %q", got, want)
	}
	cs := Ratings{Engine: &n}.Components()
	if cs[0].Points != weightEngine*-0.25 || cs[0].Why != "engine depends on the version (good: B47; risky: N47)" {
		t.Errorf("component = %+v", cs[0])
	}
	if got := (Ratings{Engine: &n}).ComponentsIn(Lv)[0].Why; got != "dzinējs atkarīgs no versijas (labs: B47; riskants: N47)" {
		t.Errorf("in Latvian: %q", got)
	}
	ln := n.line("engine", En, partEngine)
	if ln.Label != "Depends on the version" || ln.Tone != ToneMixed || len(ln.Versions) != 2 ||
		ln.Versions[0] != (VersionLine{Tone: ToneGood, Label: "Good", Name: "B47 (X3 and 5 Series from 2014, 1 and 3 Series from 2015)", Text: "Much more reliable than the N47."}) {
		t.Errorf("line = %+v", ln)
	}
	if strings.Contains(ln.Text, "Good:") {
		t.Errorf("the versions are in the line's text too: %q", ln.Text)
	}

	// With none listed it depends on how it was kept.
	upkeep, _ := RateEngine(Car{Make: "Lexus", Model: "IS", Fuel: Petrol, EngineL: 2.5, Year: 2008})
	if got := upkeep.text(En, partEngine); !strings.HasPrefix(got, "Depends on upkeep: 2.5 V6 (4GR). ") {
		t.Errorf("upkeep = %q", got)
	}
	if why := (Ratings{Engine: &upkeep}).Components()[0].Why; why != "engine depends on its upkeep" {
		t.Errorf("upkeep reason = %q", why)
	}

	// A gearbox is feminine in Latvian.
	g, _ := RateGearbox(Car{Make: "Volvo", Model: "V70", Fuel: Diesel, EngineL: 2.4, Year: 2010, Gearbox: Automatic})
	if got := g.text(Lv, partGearbox); !strings.HasPrefix(got, "Atkarīga no versijas: ") || !strings.Contains(got, " Normāla: Aisin (") || !strings.Contains(got, " Riskanta: Powershift (") {
		t.Errorf("gearbox in Latvian = %q", got)
	}
}

func TestSpecValidate(t *testing.T) {
	v := func(r Rating) Version { return Version{Name: "x", Rating: r, Notes: "x", NotesLv: "x"} }
	spec := func(change func(*Spec)) Spec {
		s := Spec{Cars: Cars{Makes: []string{"BMW"}}, Years: years{2000, 0}, Name: "x", Notes: "x", NotesLv: "x", Rating: RatingMixed}
		change(&s)
		return s
	}
	if err := spec(func(s *Spec) { s.Versions = []Version{v(RatingGood), v(RatingRisky)} }).validate(); err != nil {
		t.Errorf("a valid one: %v", err)
	}
	for name, s := range map[string]Spec{
		"no makes":              spec(func(s *Spec) { s.Makes = nil }),
		"a blank model":         spec(func(s *Spec) { s.Models = []string{""} }),
		"no years":              spec(func(s *Spec) { s.Years = years{} }),
		"years backwards":       spec(func(s *Spec) { s.Years = years{2010, 2005} }),
		"unknown rating":        spec(func(s *Spec) { s.Rating = "fine" }),
		"no Latvian notes":      spec(func(s *Spec) { s.NotesLv = "" }),
		"versions all the same": spec(func(s *Spec) { s.Versions = []Version{v(RatingOK), v(RatingOK)} }),
		"one version":           spec(func(s *Spec) { s.Versions = []Version{v(RatingOK)} }),
		"a mixed version":       spec(func(s *Spec) { s.Versions = []Version{v(RatingOK), v(RatingMixed)} }),
		"an empty fitment": spec(func(s *Spec) {
			s.Versions = []Version{v(RatingOK), v(RatingRisky)}
			s.Versions[0].In = []Fitment{{}}
		}),
		"a fitment's kW backwards": spec(func(s *Spec) {
			s.Versions = []Version{v(RatingOK), v(RatingRisky)}
			s.Versions[0].In = []Fitment{{KW: []kwRange{{125, 118}}}}
		}),
		"a version without text": spec(func(s *Spec) { s.Versions = []Version{v(RatingOK), {Name: "x", Rating: RatingRisky}} }),
	} {
		if s.validate() == nil {
			t.Errorf("%s passed", name)
		}
	}
}

// Two entries of equal specificity that both cover a car make the file's
// order decide silently; every car should have at most one answer.
func TestCodebookHasNoOverlaps(t *testing.T) {
	cb, err := loadCodebook()
	if err != nil {
		t.Fatal(err)
	}
	for _, list := range [][]Spec{cb.Engines, cb.Gearboxes} {
		for i, a := range list {
			for _, b := range list[i+1:] {
				if specificity(a) == specificity(b) && sameCars(a, b) {
					t.Errorf("%q %v and %q %v cover the same cars", a.Name, a.Years, b.Name, b.Years)
				}
			}
		}
	}
}

func sameCars(a, b Spec) bool {
	anyOf := func(x, y []string) bool {
		return len(x) == 0 || len(y) == 0 || overlaps(x, y, samePrefix)
	}
	makes := slicesHave(a.Makes, "*") || slicesHave(b.Makes, "*") || overlaps(a.Makes, b.Makes, strings.EqualFold)
	return makes &&
		(a.Fuel == "" || b.Fuel == "" || a.Fuel == b.Fuel) &&
		a.Gearbox == b.Gearbox &&
		(len(a.Litres) == 0 || len(b.Litres) == 0 || overlaps(a.Litres, b.Litres, sameSize)) &&
		a.Years.overlap(b.Years) &&
		anyOf(a.Models, b.Models)
}

// samePrefix: either of two model prefixes takes in the other's models.
func samePrefix(a, b string) bool { return hasPrefixFold(a, b) || hasPrefixFold(b, a) }

func overlaps[T any](a, b []T, eq func(T, T) bool) bool {
	for _, x := range a {
		for _, y := range b {
			if eq(x, y) {
				return true
			}
		}
	}
	return false
}

func slicesHave(a []string, v string) bool { return overlaps(a, []string{v}, strings.EqualFold) }

func TestEquipmentScore(t *testing.T) {
	// Climate control implies A/C: counted once, and A/C is not "missing".
	eq := equipmentOf([]string{"climate control", "air conditioning", "spoiler"})
	if eq.score != 2 || !eq.have["air conditioning"] {
		t.Errorf("climate + A/C: score %d, have %v; want 2 with A/C", eq.score, eq.have)
	}
	if got := notable(eq); !reflect.DeepEqual(got, []string{"climate control"}) {
		t.Errorf("notable = %q, want just climate control", got)
	}
}

func TestClassOf(t *testing.T) {
	book, err := loadEquipmentBook()
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ make, model, want string }{
		{"Dacia", "Logan", "budget"},
		{"Volkswagen", "Up!", "budget"},
		{"Opel", "Astra", "mainstream"},
		{"BMW", "520", "premium"},
		{"BMW", "740", "luxury"},
		{"Mercedes", "S350", "luxury"},
		{"Mercedes", "CLA180", "premium"},
		{"Mercedes", "GLC 220", "premium"},
		{"Mercedes", "G350", "luxury"},
		{"Land Rover", "Range Rover Evoque", "premium"},
		{"Land Rover", "Range Rover Sport", "luxury"},
		{"Land Rover", "Range Rover Velar", "premium"},
		{"Mercedes", "CL", "luxury"},
		{"Mercedes", "CLK200", "premium"},
		{"Mercedes", "GL350", "luxury"},
		{"BMW", "732", "luxury"},
		{"Infinity", "QX70", "premium"}, // as ss.com spells it
		{"Chevrolet", "Aveo", "budget"},
		{"Chevrolet", "Tahoe", "mainstream"},
	} {
		if got := book.classOf(Car{Make: tt.make, Model: tt.model}); got != tt.want {
			t.Errorf("%s %s = %s, want %s", tt.make, tt.model, got, tt.want)
		}
	}
}

func TestRateEquipment(t *testing.T) {
	rich := []string{"climate control", "air conditioning", "adaptive cruise control", "reversing camera", "4x4", "xenon lights"}
	basic := []string{"air conditioning"}

	if _, ok := RateEquipment(Car{Year: 2016}, nil); ok {
		t.Error("rated a car whose equipment is unknown")
	}

	// Against similar ads with known equipment.
	var peers []Peer
	for range 6 {
		peers = append(peers, Peer{Equipment: basic})
	}
	peers = append(peers, Peer{Equipment: rich}, Peer{}) // a tie, and an ad never read
	r, ok := RateEquipment(Car{Make: "Skoda", Model: "Roomster", Year: 2016, Equipment: rich}, peers)
	if !ok || r.Level != WellEquipped || r.Better != 6 || r.Of != 7 {
		t.Fatalf("rating = %+v %v, want well equipped, better than 6 of 7", r, ok)
	}
	want := "Well equipped: better than 6 of 7 similar ads. Has 4x4, adaptive cruise control, climate control, reversing camera, xenon lights. " +
		"No rear parking sensors, which mainstream cars of its age usually have."
	if r.Text() != want {
		t.Errorf("text = %q\nwant   %q", r.Text(), want)
	}
	var richPeers []Peer
	for range 7 {
		richPeers = append(richPeers, Peer{Equipment: rich})
	}
	if r, _ := RateEquipment(Car{Year: 2016, Equipment: basic}, richPeers); r.Level != Basic {
		t.Errorf("A/C only among well equipped ones: %v, want basic", r.Level)
	}

	// Too few to compare: judged by what its class has at its age. The
	// same kit is generous on a Dacia and thin on a BMW.
	kit := []string{"climate control", "cruise control", "rear parking sensors", "front parking sensors", "alloy wheels", "rain sensor"}
	if r, _ := RateEquipment(Car{Make: "Dacia", Model: "Logan", Year: 2012, Equipment: kit}, nil); r.Level != WellEquipped || r.Of != 0 || len(r.Missing) != 0 {
		t.Errorf("Dacia: %+v, want well equipped with nothing missing", r)
	}
	r, _ = RateEquipment(Car{Make: "BMW", Model: "X4", Year: 2017, Equipment: kit}, nil)
	want = "Basic for a premium car of its age (too few similar ads with known equipment to compare). " +
		"Has climate control, alloy wheels, cruise control, front parking sensors, rain sensor, rear parking sensors. " +
		"No reversing camera, which premium cars of its age usually have."
	if r.Text() != want {
		t.Errorf("BMW text = %q\nwant       %q", r.Text(), want)
	}
}

func TestRateTrim(t *testing.T) {
	golf := func(eq ...string) Car { return Car{Make: "Volkswagen", Model: "Golf 7", Year: 2015, Equipment: eq} }

	r, ok := RateEquipment(golf("air conditioning"), nil)
	want := "Base trim: has 0 of the 19 options a Volkswagen Golf 7 could have. Has air conditioning. " +
		"Lacks 4x4, adaptive cruise control, auxiliary heater, climate control."
	if !ok || r.Level != Basic || r.Text() != want {
		t.Errorf("base Golf = %v %v %q\nwant %q", r.Level, ok, r.Text(), want)
	}

	loaded := golf("climate control", "adaptive cruise control", "rear parking sensors", "front parking sensors", "reversing camera",
		"xenon lights", "alloy wheels", "rain sensor", "keyless entry", "panoramic roof", "lane assist", "blind-spot assist")
	r, _ = RateEquipment(loaded, nil)
	if r.Level != WellEquipped || r.OptionsHad != 13 || r.Options != 19 || len(r.Unticked) != 0 {
		t.Errorf("loaded Golf = %+v, want near top with 13 of 19 (cruise comes with adaptive cruise)", r)
	}

	// Trims win over similar ads: the codebook knows what the model offered.
	var peers []Peer
	for range 7 {
		peers = append(peers, Peer{Equipment: []string{"air conditioning"}})
	}
	if r, _ := RateEquipment(golf("air conditioning", "cruise control", "alloy wheels"), peers); r.Trim == "" || r.Level != Basic {
		t.Errorf("against peers: %+v, want judged by trim, base", r)
	}

	r, _ = RateEquipment(golf("rain sensor"), nil)
	if !strings.HasSuffix(r.Text(), "The seller did not tick air conditioning, which every one has, so the list may be incomplete.") {
		t.Errorf("unticked base = %q", r.Text())
	}

	r, _ = RateEquipment(Car{Make: "Audi", Model: "A4", Year: 2012, Equipment: []string{"climate control", "alloy wheels"}}, nil)
	if !strings.Contains(r.Text(), "options an Audi A4 B8 could have") {
		t.Errorf("article = %q", r.Text())
	}

	for _, tt := range []struct {
		make, model string
		year        int
		want        string
	}{
		{"Lexus", "IS", 2010, "Lexus IS (2005–2012)"},
		{"Audi", "A4", 2006, "Audi A4 B6/B7"},
		{"Land Rover", "Discovery Sport", 2016, "Land Rover Discovery Sport"},
		{"Land Rover", "Discovery", 2016, "Land Rover Discovery 4"},
		{"Mercedes", "GLE 350", 2017, "Mercedes ML/GLE W166"},
		{"Mazda", "CX-3", 2020, "Mazda CX-3"},
		{"Mazda", "CX-30", 2020, ""},
		{"Toyota", "Corolla Wagon", 2005, "Toyota Corolla (2002–2006)"},
		{"Toyota", "Corolla Verso", 2005, ""},
		{"Toyota", "Corolla Cross", 2023, ""},
		{"Audi", "Q5", 2025, ""}, // the next generation
	} {
		if tr, _ := mustBook(t).trimOf(Car{Make: tt.make, Model: tt.model, Year: tt.year}); tr.Name != tt.want {
			t.Errorf("%s %s %d = %q, want %q", tt.make, tt.model, tt.year, tr.Name, tt.want)
		}
	}
	if _, ok := mustBook(t).trimOf(Car{Make: "Volkswagen", Model: "Golf 7", Year: 2022}); ok {
		t.Error("a 2022 Golf 7 matched; out of the generation's years")
	}
}

func mustBook(t *testing.T) *equipmentBook {
	t.Helper()
	b, err := loadEquipmentBook()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// One car, one generation: overlapping entries would let the file's order
// decide silently.
func TestTrimsHaveNoOverlaps(t *testing.T) {
	ms := mustBook(t).Models
	for i, a := range ms {
		for _, b := range ms[i+1:] {
			if overlaps(a.Makes, b.Makes, strings.EqualFold) && overlaps(a.Models, b.Models, strings.EqualFold) && a.Years.overlap(b.Years) {
				t.Errorf("%q %v and %q %v cover the same cars", a.Name, a.Years, b.Name, b.Years)
			}
		}
	}
}

// A model has one class and a class one list a year, for the same reason.
func TestClassesHaveNoOverlaps(t *testing.T) {
	book := mustBook(t)
	for i, a := range book.Cars {
		for _, b := range book.Cars[i+1:] {
			if overlaps(a.Makes, b.Makes, strings.EqualFold) &&
				(len(a.Models) == 0 && len(b.Models) == 0 || overlaps(a.Models, b.Models, strings.EqualFold)) {
				t.Errorf("%v %v (%s) and %v %v (%s) cover the same cars", a.Makes, a.Models, a.Class, b.Makes, b.Models, b.Class)
			}
		}
	}
	for i, a := range book.Expected {
		for _, b := range book.Expected[i+1:] {
			if a.Class == b.Class && a.Years.overlap(b.Years) {
				t.Errorf("%s: %v and %v overlap", a.Class, a.Years, b.Years)
			}
		}
	}
}

func TestTrimValidate(t *testing.T) {
	trimOf := func(base, top []string) trim {
		return trim{Name: "x", Cars: Cars{Makes: []string{"VW"}, Models: []string{"Golf"}}, Years: years{2000, 0}, Base: base, Top: top}
	}
	if err := trimOf([]string{"adaptive cruise control"}, []string{"adaptive cruise control", "4x4"}).validate(); err != nil {
		t.Errorf("a valid one: %v", err)
	}
	acc := []string{"adaptive cruise control"}
	for name, tr := range map[string]trim{
		"an option the base covers": trimOf(acc, []string{"adaptive cruise control", "cruise control"}),
		"unknown feature":           trimOf(nil, []string{"heated seats"}),
		"a feature twice":           trimOf(nil, []string{"4x4", "4x4"}),
		"base not in top":           trimOf(acc, []string{"4x4"}),
		"no options":                trimOf(acc, acc),
	} {
		if tr.validate() == nil {
			t.Errorf("%s passed", name)
		}
	}
}

func TestOverall(t *testing.T) {
	risky := &Note{Name: "2.0d N47", Rating: RatingRisky}
	good := &Note{Name: "2.0d B47", Rating: RatingGood}
	price := func(p float64) *PriceRating { r := priceVs(10000, p); return &r }
	tests := []struct {
		name string
		r    Ratings
		want Buy
		why  string
	}{
		{"pricey with a risky engine", Ratings{Price: price(11200), Engine: risky}, BadBuy, "1 200 € (12%) above similar ads, risky engine (2.0d N47)"},
		{"a steal cancels a risky engine", Ratings{Price: price(8000), Engine: risky}, AverageBuy, "2 000 € (20%) below similar ads, risky engine (2.0d N47)"},
		{"fair, durable, well equipped", Ratings{Price: price(10000), Engine: good, Gearbox: good, Equipment: &EquipmentRating{Level: WellEquipped}}, GoodBuy,
			"priced like similar ads, durable engine (2.0d B47), durable gearbox (2.0d B47), well equipped"},
		{"fair and durable is not yet good", Ratings{Price: price(10000), Engine: good, Gearbox: good}, AverageBuy,
			"priced like similar ads, durable engine (2.0d B47), durable gearbox (2.0d B47)"},
		{"no price: engine and equipment", Ratings{Engine: risky, Equipment: &EquipmentRating{Level: Basic}}, BadBuy, "risky engine (2.0d N47), basic equipment"},
		{"suspicious price overrides", Ratings{Price: price(5000), Engine: good}, CheckFirst, "5 000 € (50%) below similar ads, which usually means damage, a scam or a typo"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, why, ok := tt.r.Overall()
			if !ok || b != tt.want || strings.Join(why, ", ") != tt.why {
				t.Errorf("Overall = %v %q %v, want %v %q", b, why, ok, tt.want, tt.why)
			}
		})
	}
	if _, _, ok := (Ratings{Engine: good}).Overall(); ok {
		t.Error("an overall verdict from the engine alone")
	}
}

func TestFields(t *testing.T) {
	car := Car{Make: "BMW", Model: "520", Fuel: Diesel, EngineL: 2.0, Year: 2016, MileageKm: 180000, Price: 9000, Gearbox: Automatic}
	fs := Fields(car, peersAt(1e4, 1e4, 1e4, 1e4, 1e4))
	var names []string
	for _, f := range fs {
		names = append(names, f.Name)
	}
	if got := strings.Join(names, ", "); got != "Overall, Price verdict, Mileage verdict, Engine verdict, Gearbox verdict" {
		t.Errorf("fields = %s", got)
	}
	want := "Potentially a good buy: 1 000 € (10%) below similar ads, durable engine (2.0d B47), durable gearbox (ZF 6- or 8-speed automatic). Still have it inspected before paying."
	if fs[0].Value != want {
		t.Errorf("overall = %q\nwant      %q", fs[0].Value, want)
	}
	if fs[2].Value != "Usual mileage: 180k km at 11 years, 0.9× the usual 196k km for its age." {
		t.Errorf("mileage line = %q", fs[2].Value)
	}
	if fs[3].Value != "Good: 2.0d B47. Much more reliable than the N47 it replaced. Usual diesel items: DPF, EGR cooler (there was a recall), dual-mass flywheel." {
		t.Errorf("engine line = %q", fs[2].Value)
	}
	if fs := Fields(Car{Make: "Lada", Model: "Niva", Year: 2010, Price: 2000}, nil); len(fs) != 0 {
		t.Errorf("nothing to say, got %v", fs)
	}
}

func TestScore(t *testing.T) {
	good := &Note{Name: "x", Rating: RatingGood}
	at := func(p float64) *PriceRating { r := priceVs(10000, p); return &r }
	steal := Ratings{Price: at(7500), Engine: good}
	fair := Ratings{Price: at(10200), Engine: good}
	if steal.Score() <= fair.Score() {
		t.Errorf("steal %v ranks below fair %v", steal.Score(), fair.Score())
	}
	odd := Ratings{Price: at(4000), Engine: good}
	if !math.IsInf(odd.Score(), -1) || !math.IsInf((Ratings{Engine: good}).Score(), -1) {
		t.Error("suspicious or barely known cars should rank last")
	}
}

func TestEquipmentOf(t *testing.T) {
	c := Car{Equipment: []string{"sunroof", "climate control", "4x4", "rear parking sensors", "spoiler"}}
	if got, want := EquipmentOf(c), []string{"rear parking sensors", "climate control", "air conditioning", "sunroof"}; !slices.Equal(got, want) {
		t.Errorf("equipment = %v, want %v", got, want)
	}
	if got := EquipmentOf(Car{}); len(got) != 0 {
		t.Errorf("of a car that gives none: %v", got)
	}
	// Every feature can be asked for, but for 4x4, which Car.Drive tells.
	names := EquipmentNames()
	for f := range features {
		if slices.Contains(names, f) == (f == fourByFour) {
			t.Errorf("%q in the names: %v", f, slices.Contains(names, f))
		}
	}
	if len(names) != len(features)-1 {
		t.Errorf("%d names for %d features", len(names), len(features))
	}
}
