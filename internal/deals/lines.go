package deals

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Tone is how a verdict line reads, for a page to colour it.
type Tone string

const (
	ToneGreat   Tone = "great"
	ToneGood    Tone = "good"
	ToneNeutral Tone = "neutral"
	ToneMixed   Tone = "mixed" // it depends
	ToneBad     Tone = "bad"
	ToneAwful   Tone = "awful"
	ToneWarn    Tone = "warn" // too cheap to trust, or an ad that contradicts itself
)

// The tones of the labels, in the order of their phrases.
var (
	verdictTones     = [...]Tone{ToneWarn, ToneGreat, ToneGood, ToneNeutral, ToneBad, ToneAwful} // by Verdict
	mileageTones     = [...]Tone{ToneGood, ToneNeutral, ToneBad, ToneAwful}                      // by mileage level
	levelTones       = [...]Tone{ToneBad, ToneNeutral, ToneGood}                                 // by Level
	reliabilityTones = [...]Tone{ToneBad, ToneNeutral, ToneGood}                                 // by ReliabilityRating.level
	ratingTones      = map[Rating]Tone{RatingGood: ToneGood, RatingOK: ToneNeutral, RatingMixed: ToneMixed, RatingRisky: ToneBad}
)

// Line is one verdict, in parts, for a page to lay out: what the alerts
// write as one "Good: 2.0d B47. Much more reliable…" line, with a tone for
// the page to colour it by.
type Line struct {
	Key     string   `json:"key"` // price, mileage, inspection, engine, gearbox, reliability, equipment, on_sale
	Tone    Tone     `json:"tone"`
	Label   string   `json:"label"`             // "Steal", "Low mileage", "Valid until 10.2028 (23 months left)"
	Subject string   `json:"subject,omitempty"` // what is judged: the engine, the gearbox, the trim
	Text    string   `json:"text,omitempty"`    // the rest, as sentences
	Has     []string `json:"has,omitempty"`     // equipment it has, named in the line's language
	Lacks   []string `json:"lacks,omitempty"`   // equipment cars like it (or its better trims) have and it lacks
	// Unticked: equipment every one has that the seller did not tick, so
	// the list may be incomplete.
	Unticked []string `json:"unticked,omitempty"`
	// Versions: those the engine or gearbox may be, where they differ.
	Versions []VersionLine `json:"versions,omitempty"`
}

// VersionLine is one version of an engine or gearbox, in parts.
type VersionLine struct {
	Tone  Tone   `json:"tone"`
	Label string `json:"label"` // "Risky"
	Name  string `json:"name"`  // and how to tell it: "N54 (two turbos)"
	Text  string `json:"text"`
}

// split cuts an alert line into its label and the rest, at the first ": ".
// A line without one is all label.
func split(key string, tone Tone, s string) Line {
	label, rest, ok := strings.Cut(s, ": ")
	if !ok {
		label = strings.TrimSuffix(s, ".")
	}
	return Line{Key: key, Tone: tone, Label: label, Text: capitalise(rest)}
}

func capitalise(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 {
		return s
	}
	return string(unicode.ToUpper(r)) + s[n:]
}

// uncapitalise undoes capitalise, for a label inside a sentence; "OK" stays.
func uncapitalise(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 || s == strings.ToUpper(s) {
		return s
	}
	return string(unicode.ToLower(r)) + s[n:]
}

// LinesIn are the verdict lines of r in l, in the order of FieldsIn after
// its overall line.
func LinesIn(r Ratings, l Lang) []Line {
	var out []Line
	if r.Price != nil {
		out = append(out, split("price", verdictTones[r.Price.Verdict], r.Price.TextIn(l)))
	}
	if r.Mileage != nil {
		out = append(out, split("mileage", r.Mileage.tone(), r.Mileage.TextIn(l)))
	}
	if r.Inspection != nil {
		out = append(out, split("inspection", r.Inspection.tone(), r.Inspection.TextIn(l)))
	}
	if r.Engine != nil {
		out = append(out, r.Engine.line("engine", l, partEngine))
	}
	if r.Gearbox != nil {
		out = append(out, r.Gearbox.line("gearbox", l, partGearbox))
	}
	if r.Reliability != nil {
		out = append(out, split("reliability", reliabilityTones[r.Reliability.level()], r.Reliability.TextIn(l)))
	}
	if r.Equipment != nil {
		out = append(out, r.Equipment.line(l))
	}
	if r.OnSale != nil {
		out = append(out, split("on_sale", r.OnSale.tone(), r.OnSale.TextIn(l)))
	}
	return out
}

func (n Note) line(key string, l Lang, p part) Line {
	ln := Line{Key: key, Tone: ratingTones[n.Rating], Label: n.label(l, p), Subject: n.NameIn(l), Text: n.notesIn(l)}
	for _, v := range n.Versions {
		ln.Versions = append(ln.Versions, VersionLine{
			Tone: ratingTones[v.Rating], Label: l.ph().rating[v.Rating][p], Name: v.nameIn(l), Text: v.notesIn(l),
		})
	}
	return ln
}

func (r EquipmentRating) line(l Lang) Line {
	p := l.ph()
	ln := Line{Key: "equipment", Has: l.names(r.Has), Lacks: l.names(r.Missing), Unticked: l.names(r.Unticked)}
	label := p.level[r.Level]
	switch {
	case r.Trim != "":
		label = p.trim[r.Level]
		ln.Text = capitalise(strings.TrimPrefix(fmtTrim(p, r), ": "))
	case r.Of > 0:
		ln.Text = capitalise(strings.TrimPrefix(fmtBetter(p, r), ": ")) + "."
	default:
		ln.Text = fmt.Sprintf(p.lineClass, l.class(r.Class))
	}
	ln.Tone, ln.Label = levelTones[r.Level], label
	return ln
}

// names are equipment names in l.
func (l Lang) names(features []string) []string {
	if len(features) == 0 {
		return nil
	}
	return strings.Split(l.features(features, "\x00"), "\x00")
}
