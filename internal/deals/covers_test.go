package deals

import (
	"slices"
	"strings"
	"testing"
)

func TestCover(t *testing.T) {
	corolla := Cars{Makes: []string{"Toyota"}, Models: []string{"Corolla", "Corolla Wagon"}, Except: []string{"Corolla Verso"}}
	amarok := Cars{Makes: []string{"Volkswagen"}, Except: []string{"Amarok"}}
	tests := []struct {
		name        string
		cars        Cars
		make, model string
		length      int
		ok          bool
	}{
		{"a prefix", corolla, "Toyota", "Corolla Cross", 7, true},
		{"the longest one", corolla, "Toyota", "Corolla Wagon", 13, true},
		{"any case", corolla, "TOYOTA", "corolla", 7, true},
		{"left out", corolla, "Toyota", "COROLLA Verso", 0, false},
		{"another model", corolla, "Toyota", "Yaris", 0, false},
		{"shorter than the prefix", corolla, "Toyota", "Cor", 0, false},
		{"another make", corolla, "Opel", "Corolla", 0, false},
		{"the whole make", amarok, "Volkswagen", "Golf 5", 0, true},
		{"but one", amarok, "Volkswagen", "Amarok", 0, false},
		{"any make", Cars{Makes: []string{"*"}}, "Lada", "Niva", 0, true},
	}
	for _, tt := range tests {
		if n, ok := tt.cars.cover(Car{Make: tt.make, Model: tt.model}); n != tt.length || ok != tt.ok {
			t.Errorf("%s: cover(%s %s) = %d, %v; want %d, %v", tt.name, tt.make, tt.model, n, ok, tt.length, tt.ok)
		}
	}
}

func TestYears(t *testing.T) {
	closed, open := years{2005, 2010}, years{2008, 0}
	for y, want := range map[int][2]bool{2004: {false, false}, 2005: {true, false}, 2010: {true, true}, 2011: {false, true}, 2040: {false, true}} {
		if got := [2]bool{closed.has(y), open.has(y)}; got != want {
			t.Errorf("%d in %v, %v = %v, want %v", y, closed, open, got, want)
		}
	}
	for _, tt := range []struct {
		a, b years
		want bool
	}{
		{years{2005, 2010}, years{2010, 2015}, true},
		{years{2005, 2010}, years{2011, 0}, false},
		{years{2005, 0}, years{2030, 2031}, true},
		{years{2005, 0}, years{2010, 0}, true},
	} {
		if tt.a.overlap(tt.b) != tt.want || tt.b.overlap(tt.a) != tt.want {
			t.Errorf("%v and %v overlap: want %v", tt.a, tt.b, tt.want)
		}
	}
	for y, want := range map[years]bool{{2005, 2010}: true, {2005, 0}: true, {2005, 2005}: true, {0, 2010}: false, {2010, 2005}: false} {
		if y.valid() != want {
			t.Errorf("%v valid: want %v", y, want)
		}
	}
}

// A mistyped key would quietly change what an entry covers.
func TestCodebooksRejectUnknownKeys(t *testing.T) {
	raw := strings.Replace(string(codebookJSON), `"models":`, `"model":`, 1)
	if _, err := newCodebook([]byte(raw)); err == nil {
		t.Error("the reliability codebook took a mistyped key")
	}
	raw = strings.Replace(string(equipmentJSON), `"except":`, `"without":`, 1)
	if _, err := newEquipmentBook([]byte(raw)); err == nil {
		t.Error("the equipment codebook took a mistyped key")
	}
	if _, err := newCodebook(append(slices.Clone(codebookJSON), '}')); err == nil {
		t.Error("took text after the codebook's end")
	}
}
