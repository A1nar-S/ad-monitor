package gems

import (
	"time"

	"github.com/A1nar-S/advertisiment-monitoring/internal/events"
	"github.com/A1nar-S/advertisiment-monitoring/internal/sources"
)

// A Category is one kind of listing the finder rates (cars: internal/gems/cars).
// This package scans, stores, filters and lists; the category says which
// stored listings count, how good a buy each is, which deserve their ad page
// read, and what people can filter on.
type Category interface {
	// ID is the sources' category ID, e.g. "cars".
	ID() string
	Spec() Spec
	// Rater rates items, the stored listings of src in the scan's scope;
	// ok is false when src cannot be rated for this category.
	Rater(src sources.Source, items []Item) (r Rater, ok bool)
	// Brief says what a listing is (as Rated.Heading) and its Spec's values
	// (as Rated.Attrs), for one that cannot be rated.
	Brief(src sources.Source, l events.ListingDiscovered) (heading string, attrs map[string]any)
	// Belongs reports whether a stored listing of src counts as one of the
	// category's for sale. It is also asked of ads with only Source, Feed
	// and Location, to mark the sold ones.
	Belongs(src sources.Source, l events.ListingDiscovered) bool
}

// Identifier is a Category that can tell more of an item from its identity
// number: a car's from its VIN.
type Identifier interface {
	// Identify reads number, as someone typed it, and compares it with l, an
	// ad of src. It returns l with what the rating needs to know of it
	// added, l itself staying as it is; never the number.
	Identify(src sources.Source, l events.ListingDiscovered, number string) (Identity, events.ListingDiscovered)
}

// Identity is what an identity number says. It does not hold the number.
type Identity struct {
	Kind       string `json:"kind"`              // "vin", "plate"; "" = neither
	Problem    string `json:"problem,omitempty"` // what is wrong with it then: "length", "letters"
	Country    string `json:"country,omitempty"` // a plate's, where its form tells: "LV", "NL"
	Make       string `json:"make,omitempty"`
	Model      string `json:"model,omitempty"`
	Generation string `json:"generation,omitempty"`
	Year       int    `json:"year,omitempty"` // the model year
	// Conflicts are what the ad says otherwise: "make", "model",
	// "generation", "year".
	Conflicts []string `json:"conflicts"`
}

// Item is a stored listing a scan rates and compares with.
type Item struct {
	Listing  events.ListingDiscovered // ad-page details merged into Attrs
	Active   bool
	Detailed bool      // its ad page was read
	LastSeen time.Time // when the source last listed it; zero = not known
	// FirstSeen is when it was first seen, OnSaleSince when what it offers
	// was, if an earlier listing of it is no longer stored; zero = not known.
	// See Past.
	FirstSeen, OnSaleSince time.Time
	PastPrices             []PastPrice // oldest first
}

// Rater rates one scan's items, one at a time: a verdict's texts are many,
// so a scan never holds them all at once.
type Rater interface {
	// Rate rates item i (an index into the items the Rater was made with)
	// against all of them; ok is false when it is not an active one the
	// category can say something about.
	Rate(i int) (x Rated, ok bool)
	// Update replaces item i: its ad page was read, or it was removed.
	Update(i int, item Item)
}

// Rated is the verdict on one item.
type Rated struct {
	Item    int     // index into the items
	Score   float64 // the rank, highest first; -Inf = too little known, last
	Display int     // 0-100, for people
	Buy     string  // good, average, bad or check (too cheap to trust)
	Heading string  // what it is, e.g. "BMW 520"
	Overall string  // the verdict line
	Fields  []events.Field
	// Lines are the verdicts (Fields but the overall one) in parts, for
	// the page to lay out.
	Lines []Line
	// Components are the score's parts, for the breakdown.
	Components []Component
	PriceDiff  *float64 // vs similar listings: -0.14 is 14% below; nil = not compared
	// Candidate: worth reading its ad page for what the list lacks.
	Candidate bool
	// Attrs are the values the filters and cards show, keyed as the
	// category's Spec: numbers float64, the rest strings; unknown left out.
	Attrs map[string]any
	// Text is what people search words in, in whatever language the listing
	// is written; normalized when stored.
	Text string
	// Description is the listing's full text as written, Photos the addresses
	// of its pictures, for the export; both only once its ad page was read.
	Description string
	Photos      []string
	// Translations are Overall, Fields and the components' Why in other
	// languages than English, by language code ("lv").
	Translations map[string]Text
}

// Text is what a rated listing says, in one language.
type Text struct {
	Overall string            `json:"overall"`
	Fields  []events.Field    `json:"fields"`
	Lines   []Line            `json:"lines,omitempty"`
	Why     map[string]string `json:"why,omitempty"` // by component key
}

// Line is one verdict in parts: a tone to colour it by (great, good,
// neutral, mixed, bad, awful, warn), a short label, what it judges, the
// rest as sentences, lists of what the item has and lacks, and the versions
// the judged part may be.
type Line struct {
	Key      string        `json:"key"` // as the component it explains
	Tone     string        `json:"tone"`
	Label    string        `json:"label"`
	Subject  string        `json:"subject,omitempty"`
	Text     string        `json:"text,omitempty"`
	Has      []string      `json:"has,omitempty"`
	Lacks    []string      `json:"lacks,omitempty"`
	Unticked []string      `json:"unticked,omitempty"`
	Versions []VersionLine `json:"versions,omitempty"`
}

// VersionLine is one version in parts, as Line.
type VersionLine struct {
	Tone  string `json:"tone"`
	Label string `json:"label"`
	Name  string `json:"name"`
	Text  string `json:"text"`
}

// Component is one part of a score: x from -1 to +1, weighted.
type Component struct {
	Key    string  `json:"key"`
	X      float64 `json:"x"`
	Weight float64 `json:"weight"`
	Points float64 `json:"points"` // Weight × X
	// Score is Points on the 0–100 scale: what it adds to or takes from
	// the neutral 50.
	Score float64 `json:"score"`
	Why   string  `json:"why"`
}

// Spec is what people can do with a category's gems.
type Spec struct {
	Fields []Field `json:"fields"`
	Sorts  []Sort  `json:"sorts"`
}

// Field is one attr the gems carry, as a filter and on the cards.
type Field struct {
	Key string `json:"key"`
	// Kind: choice (any of the values there are), range (numbers, from
	// and to) or list (several values at once; Options are those the gems
	// can be asked to have, or not to have).
	Kind string `json:"kind"`
	// Control, for a choice: select (one, from a list), chips (any, toggled)
	// or search (any, typed). For a range: range (from and to) or max (up to).
	// For a list: has (options it must have, all of them), hide (a switch per
	// option it must not have), or "" for the cards only.
	Control string `json:"control"`
	// Known: the gems can be asked to have it known.
	Known bool `json:"known,omitempty"`
	// DependsOn names the choice this one narrows (a make's models).
	DependsOn string `json:"dependsOn,omitempty"`
	// Detail: only the ad page has it, so only read listings do.
	Detail bool `json:"detail,omitempty"`
	// Unit formats numbers on the cards: km, l, or "" (as is, e.g. a year).
	Unit string `json:"unit,omitempty"`
	// Card: shown among a gem's specs.
	Card bool `json:"card,omitempty"`
	// Tones colour some values on the cards: good or bad.
	Tones map[string]string `json:"tones,omitempty"`
	// Icon marks the value on the cards: pin (a place), or "" for none.
	Icon string `json:"icon,omitempty"`
	// Catalog: the values to offer are the source's search catalog's for
	// the same key (sources.Catalog), not only those the gems have; the
	// API fills Options from it.
	Catalog bool     `json:"-"`
	Options []string `json:"options,omitempty"`
}

// Field kinds and controls.
const (
	Choice = "choice"
	Range  = "range"
	List   = "list"

	Has = "has"
)

// Sort is an order a category offers beyond the common ones (best, price,
// discount): by a numeric attr, unknown (or 0) last.
type Sort struct {
	ID   string `json:"id"`
	Key  string `json:"key"`
	Desc bool   `json:"desc,omitempty"`
}

func (s Spec) field(key string) (Field, bool) {
	for _, f := range s.Fields {
		if f.Key == key {
			return f, true
		}
	}
	return Field{}, false
}
