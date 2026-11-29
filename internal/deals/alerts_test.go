package deals

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf16"
)

// Every alert line starts with an emoji, its name and its verdict; the plain
// lines behind it have none.
func TestAlertFields(t *testing.T) {
	for name, r := range latvianCases(t) {
		for _, l := range Langs {
			plain, alert := FieldsIn(r, l), AlertFieldsIn(r, l)
			if len(alert) != len(plain) || len(alert) != len(LinesIn(r, l))+1 {
				t.Fatalf("%s (%s): %d alert fields, %d plain", name, l, len(alert), len(plain))
			}
			for i, f := range alert {
				if emoji.MatchString(plain[i].Name + plain[i].Value) {
					t.Errorf("%s (%s): emoji in the plain %+v", name, l, plain[i])
				}
				if icon, rest, _ := strings.Cut(f.Name, " "); rest != plain[i].Name || !startsWithEmoji(icon) {
					t.Errorf("%s (%s): name %q, want an emoji and %q", name, l, f.Name, plain[i].Name)
				}
				for _, line := range strings.Split(f.Value, "\n") {
					if icon, rest, _ := strings.Cut(line, " "); !startsWithEmoji(icon) || rest == "" {
						t.Errorf("%s (%s): line %q of %s starts with no emoji", name, l, line, f.Name)
					}
				}
			}
		}
	}
}

// startsWithEmoji: s is one of the emojis alerts use.
func startsWithEmoji(s string) bool {
	all := append([]string{overallEmoji, hasEmoji, lacksEmoji, untickedEmoji}, buyEmojis[:]...)
	for _, e := range toneEmojis {
		all = append(all, e)
	}
	for _, e := range lineEmojis {
		all = append(all, e)
	}
	return s != "" && slices.Contains(all, s)
}

func TestAlertFieldTexts(t *testing.T) {
	cases := latvianCases(t)
	good := AlertFieldsIn(cases["good buy"], En)
	for i, want := range [][2]string{
		{"⭐ Overall", "✅ Potentially a good buy: 2 000 € (20%) below similar ads, low mileage for its age, durable engine (1.9 TDI), " +
			"durable gearbox (ZF 6- or 8-speed automatic), well equipped. Still have it inspected before paying."},
		{"🏷️ Price verdict", "🔥 Steal: 2 000 € (20%) below the median of 12 similar ads (10 000 €; 2015–2018, 140–230k km)"},
		{"📏 Mileage verdict", "👍 Low mileage: 60k km at 6 years, 0.6× the usual 108k km for its age."},
		{"📋 Inspection verdict", "👍 Valid until 02.2028 (15 months left)."},
	} {
		if good[i].Name != want[0] || good[i].Value != want[1] {
			t.Errorf("field %d = %q %q\nwant %q %q", i, good[i].Name, good[i].Value, want[0], want[1])
		}
	}
	// Equipment and versions on lines of their own.
	avg := AlertFieldsIn(cases["average"], En)
	if f := avg[len(avg)-1]; f.Name != "🧰 Equipment verdict" || f.Value != "😐 Mid trim: has 6 of the 17 options a Volkswagen Golf 7 could have.\n"+
		"✅ Has climate control, 4x4, reversing camera.\n❌ Lacks rear parking sensors, panoramic roof.\n"+
		"⚠️ The seller did not tick air conditioning, which every one has, so the list may be incomplete." {
		t.Errorf("equipment = %q %q", f.Name, f.Value)
	}
	n, _ := RateEngine(Car{Make: "BMW", Model: "320", Fuel: Diesel, EngineL: 2.0, Year: 2015})
	f := AlertFieldsIn(Ratings{Engine: &n}, Lv)
	if len(f) != 1 || f[0].Name != "⚙️ Dzinējs" || f[0].Value != "❓ Atkarīgs no versijas: 2.0d N47 vai B47. "+
		"Pārbaudiet dzinēja kodu (reģistrācijas apliecībā vai ar VIN dekoderi).\n"+
		"👍 B47 (X3 un 5. sērija no 2014., 1. un 3. sērija no 2015.): Daudz uzticamāks par N47.\n"+
		"👎 N47: Var sabojāties sadales ķēde dzinēja aizmugurē; prasiet pierādījumu, ka tā mainīta." {
		t.Errorf("versions = %+v", f)
	}
}

// Discord rejects an embed with a field over 1024 characters or over 6000 in
// all, and with it the whole alert.
func TestAlertFieldsFitDiscord(t *testing.T) {
	cb, err := loadCodebook()
	if err != nil {
		t.Fatal(err)
	}
	size := func(s string) int { return len(utf16.Encode([]rune(s))) }
	note := func(s Spec) *Note {
		return &Note{Name: s.Name, Rating: s.Rating, Notes: s.Notes, NameLv: s.NameLv, NotesLv: s.NotesLv, Versions: s.Versions}
	}
	for _, l := range Langs {
		longest := map[part]int{}
		for p, list := range map[part][]Spec{partEngine: cb.Engines, partGearbox: cb.Gearboxes} {
			for _, s := range list {
				n := size(note(s).alert(l, p)) + 3 // the emoji before it
				if n > 1024 {
					t.Errorf("%s (%s): %d characters", s.Name, l, n)
				}
				longest[p] = max(longest[p], n)
			}
		}
		// The rest of the longest alert: its other verdicts here, and the ad's
		// own facts.
		const facts = 1500
		total := facts + longest[partEngine] + longest[partGearbox]
		for _, f := range AlertFieldsIn(latvianCases(t)["average"], l) {
			total += size(f.Name) + size(f.Value)
		}
		if total > 6000 {
			t.Errorf("%s: an alert of %d characters", l, total)
		}
	}
}
