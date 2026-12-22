package deals

import (
	"cmp"
	_ "embed"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/A1nar-S/advertisiment-monitoring/internal/platform/textutil"
)

// feature is a piece of equipment that makes a car nicer to own, with how
// much it counts. Cosmetic and universal items (spoilers, power steering, a
// trip computer) have no feature: they say nothing about how well a car is
// specced, and sources translate them to nothing.
type feature struct {
	weight int
	covers string // a lesser feature this one makes redundant (climate control covers A/C)
	lv     string // its name in Latvian
}

// features are the equipment vocabulary, by name.
var features = map[string]feature{
	"climate control":         {2, "air conditioning", "klimata kontrole"},
	"air conditioning":        {1, "", "kondicionieris"},
	"adaptive cruise control": {2, "cruise control", "adaptīvā kruīza kontrole"},
	"cruise control":          {1, "", "kruīza kontrole"},
	"auxiliary heater":        {2, "", "autonomā apsilde"},
	"4x4":                     {2, "", "pilnpiedziņa 4x4"},
	"360° cameras":            {2, "reversing camera", "360° kameras"},
	"reversing camera":        {1, "", "atpakaļskata kamera"},
	"rear parking sensors":    {1, "", "aizmugurējie parkošanās sensori"},
	"front parking sensors":   {1, "", "priekšējie parkošanās sensori"},
	"self-parking":            {1, "", "automātiskā parkošanās"},
	"panoramic roof":          {2, "sunroof", "panorāmas jumts"},
	"sunroof":                 {1, "", "lūka"},
	"keyless entry":           {1, "", "bezatslēgas piekļuve"},
	"rain sensor":             {1, "", "lietus sensors"},
	"xenon lights":            {1, "", "ksenona lukturi"},
	"alloy wheels":            {1, "", "vieglmetāla diski"},
	"air suspension":          {1, "", "pneimatiskā piekare"},
	"electric tailgate":       {1, "", "elektriskais bagāžnieka vāks"},
	"lane assist":             {1, "", "joslas asistents"},
	"emergency braking":       {1, "", "avārijas bremzēšana"},
	"blind-spot assist":       {1, "", "aklās zonas asistents"},
	"sign recognition":        {1, "", "ceļa zīmju atpazīšana"},
	"distance warning":        {1, "", "distances brīdinājums"},
	"night vision":            {1, "", "nakts redzamība"},
	"sport package":           {1, "", "sporta pakete"},
	"tow hook":                {1, "", "āķis piekabei"},
}

// equipmentNames are the features people look for a car by, the most asked
// for first. 4x4 is not one: Car.Drive tells it, from the text too.
var equipmentNames = []string{
	"rear parking sensors", "front parking sensors", "reversing camera", "climate control", "cruise control", "tow hook",
	"xenon lights", "auxiliary heater",
	"air conditioning", "adaptive cruise control", "360° cameras", "self-parking", "panoramic roof", "sunroof", "keyless entry",
	"electric tailgate", "air suspension", "alloy wheels", "rain sensor", "blind-spot assist", "lane assist", "emergency braking",
	"distance warning", "sign recognition", "night vision", "sport package",
}

// EquipmentNames is what EquipmentOf may say.
func EquipmentNames() []string { return slices.Clone(equipmentNames) }

// EquipmentOf is what c has, a lesser feature too where it has the better one
// (climate control is air conditioning), in EquipmentNames' order.
func EquipmentOf(c Car) []string {
	have := equipmentOf(c.Equipment).have
	return slices.DeleteFunc(EquipmentNames(), func(n string) bool { return !have[n] })
}

// equipment is what a car has, by feature name, and its score.
type equipment struct {
	have    map[string]bool // with what better features imply (A/C under climate control)
	covered map[string]bool // implied, so not worth naming
	score   int
}

func equipmentOf(names []string) equipment {
	eq := equipment{have: map[string]bool{}}
	for _, n := range names {
		if _, ok := features[n]; ok {
			eq.have[n] = true
		}
	}
	covered := map[string]bool{}
	for n := range eq.have {
		if c := features[n].covers; c != "" {
			covered[c] = true
		}
	}
	for n := range eq.have {
		if !covered[n] {
			eq.score += features[n].weight
		}
	}
	for c := range covered { // climate control means it has A/C, for "missing"
		eq.have[c] = true
	}
	eq.covered = covered
	return eq
}

// Level is how well a car is equipped.
type Level int

const (
	Basic Level = iota
	Average
	WellEquipped
)

func (l Level) String() string { return enPhrases.level[l] }

// minEquipmentPeers: below this many similar ads with known equipment, a car
// is judged against what cars of its class and age usually have instead.
const minEquipmentPeers = 5

// The equipment codebook: each make's or model's class, and what cars of a
// class and age usually have. Edit the JSON to correct or add cars.
//
//go:embed codebook/equipment.json
var equipmentJSON []byte

type equipmentBook struct {
	About    string             `json:"about"`
	Classes  map[string]float64 `json:"classes"` // how much more than usual a class comes with
	Cars     []carClass         `json:"cars"`
	Expected []expected         `json:"expected"`
	Models   []trim             `json:"models"`
}

// trim is one model generation's range of equipment: what every one has
// (Base) and everything offered on the best-specced ones (Top, Base
// included). What a Base feature covers (cruise control under adaptive
// cruise control) goes without saying and is in neither.
type trim struct {
	Name string `json:"name"`
	Cars
	Years years    `json:"years"`
	Base  []string `json:"base"`
	Top   []string `json:"top"`
}

// options are what a generation's better trims add over its base.
func (t trim) options() []string {
	var out []string
	for _, f := range t.Top {
		if !slices.Contains(t.Base, f) {
			out = append(out, f)
		}
	}
	return out
}

type carClass struct {
	Cars
	Class string `json:"class"`
}

type expected struct {
	Class    string   `json:"class"`
	Years    years    `json:"years"`
	Features []string `json:"features"`
}

const defaultClass = "mainstream"

var loadEquipmentBook = sync.OnceValues(func() (*equipmentBook, error) { return newEquipmentBook(equipmentJSON) })

func newEquipmentBook(raw []byte) (*equipmentBook, error) {
	var b equipmentBook
	if err := decodeBook(raw, &b); err != nil {
		return nil, fmt.Errorf("equipment codebook: %w", err)
	}
	if _, ok := b.Classes[defaultClass]; !ok {
		return nil, fmt.Errorf("equipment codebook: no %q class", defaultClass)
	}
	for _, c := range b.Cars {
		if err := c.validate(); err != nil {
			return nil, fmt.Errorf("equipment codebook: %v %v: %w", c.Makes, c.Models, err)
		}
		if _, ok := b.Classes[c.Class]; !ok {
			return nil, fmt.Errorf("equipment codebook: %v: unknown class %q", c.Makes, c.Class)
		}
	}
	for _, e := range b.Expected {
		if _, ok := b.Classes[e.Class]; !ok || !e.Years.valid() {
			return nil, fmt.Errorf("equipment codebook: expected %q %v: unknown class or bad years", e.Class, e.Years)
		}
		if err := validFeatures(e.Features); err != nil {
			return nil, fmt.Errorf("equipment codebook: expected %q %v: %w", e.Class, e.Years, err)
		}
	}
	for _, t := range b.Models {
		if err := t.validate(); err != nil {
			return nil, fmt.Errorf("equipment codebook: model %q: %w", t.Name, err)
		}
	}
	return &b, nil
}

// validFeatures checks a list of features: known ones, each once.
func validFeatures(names []string) error {
	seen := map[string]bool{}
	for _, f := range names {
		if _, ok := features[f]; !ok {
			return fmt.Errorf("unknown feature %q", f)
		}
		if seen[f] {
			return fmt.Errorf("feature %q twice", f)
		}
		seen[f] = true
	}
	return nil
}

func (t trim) validate() error {
	if err := t.Cars.validate(); err != nil {
		return err
	}
	if t.Name == "" || len(t.Models) == 0 || !t.Years.valid() {
		return fmt.Errorf("needs a name, models and years")
	}
	for _, list := range [][]string{t.Base, t.Top} {
		if err := validFeatures(list); err != nil {
			return err
		}
	}
	for _, f := range t.Base {
		if !slices.Contains(t.Top, f) {
			return fmt.Errorf("base %q missing from top", f)
		}
		// Every car has what its base covers: no option, nothing to tick.
		if c := features[f].covers; c != "" && slices.Contains(t.Top, c) {
			return fmt.Errorf("%q is listed, but base %q covers it", c, f)
		}
	}
	if len(t.options()) == 0 {
		return fmt.Errorf("top adds nothing to base")
	}
	return nil
}

// trimOf finds c's model generation, if the codebook has it: the one it is
// known to be, else by its year. The longest matching model name wins: a
// "Discovery Sport" is no "Discovery".
func (b *equipmentBook) trimOf(c Car) (trim, bool) {
	for _, g := range generationsOf(c) {
		if g.Name == c.Generation {
			i := slices.IndexFunc(b.Models, func(t trim) bool { return t.Name == g.Trim })
			if i < 0 {
				return trim{}, false
			}
			return b.Models[i], true
		}
	}
	var best trim
	longest := 0
	for _, t := range b.Models {
		if n, ok := t.cover(c); ok && t.Years.has(c.Year) && n > longest {
			best, longest = t, n
		}
	}
	return best, longest > 0
}

// classOf is c's class: the entry naming its make and the most of its model.
func (b *equipmentBook) classOf(c Car) string {
	class, longest := defaultClass, -1
	for _, e := range b.Cars {
		if n, ok := e.cover(c); ok && n > longest {
			class, longest = e.Class, n
		}
	}
	return class
}

// expectedFor lists what a car of class from year usually has.
func (b *equipmentBook) expectedFor(class string, year int) []string {
	for _, e := range b.Expected {
		if e.Class == class && e.Years.has(year) {
			return e.Features
		}
	}
	return nil
}

// EquipmentRating says how well a car is equipped for what it is: against
// its model generation's trims when the codebook has them, else against
// similar ads, else against its class.
type EquipmentRating struct {
	Level   Level
	Class   string // budget, mainstream, premium or luxury
	Has     []string
	Missing []string // what cars like it usually have (or its better trims add) and this one lacks

	// Judged by trims.
	Trim       string   // e.g. "Volkswagen Golf 7"; "" = not judged by trims
	OptionsHad int      // how many of its generation's Options it has
	Options    int      // what its generation's better trims add over the base car
	Unticked   []string // base equipment the seller did not tick: the list may be incomplete

	// Judged against similar ads.
	Better int // similar ads it beats (ties count half, rounded down)
	Of     int // similar ads with known equipment; 0 = not judged this way
}

// Trim share thresholds: the weighted share of a generation's options a car
// has to count as near the top, or as a base car.
const (
	topTrimShare  = 0.6
	baseTrimShare = 0.2
)

// rateTrim places eq between t's base car and its fully loaded one.
func rateTrim(eq equipment, t trim) EquipmentRating {
	r := EquipmentRating{Trim: t.Name, Has: notable(eq)}
	var had, total int
	var lacking []string
	for _, f := range t.options() {
		total += features[f].weight
		r.Options++
		if eq.have[f] {
			had += features[f].weight
			r.OptionsHad++
		} else {
			lacking = append(lacking, f)
		}
	}
	slices.SortFunc(lacking, func(a, b string) int {
		return cmp.Or(cmp.Compare(features[b].weight, features[a].weight), cmp.Compare(a, b))
	})
	r.Missing = lacking[:min(4, len(lacking))]
	for _, f := range t.Base {
		if !eq.have[f] {
			r.Unticked = append(r.Unticked, f)
		}
	}
	switch share := float64(had) / float64(total); {
	case share >= topTrimShare:
		r.Level = WellEquipped
	case share <= baseTrimShare:
		r.Level = Basic
	default:
		r.Level = Average
	}
	return r
}

// RateEquipment rates c's equipment (only known once the ad page was read,
// and only when the seller ticked any) against peers of the same model.
// Without enough of those, it compares with what its class usually has at
// its age. Either way it names the usual features it lacks.
func RateEquipment(c Car, peers []Peer) (EquipmentRating, bool) {
	if len(c.Equipment) == 0 {
		return EquipmentRating{}, false
	}
	book, err := loadEquipmentBook()
	if err != nil {
		return EquipmentRating{}, false // a broken codebook fails its test; alerts still go out
	}
	eq := equipmentOf(c.Equipment)
	if t, ok := book.trimOf(c); ok {
		return rateTrim(eq, t), true
	}
	class := book.classOf(c)
	r := EquipmentRating{Class: class, Has: notable(eq)}
	for _, f := range book.expectedFor(class, c.Year) {
		if !eq.have[f] {
			r.Missing = append(r.Missing, f)
		}
	}

	var scores []int
	for _, p := range peers {
		if len(p.Equipment) > 0 {
			scores = append(scores, equipmentOf(p.Equipment).score)
		}
	}
	if len(scores) >= minEquipmentPeers {
		half := 0
		for _, s := range scores {
			switch {
			case eq.score > s:
				r.Better++
			case eq.score == s:
				half++
			}
		}
		r.Better += half / 2
		r.Of = len(scores)
		switch share := float64(r.Better) / float64(r.Of); {
		case share >= 2.0/3:
			r.Level = WellEquipped
		case share < 1.0/3:
			r.Level = Basic
		default:
			r.Level = Average
		}
		return r, true
	}

	usual := float64(usualScore(c.Year)) * book.Classes[class]
	switch {
	case float64(eq.score) >= usual*1.35:
		r.Level = WellEquipped
	case float64(eq.score) <= usual*0.65 || len(r.Missing) > 2:
		r.Level = Basic
	default:
		r.Level = Average
	}
	return r, true
}

// usualScore is roughly what a mainstream car of that model year has: newer
// cars come with more as standard. A class scales it.
func usualScore(year int) int {
	switch {
	case year < 2005:
		return 3
	case year < 2010:
		return 5
	case year < 2015:
		return 7
	case year < 2020:
		return 9
	}
	return 11
}

// notable lists the most valuable features a car has, at most six.
func notable(eq equipment) []string {
	var names []string
	for n := range eq.have {
		if !eq.covered[n] {
			names = append(names, n)
		}
	}
	slices.SortFunc(names, func(a, b string) int {
		return cmp.Or(cmp.Compare(features[b].weight, features[a].weight), cmp.Compare(a, b))
	})
	return names[:min(6, len(names))]
}

// Text is the equipment line of an alert, e.g. "Well equipped: better
// than 7 of 9 similar ads. Has climate control, 4x4, ... No reversing camera,
// which premium cars of its age usually have."
func (r EquipmentRating) Text() string { return r.TextIn(En) }

// TextIn is the equipment line in l. Judged by trims it is e.g. "Near top
// trim: has 11 of the 17 options a Volkswagen Golf 7 could have. Has ...
// Lacks panoramic roof, 4x4."
func (r EquipmentRating) TextIn(l Lang) string {
	verdict, has, lacks, unticked := r.sentences(l)
	return strings.Join(textutil.NonEmpty(verdict, has, lacks, unticked), " ")
}

// sentences are TextIn's, "" for those with nothing to say: the verdict,
// what it has, what it lacks, and what the seller may have left unticked.
func (r EquipmentRating) sentences(l Lang) (verdict, has, lacks, unticked string) {
	p := l.ph()
	switch {
	case r.Trim != "":
		verdict = p.trim[r.Level] + fmtTrim(p, r)
	case r.Of > 0:
		verdict = p.level[r.Level] + fmtBetter(p, r) + "."
	default:
		verdict = p.level[r.Level] + fmtClass(l, r) + "."
	}
	if len(r.Has) > 0 {
		has = fmt.Sprintf(p.equipHas, l.features(r.Has, ", "))
	}
	switch {
	case len(r.Missing) == 0:
	case r.Trim != "":
		lacks = fmt.Sprintf(p.trimLacks, l.features(r.Missing, ", "))
	default:
		lacks = fmt.Sprintf(p.equipMissing, l.features(r.Missing, p.equipMissingJoin), l.class(r.Class))
	}
	if len(r.Unticked) > 0 {
		unticked = fmt.Sprintf(p.trimUnticked, l.features(r.Unticked, ", "))
	}
	return verdict, has, lacks, unticked
}

// fmtBetter is ": better than 7 of 9 similar ads".
func fmtBetter(p *phrases, r EquipmentRating) string {
	return fmt.Sprintf(p.equipBetter, r.Better, r.Of)
}

// fmtClass is " for a premium car of its age (…)".
func fmtClass(l Lang, r EquipmentRating) string {
	return fmt.Sprintf(l.ph().equipClass, l.class(r.Class))
}

// fmtTrim is ": has 11 of the 17 options a Volkswagen Golf 7 could have.",
// the trim line after its label.
func fmtTrim(p *phrases, r EquipmentRating) string {
	return fmt.Sprintf(p.trimLine, r.OptionsHad, r.Options, p.aTrim(r.Trim))
}

// class names a car class in l.
func (l Lang) class(c string) string {
	if n, ok := l.ph().class[c]; ok {
		return n
	}
	return c
}

// features names equipment in l, joined by sep.
func (l Lang) features(names []string, sep string) string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = n
		if l == Lv && features[n].lv != "" {
			out[i] = features[n].lv
		}
	}
	return strings.Join(out, sep)
}
