package ss

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"github.com/A1nar-S/advertisiment-monitoring/internal/events"
	"github.com/A1nar-S/advertisiment-monitoring/internal/sources"
)

// EnrichableKeys implements sources.Enricher: the facts only the ad page has
// (cars: gearbox, body, ..., the full description; flats: house type), plus
// a car's fuel, which the list page sometimes omits ("-" engine).
func (*Client) EnrichableKeys() []string {
	keys := []string{"fuel", TextAttr}
	for _, load := range []func() (*Codebook, error){CarsCodebook, FlatsCodebook} {
		if cb, err := load(); err == nil {
			keys = append(keys, cb.AdKeys()...)
		}
	}
	return keys
}

// Enrich implements sources.Enricher: it reads the ad's page and adds what
// the feed table lacks. Throttled by the client's gap (WithGap). An ad whose
// address no longer shows it is sources.ErrGone.
func (c *Client) Enrich(ctx context.Context, l events.ListingDiscovered) (events.ListingDiscovered, error) {
	cb := codebookFor(l.Location)
	if cb == nil || l.URL == "" {
		return l, nil
	}
	p, err := c.page(ctx, l.URL)
	if err != nil {
		return l, err
	}
	// The page may be the archive's, or show another ad (see adpage.go): this
	// one is off the list either way, and that page's facts are not its own.
	if n := p.number(); p.archived() || n != "" && l.ExternalID != "" && n != l.ExternalID {
		return l, sources.ErrGone
	}
	attrs := p.attrs(cb)

	out := l
	out.Attrs = make(map[string]any, len(l.Attrs)+len(attrs))
	for k, v := range l.Attrs {
		out.Attrs[k] = v
	}
	// l may carry an earlier read: what the page no longer says goes.
	for _, k := range append(cb.AdKeys(), TextAttr, InspectionUntilAttr, registeredAttr, gearsAttr, seatsAttr, PhotosAttr) {
		delete(out.Attrs, k)
	}
	for k, v := range attrs {
		out.Attrs[k] = v // the ad page is the more exact one (petrol vs petrol/gas)
	}
	out.Fields = append(append([]events.Field(nil), l.Fields...), adFields(out)...)
	return out, nil
}

// adURL keeps tests' fake hosts working: an ss.com URL is re-rooted on the
// client's base.
func (c *Client) adURL(u string) string {
	if rest, ok := strings.CutPrefix(u, baseURL); ok {
		return c.base + rest
	}
	return u
}

// InspectionUntilAttr is the month a car's technical inspection runs out,
// "2027-02", read from its ad page.
const InspectionUntilAttr = "inspection_until"

const (
	// registeredAttr is the month of a car's year, "2017-09".
	registeredAttr = "registered"
	gearsAttr      = "gears"
	seatsAttr      = "seats"
)

// months are the site's names of them, in the Latvian pages every address is
// read as (AdURL).
var months = []string{"janvāris", "februāris", "marts", "aprīlis", "maijs", "jūnijs", "jūlijs", "augusts", "septembris", "oktobris", "novembris", "decembris"}

// PhotosAttr are the addresses of a car's pictures, full size, read from its
// ad page.
const PhotosAttr = "photos"

// maxPhotos is more than the site lets an ad have.
const maxPhotos = 60

var (
	inspectionRe = regexp.MustCompile(`\d{2}\.\d{4}`)
	leadingNum   = regexp.MustCompile(`^[\d.,\s]+`)
	gearsRe      = regexp.MustCompile(`\b(\d{1,2}) ātrum`) // "Automāts 6 ātrumi"
	yearMonthRe  = regexp.MustCompile(`^(\d{4}) (\pL+)$`)  // "2017 septembris"
)

// ParseAdPage reads a car ad page into codebook-named attrs.
func ParseAdPage(r io.Reader) (map[string]any, error) {
	cb, err := CarsCodebook()
	if err != nil {
		return nil, err
	}
	return parseAdPage(cb, r)
}

func parseAdPage(cb *Codebook, r io.Reader) (map[string]any, error) {
	p, err := newAdPage(r)
	if err != nil {
		return nil, err
	}
	return p.attrs(cb), nil
}

// attrs reads an ad page through cb. Cells are td#tdo_<field ID>, the same
// IDs as the search form; a car's equipment is bold (b.auto_c) under its
// group heading.
func (p adPage) attrs(cb *Codebook) map[string]any {
	doc, cell := p.doc, p.cell
	attrs := map[string]any{}
	set := func(key string, o Option, ok bool) {
		if ok {
			attrs[key] = o.Name
		}
	}

	// Plain one-option cells: "Automāts 6 ātrumi" is Automāts, "Melna
	// metālika" is Melna, "Ķieģeļu" is Ķieģeļu.
	for _, f := range cb.Fields {
		if f.From != fromAd || f.Kind != kindMulti || len(f.OptIDs) != 1 || f.Key == "inspection" {
			continue
		}
		if v := cell(f.OptIDs[0]); v != "" {
			o, ok := f.OptionPrefix(v)
			set(f.Key, o, ok)
		}
	}
	if cb.Category != CarsCategory {
		return attrs
	}

	if f, ok := cb.Field("fuel"); ok {
		// "1.6 dīzelis": the fuel follows the engine size.
		if v := leadingNum.ReplaceAllString(cell("15"), ""); v != "" {
			o, ok := f.OptionPrefix(v)
			set("fuel", o, ok)
		}
	}
	if f, ok := cb.Field("inspection"); ok {
		// A date ("02.2027") means it has one; otherwise the site says "Nav".
		switch v := cell("223"); {
		case inspectionRe.MatchString(v):
			o, ok := f.Option("Jā")
			set("inspection", o, ok)
			// "02.2027" is kept as "2027-02", for how long it still runs.
			mm, yyyy, _ := strings.Cut(inspectionRe.FindString(v), ".")
			attrs[InspectionUntilAttr] = yyyy + "-" + mm
		case v != "":
			o, ok := f.OptionPrefix(v)
			set("inspection", o, ok)
		}
	}
	if f, ok := cb.Field("region"); ok {
		o, ok := regionOption(f, contact(doc, "Vieta:"))
		set("region", o, ok)
	}
	if m := yearMonthRe.FindStringSubmatch(cell("18")); m != nil {
		if i := slices.Index(months, strings.ToLower(m[2])); i >= 0 {
			attrs[registeredAttr] = fmt.Sprintf("%s-%02d", m[1], i+1)
		}
	}
	if m := gearsRe.FindStringSubmatch(cell("35")); m != nil {
		n, _ := strconv.Atoi(m[1])
		attrs[gearsAttr] = float64(n)
	}
	if n, err := strconv.Atoi(strings.Fields(cell("1716") + " x")[0]); err == nil {
		attrs[seatsAttr] = float64(n)
	}
	if ps := photos(doc); len(ps) > 0 {
		attrs[PhotosAttr] = ps
	}
	if d := description(doc); d != "" {
		attrs[TextAttr] = d
	}

	if f, ok := cb.Field("equipment"); ok {
		var have []any
		group := ""
		doc.Find("div.auto_c_head, b.auto_c").Each(func(_ int, s *goquery.Selection) {
			if s.HasClass("auto_c_head") {
				group = text(s)
				return
			}
			name := text(s)
			if o, ok := f.Option(qualify(group, name)); ok {
				have = append(have, o.Name)
			} else if o, ok := f.Option(name); ok {
				have = append(have, o.Name)
			}
		})
		if len(have) > 0 {
			attrs["equipment"] = have
		}
	}
	return attrs
}

// photos are the addresses of the ad's pictures, full size, in its order.
func photos(doc *goquery.Document) []any {
	var out []any
	doc.Find("div.pic_dv_thumbnail a").EachWithBreak(func(_ int, s *goquery.Selection) bool {
		if u := absolute(attr(s, "href")); strings.HasPrefix(u, "https://") && !slices.Contains(out, any(u)) {
			out = append(out, u)
		}
		return len(out) < maxPhotos
	})
	return out
}

// maxText caps the description kept for keyword search.
const maxText = 4000

// description is the ad's own text: what #msg_div_msg holds before the
// options table.
func description(doc *goquery.Document) string {
	msg := doc.Find("div#msg_div_msg").First().Clone()
	msg.Find("table, div, script").Remove()
	d := strings.Join(strings.Fields(msg.Text()), " ")
	if r := []rune(d); len(r) > maxText {
		d = string(r[:maxText])
	}
	return d
}

// contact reads a line of the ad's contact block, e.g. "Vieta:" → "Rīga".
func contact(doc *goquery.Document, label string) string {
	var v string
	doc.Find("td.ads_contacts_name").EachWithBreak(func(_ int, s *goquery.Selection) bool {
		if text(s) != label {
			return true
		}
		v = text(s.Next())
		return false
	})
	return v
}

var rajAbbrev = regexp.MustCompile(`(?i)\braj\.?$`)

// regionOption maps an ad's "Vieta" to a region: car ads abbreviate the
// list's "Jelgava un rajons" to "Jelgava un raj.".
func regionOption(f *Field, v string) (Option, bool) {
	v, _, _ = strings.Cut(v, ",")
	v = rajAbbrev.ReplaceAllString(strings.TrimSpace(v), "rajons")
	if v == "" {
		return Option{}, false
	}
	return f.Option(v)
}

// adFields are the ad-page facts worth showing in a notification.
func adFields(l events.ListingDiscovered) []events.Field {
	var fs []events.Field
	for _, f := range []struct{ key, name string }{
		{"region", "📍 Location"}, {"gearbox", "🕹️ Gearbox"}, {"body", "🚙 Body"}, {"color", "🎨 Color"}, {"inspection", "🔧 Inspection"},
		{"house_type", "🏠 House"},
	} {
		if v, ok := l.Str(f.key); ok {
			fs = append(fs, field(f.name, v, true))
		}
	}
	return fs
}
