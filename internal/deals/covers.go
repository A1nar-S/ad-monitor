package deals

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
)

// Cars names the cars a codebook entry covers, as the sources spell makes
// and models. Case does not matter.
type Cars struct {
	Makes  []string `json:"makes"`            // "*" = any make
	Models []string `json:"models,omitempty"` // prefixes of the model name ("Passat" covers "Passat (B6)"); none = any
	Except []string `json:"except,omitempty"` // prefixes of the models it is not about ("Corolla" without "Corolla Verso")
}

// cover reports whether cs covers c, and by how long a model name: a
// "Discovery Sport" is no "Discovery". 0 = by its make alone.
func (cs Cars) cover(c Car) (length int, ok bool) {
	if !slices.ContainsFunc(cs.Makes, func(m string) bool { return m == "*" || strings.EqualFold(m, c.Make) }) {
		return 0, false
	}
	for _, m := range cs.Except {
		if hasPrefixFold(c.Model, m) {
			return 0, false
		}
	}
	if len(cs.Models) == 0 {
		return 0, true
	}
	for _, m := range cs.Models {
		if hasPrefixFold(c.Model, m) {
			length = max(length, len(m))
		}
	}
	return length, length > 0
}

func (cs Cars) validate() error {
	if len(cs.Makes) == 0 {
		return fmt.Errorf("no makes")
	}
	if slices.Contains(slices.Concat(cs.Makes, cs.Models, cs.Except), "") {
		return fmt.Errorf("a blank make or model")
	}
	return nil
}

func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

// years are the model years an entry covers, the first and the last. A last
// of 0 is open: still made.
type years [2]int

func (y years) has(year int) bool { return year >= y[0] && (y[1] == 0 || year <= y[1]) }

func (y years) valid() bool { return y[0] > 0 && (y[1] == 0 || y[0] <= y[1]) }

func (y years) overlap(o years) bool {
	return (y[1] == 0 || o[0] <= y[1]) && (o[1] == 0 || y[0] <= o[1])
}

// decodeBook reads a hand-edited codebook. A key it does not know is an
// error: a mistyped "models" would quietly cover the whole make.
func decodeBook(raw []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return errors.New("more after its end")
	}
	return nil
}

// CodebookCars are the cars the codebooks name, so a source can test that
// its spelling of makes and models is theirs.
func CodebookCars() ([]Cars, error) {
	cb, err := loadCodebook()
	if err != nil {
		return nil, err
	}
	eq, err := loadEquipmentBook()
	if err != nil {
		return nil, err
	}
	gens, err := loadGenerations()
	if err != nil {
		return nil, err
	}
	var out []Cars
	for _, m := range gens.Models {
		out = append(out, m.Cars)
	}
	for _, s := range slices.Concat(cb.Engines, cb.Gearboxes) {
		out = append(out, s.Cars)
		for _, v := range s.Versions {
			for _, f := range v.In {
				out = append(out, Cars{Makes: s.Makes, Models: f.Models})
			}
		}
	}
	for _, c := range eq.Cars {
		out = append(out, c.Cars)
	}
	for _, t := range eq.Models {
		out = append(out, t.Cars)
	}
	return out, nil
}
