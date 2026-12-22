package vin

import (
	"slices"
	"testing"
	"time"
)

// Every VIN here is made up.

func TestRead(t *testing.T) {
	for _, tt := range []struct{ in, kind, value, country, problem string }{
		{"WAUZZZ4FZBN000001", VIN, "WAUZZZ4FZBN000001", "", ""},
		{" wauzzz4fzbn 000-001 ", VIN, "WAUZZZ4FZBN000001", "", ""},
		{"WAUZZZ4FZBN00000", "", "", "", BadLength},
		{"WAUZZZ4FZBN0000012", "", "", "", BadLength},
		{"WAUZZZ4FZBNO00001", "", "", "", BadLetters}, // the letter O
		{"WAUZZZ4FZBNI00001", "", "", "", BadLetters},
		{"WAUZZZ4FZBNQ00001", "", "", "", BadLetters},
		{"WAUZZZ4FZBNĀ00001", "", "", "", BadLetters},
		{"", "", "", "", BadLength},
		{"A", "", "", "", BadLength},
		{"16-KTR-5", Plate, "16KTR5", "NL", ""},
		{"ab-123-c", Plate, "AB123C", "NL", ""},
		{"1-ABC-23", Plate, "1ABC23", "NL", ""},
		{"12-34-AB", Plate, "1234AB", "NL", ""},
		{"AB-1234", Plate, "AB1234", "LV", ""}, // the Dutch had such until 1965
		{"ABC 123", Plate, "ABC123", "", ""},   // Lithuanian, Estonian: 123ABC, ...
		{"AB 12 345", Plate, "AB12345", "", ""},
	} {
		n, problem := Read(tt.in)
		if n.Kind != tt.kind || n.Value != tt.value || n.Country != tt.country || problem != tt.problem {
			t.Errorf("Read(%q) = %+v, %q; want %q %q %q, %q", tt.in, n, problem, tt.kind, tt.value, tt.country, tt.problem)
		}
	}
}

func TestDecode(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		vin, make, model string
		gens             []string
		years            []int
	}{
		{"WAUZZZ4FZBN000001", "Audi", "A6", []string{"C6"}, []int{1981, 2011}},
		{"WAUZZZ4GZCN000001", "Audi", "A6 / A7", []string{"C7"}, []int{1982, 2012}},
		{"WAUZZZ8KZ9A000001", "Audi", "A4", []string{"B8"}, []int{2009}},
		{"WAUZZZ8TZAA000001", "Audi", "A5", []string{"8T"}, []int{1980, 2010}},
		{"WAUZZZ8EZ5A000001", "Audi", "A4", []string{"B6", "B7"}, []int{2005}},
		{"WAUZZZXXZVA000001", "Audi", "", nil, []int{1997, 2027}}, // next year's cars are sold already
		{"WAUZZZXXZWA000001", "Audi", "", nil, []int{1998}},
		{"WAUZZZ4FZ0N000001", "Audi", "A6", []string{"C6"}, nil}, // 0 is no year
		{"TMBZZZ1ZZ72000001", "Skoda", "Octavia", nil, []int{2007}},
		{"TMBAG7NE5F0000001", "Skoda", "Octavia", nil, []int{1985, 2015}}, // an Octavia III is 5E or NE
		// Makers with something else in position 10.
		{"WBAAAA00000B00001", "BMW", "", nil, nil},
		{"WF0XXXGCDX8B00001", "Ford", "", nil, nil},
		{"WDB2110061B000001", "Mercedes", "", nil, nil},
		{"VF3AAAAAABB000001", "Peugeot", "", nil, nil},
		{"ZZZAAAAAABB000001", "", "", nil, nil}, // nobody known
	} {
		n, problem := Read(tt.vin)
		if problem != "" {
			t.Errorf("%s: %s", tt.vin, problem)
			continue
		}
		c := Decode(n, now)
		first := ""
		if len(c.Makes) > 0 {
			first = c.Makes[0]
		}
		if first != tt.make || c.Model.Name != tt.model || !slices.Equal(c.Model.Generations, tt.gens) || !slices.Equal(c.Years, tt.years) {
			t.Errorf("%s = %+v, want %+v", tt.vin, c, tt)
		}
	}
	if c := Decode(Number{Kind: Plate, Value: "16KTR5"}, now); len(c.Makes) != 0 {
		t.Errorf("a plate decoded: %+v", c)
	}
}

func TestCodes(t *testing.T) {
	for code := range makers {
		if len(code) != 3 {
			t.Errorf("maker code %q", code)
		}
	}
	for make, byCode := range models {
		if !Knows(make) {
			t.Errorf("%s has models but no maker code", make)
		}
		for code, m := range byCode {
			if len(code) != 2 || m.Name == "" || slices.Contains(m.Models, "") {
				t.Errorf("%s %q = %+v", make, code, m)
			}
		}
	}
	if Knows("Cita marka") || !Knows("infinity") || KnowsModel("Audi", "Citi") || !KnowsModel("Audi", "A6") {
		t.Error("what is known of the makes and models")
	}
}
