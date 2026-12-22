// Package cars is the gem finder's car category: every car for sale rated
// by internal/deals against the stored ads like it (price, mileage for its
// age, inspection, engine, gearbox, equipment). A source takes part by
// implementing sources.CarAds (and sources.Scannable for "cars").
package cars

import (
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/A1nar-S/advertisiment-monitoring/internal/deals"
	"github.com/A1nar-S/advertisiment-monitoring/internal/deals/adtext"
	"github.com/A1nar-S/advertisiment-monitoring/internal/deals/vin"
	"github.com/A1nar-S/advertisiment-monitoring/internal/events"
	"github.com/A1nar-S/advertisiment-monitoring/internal/gems"
	"github.com/A1nar-S/advertisiment-monitoring/internal/sources"
)

// Category implements gems.Category for cars.
type Category struct{}

var (
	_ gems.Category   = Category{}
	_ gems.Identifier = Category{}
)

// ID is the sources' category ID.
func (Category) ID() string { return "cars" }

// Spec: the attrs a rated car carries (Rated.Attrs), as filters and on the
// cards. Fuel, gearbox and body are in internal/deals' words; region is the
// site's.
func (Category) Spec() gems.Spec {
	return gems.Spec{
		Fields: []gems.Field{
			{Key: "make", Kind: gems.Choice, Control: "select"},
			{Key: "model", Kind: gems.Choice, Control: "select", DependsOn: "make"},
			{Key: "year", Kind: gems.Range, Control: "range", Card: true},
			{Key: "mileage_km", Kind: gems.Range, Control: "max", Unit: "km", Card: true, Known: true},
			{Key: "engine_l", Kind: gems.Range, Control: "range", Unit: "l", Card: true},
			{Key: "fuel", Kind: gems.Choice, Control: "chips", Card: true},
			// The card shows it its own way, with price_history.
			{Key: "days_on_sale", Kind: gems.Range, Control: "range"},
			{Key: "gearbox", Kind: gems.Choice, Control: "chips", Detail: true, Card: true},
			{Key: "drive", Kind: gems.Choice, Control: "chips", Detail: true, Card: true},
			{Key: "equipment", Kind: gems.List, Control: gems.Has, Detail: true, Options: deals.EquipmentNames()},
			{Key: "body", Kind: gems.Choice, Control: "chips", Detail: true, Card: true},
			{Key: "inspection", Kind: gems.Choice, Control: "chips", Detail: true, Card: true,
				Tones: map[string]string{string(deals.Inspected): "good", string(deals.NotInspected): "bad"}},
			{Key: "region", Kind: gems.Choice, Control: "search", Detail: true, Card: true, Icon: "pin", Catalog: true},
			{Key: "seller", Kind: gems.Choice, Control: "chips", Detail: true, Card: true},
			{Key: "flags", Kind: gems.List, Control: "hide", Detail: true, Card: true, Options: []string{adtext.Rust},
				Tones: tones("bad", adtext.AllFlags)},
			{Key: "pluses", Kind: gems.List, Detail: true, Card: true, Tones: tones("good", adtext.AllPluses)},
		},
		Sorts: []gems.Sort{
			{ID: "year", Key: "year", Desc: true},
			{ID: "mileage", Key: "mileage_km"},
			{ID: "latest", Key: "days_on_sale"},
			{ID: "longest", Key: "days_on_sale", Desc: true},
		},
	}
}

// tones gives every one of values the same tone.
func tones(tone string, values []string) map[string]string {
	m := map[string]string{}
	for _, v := range values {
		m[v] = tone
	}
	return m
}

// Belongs reports whether l is a car for sale src can rate.
func (Category) Belongs(src sources.Source, l events.ListingDiscovered) bool {
	ads, ok := src.(sources.CarAds)
	return ok && ads.RateableCar(l)
}

// Brief: a car's make and model, and what its attrs say; its title when
// those are not known.
func (Category) Brief(src sources.Source, l events.ListingDiscovered) (string, map[string]any) {
	if ads, ok := src.(sources.CarAds); ok {
		if c, ok := deals.CarOf(l, ads.CarTerm); ok {
			return heading(c), attrsOf(c, l, deals.Ratings{})
		}
	}
	return l.Title, map[string]any{}
}

// Identify reads a car's VIN, or its plate. A generation the VIN tells is put
// in l for the rating.
func (Category) Identify(src sources.Source, l events.ListingDiscovered, number string) (gems.Identity, events.ListingDiscovered) {
	n, problem := vin.Read(number)
	out := gems.Identity{Kind: n.Kind, Problem: problem, Country: n.Country}
	if n.Kind != vin.VIN {
		return out, l
	}
	var c deals.Car
	if ads, ok := src.(sources.CarAds); ok {
		c, _ = deals.CarOf(l, ads.CarTerm)
	}
	id := deals.Identify(c, vin.Decode(n, time.Now()))
	out.Make, out.Model, out.Generation, out.Year, out.Conflicts = id.Make, id.Model, id.Generation, id.Year, id.Conflicts
	// The VIN of another make or model says nothing of this car.
	if id.Generation != "" && !slices.Contains(id.Conflicts, deals.OtherMake) && !slices.Contains(id.Conflicts, deals.OtherModel) {
		l.Attrs = maps.Clone(l.Attrs)
		if l.Attrs == nil {
			l.Attrs = map[string]any{}
		}
		l.Attrs[deals.VINGenerationAttr] = id.Generation
	}
	return out, l
}

func heading(c deals.Car) string { return c.Make + " " + c.Model }

// Rater rates every active car for sale among items against all of them:
// sold ones still count, their asking prices are the market.
func (Category) Rater(src sources.Source, items []gems.Item) (gems.Rater, bool) {
	ads, ok := src.(sources.CarAds)
	if !ok {
		return nil, false
	}
	r := &rater{byModel: map[string][]int{}, byPrint: map[string][]int{}, terms: ads.CarTerm, isCar: ads.RateableCar, now: time.Now()}
	for _, it := range items {
		r.cars = append(r.cars, car{item: it})
		i := len(r.cars) - 1
		r.read(i)
		if r.cars[i].ok {
			k := modelKey(r.cars[i].car)
			r.byModel[k] = append(r.byModel[k], i)
		}
		if fp := it.Listing.Fingerprint; fp != "" {
			r.byPrint[fp] = append(r.byPrint[fp], i)
		}
	}
	return r, true
}

// photosAttr is the attr an ad page's pictures are kept in.
const photosAttr = "photos"

// peerYears: similar cars are within this many model years.
const peerYears = 2

type rater struct {
	cars    []car
	byModel map[string][]int // make|model, lower-cased -> indexes into cars
	byPrint map[string][]int // fingerprint -> indexes into cars
	terms   deals.Terms
	isCar   func(events.ListingDiscovered) bool
	now     time.Time
}

type car struct {
	item gems.Item
	car  deals.Car
	peer deals.Peer
	ok   bool // a car for sale with a make, model, year and price
}

func modelKey(c deals.Car) string { return strings.ToLower(c.Make + "|" + c.Model) }

// read (re)reads car i from its listing. Its make and model never change,
// so its place in byModel holds.
func (r *rater) read(i int) {
	c := &r.cars[i]
	l := c.item.Listing
	dc, ok := deals.CarOf(l, r.terms)
	c.car, c.ok = dc, ok && r.isCar(l) && l.PriceValue != nil
	if c.ok {
		c.peer = deals.Peer{Price: dc.Price, Year: dc.Year, MileageKm: dc.MileageKm, Fuel: dc.Fuel, EngineL: dc.EngineL, Equipment: dc.Equipment}
	}
}

func (r *rater) Update(i int, it gems.Item) {
	r.cars[i].item = it
	r.read(i)
}

var buyNames = map[deals.Buy]string{deals.GoodBuy: "good", deals.AverageBuy: "average", deals.BadBuy: "bad", deals.CheckFirst: "check"}

// Rate rates car i if it is an active one with enough to go on.
func (r *rater) Rate(i int) (gems.Rated, bool) {
	c := r.cars[i]
	if !c.ok || !c.item.Active {
		return gems.Rated{}, false
	}
	var peers []deals.Peer
	for _, j := range r.byModel[modelKey(c.car)] {
		p := r.cars[j]
		if j == i || !p.ok || p.car.Year < c.car.Year-peerYears || p.car.Year > c.car.Year+peerYears {
			continue
		}
		if fp := c.item.Listing.Fingerprint; fp != "" && p.item.Listing.Fingerprint == fp {
			continue // its own earlier ad
		}
		peers = append(peers, p.peer)
	}
	since, past := c.item.Past(r.sameCar(i))
	ratings := deals.Rate(c.car, peers)
	ratings.OnSale = rateOnSale(since, r.now, c.car.Price, past, ratings.Price)
	if ratings.Price == nil && ratings.Engine == nil {
		return gems.Rated{}, false
	}
	overall, ok := ratings.Text()
	if !ok {
		return gems.Rated{}, false
	}
	b, _, _ := ratings.Overall()
	score := ratings.Score()
	x := gems.Rated{
		Item: i, Score: score, Display: deals.Display(score), Buy: buyNames[b],
		Heading: heading(c.car), Overall: overall, Fields: deals.FieldsOf(ratings),
		Candidate: deals.Candidate(ratings), Attrs: attrsOf(c.car, c.item.Listing, ratings),
	}
	if !since.IsZero() {
		// Down to a tenth, so it never says more than it was; not 0, which the
		// filters take for unknown.
		x.Attrs["days_on_sale"] = max(0.1, math.Floor(r.now.Sub(since).Hours()/24*10)/10)
	}
	if len(past) > 0 {
		x.Attrs["price_history"] = past
	}
	text, _ := c.item.Listing.Str(deals.TextAttr)
	x.Text = strings.Join([]string{x.Heading, c.item.Listing.Title, text}, " ")
	x.Description, x.Photos = text, deals.Strings(c.item.Listing.Attrs[photosAttr])
	for _, p := range ratings.Components() {
		x.Components = append(x.Components, gems.Component{
			Key: p.Key, X: p.X, Weight: p.Weight, Points: p.Points, Score: deals.DisplayPoints(p.Points, score), Why: p.Why,
		})
	}
	if ratings.Price != nil {
		d := ratings.Price.Diff
		x.PriceDiff = &d
	}
	x.Lines = linesOf(ratings, deals.En)
	// The same, for readers of the other languages.
	for _, l := range deals.Langs[1:] {
		t := gems.Text{Fields: deals.FieldsIn(ratings, l), Lines: linesOf(ratings, l), Why: map[string]string{}}
		t.Overall, _ = ratings.TextIn(l)
		for _, p := range ratings.ComponentsIn(l) {
			if p.Why != "" {
				t.Why[p.Key] = p.Why
			}
		}
		if x.Translations == nil {
			x.Translations = map[string]gems.Text{}
		}
		x.Translations[string(l)] = t
	}
	return x, true
}

// sameCar are the other ads of car i's fingerprint.
func (r *rater) sameCar(i int) []gems.Item {
	var out []gems.Item
	for _, j := range r.byPrint[r.cars[i].item.Listing.Fingerprint] {
		if j != i {
			out = append(out, r.cars[j].item)
		}
	}
	return out
}

func rateOnSale(since, now time.Time, price float64, past []gems.PastPrice, p *deals.PriceRating) *deals.OnSaleRating {
	asked := make([]deals.AskedPrice, len(past))
	for i, x := range past {
		asked[i] = deals.AskedPrice(x)
	}
	o, ok := deals.RateOnSale(since, now, price, asked, p)
	if !ok {
		return nil
	}
	return &o
}

// linesOf are the verdict lines of r in l, as the gems store them.
func linesOf(r deals.Ratings, l deals.Lang) []gems.Line {
	var out []gems.Line
	for _, ln := range deals.LinesIn(r, l) {
		g := gems.Line{
			Key: ln.Key, Tone: string(ln.Tone), Label: ln.Label, Subject: ln.Subject, Text: ln.Text,
			Has: ln.Has, Lacks: ln.Lacks, Unticked: ln.Unticked,
		}
		for _, v := range ln.Versions {
			g.Versions = append(g.Versions, gems.VersionLine{Tone: string(v.Tone), Label: v.Label, Name: v.Name, Text: v.Text})
		}
		out = append(out, g)
	}
	return out
}

// attrsOf are the Spec's values for a car, and what its description says;
// unknown ones are left out, but for seller and drive, whose "unknown" people
// can ask for.
func attrsOf(c deals.Car, l events.ListingDiscovered, r deals.Ratings) map[string]any {
	a := map[string]any{"make": c.Make, "model": c.Model, "year": float64(c.Year)}
	num := func(k string, v float64) {
		if v > 0 {
			a[k] = v
		}
	}
	str := func(k, v string) {
		if v != "" {
			a[k] = v
		}
	}
	num("mileage_km", c.MileageKm)
	if c.MileageFromText {
		a["mileage_from_text"] = true
	}
	if c.MileageInText > 0 {
		a["mileage_conflict"], a["mileage_in_text"] = true, c.MileageInText
	}
	str("generation", c.Generation)
	num("engine_l", c.EngineL)
	str("fuel", string(c.Fuel))
	str("gearbox", string(c.Gearbox))
	str("body", string(c.Body))
	if i := r.Inspection; i != nil {
		// One that ran out counts as none.
		a["inspection"] = string(map[bool]deals.Inspection{true: deals.Inspected, false: deals.NotInspected}[i.Valid])
	}
	if !c.InspectionUntil.IsZero() {
		a["inspection_until"] = c.InspectionUntil.Format("2006-01")
	}
	region, _ := l.Str("region")
	str("region", region)
	str("seller", string(c.Text.Seller))
	str("drive", string(c.Drive))
	if eq := deals.EquipmentOf(c); len(eq) > 0 { // none ticked says nothing
		a["equipment"] = eq
	}
	// Empty lists: its text was read and mentions none.
	if text, _ := l.Str(deals.TextAttr); text != "" {
		a["flags"] = append([]string{}, c.Text.Flags...)
		a["pluses"] = append([]string{}, c.Text.Pluses...)
	}
	return a
}
