package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"time"

	"github.com/A1nar-S/advertisiment-monitoring/internal/events"
	"github.com/A1nar-S/advertisiment-monitoring/internal/gems"
	"github.com/A1nar-S/advertisiment-monitoring/internal/sources"
	"github.com/A1nar-S/advertisiment-monitoring/internal/subscriptions"
)

// Gems is the gem finder: every listing of a category for sale on a source,
// rated. Everyone may browse it, signed in or not; only admins start a scan.
type Gems interface {
	CheckRequest(ctx context.Context, source, category string, mode gems.Mode) error
	LatestScan(ctx context.Context, source, category string) (gems.Scan, bool, error)
	List(ctx context.Context, source, category string, q gems.Query) (gems.Page, error)
	Export(ctx context.Context, source, category string, q gems.ExportQuery) (gems.Export, error)
	At(ctx context.Context, source, category string, urls []string) (map[string]gems.Ad, error)
	Category(id string) (gems.Category, bool)
}

// GemSource is a site the finder covers and the categories it can be
// scanned for.
type GemSource struct {
	ID         string
	Name       string
	Categories []string
}

func (s *server) gemsOn() bool {
	return s.Gems != nil && len(s.GemSources) > 0 && s.RequestGemScan != nil
}

func (s *server) routeGems(mux *http.ServeMux) {
	if !s.gemsOn() {
		return
	}
	mux.Handle("GET /api/gems/sources", s.guestOK(s.gemSources))
	mux.Handle("GET /api/gems", s.guestOK(s.listGems))
	mux.Handle("GET /api/gems/export", s.guestOK(s.exportGems))
	mux.Handle("GET /api/gems/scan", s.guestOK(s.gemScan))
	if s.GemCheck != nil {
		mux.Handle("GET /api/gems/check", s.guestOK(s.checkGem))
		mux.Handle("POST /api/gems/check", s.guestOK(s.checkNumber))
		if s.History != nil {
			mux.Handle("POST /api/history", s.auth(s.lookUpHistory))
		}
	}
	mux.Handle("POST /api/gems/scan", s.auth(s.admin(s.requestGemScan)))
}

type gemCategoryJSON struct {
	ID   string    `json:"id"`
	Spec gems.Spec `json:"spec"`
}

type gemSourceJSON struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Categories []gemCategoryJSON `json:"categories"`
}

// gemSources lists the sites, each with its categories and what can be
// filtered on in each.
func (s *server) gemSources(w http.ResponseWriter, _ *http.Request, _ subscriptions.Owner) {
	out := []gemSourceJSON{}
	for _, src := range s.GemSources {
		j := gemSourceJSON{ID: src.ID, Name: src.Name, Categories: []gemCategoryJSON{}}
		for _, id := range src.Categories {
			if c, ok := s.Gems.Category(id); ok {
				j.Categories = append(j.Categories, gemCategoryJSON{ID: id, Spec: s.withCatalog(src.ID, id, c.Spec())})
			}
		}
		out = append(out, j)
	}
	writeJSON(w, http.StatusOK, out)
}

// withCatalog fills the Catalog fields' options from the source's search
// catalog: the same names the Searches tab offers (ss.com: its codebook).
func (s *server) withCatalog(source, category string, spec gems.Spec) gems.Spec {
	catalog, ok := s.Sources.Lookup(source).(sources.Catalog)
	if !ok {
		return spec
	}
	var fields []sources.FieldSpec
	for _, c := range catalog.Categories() {
		if c.ID == category {
			fields = c.Fields
		}
	}
	spec.Fields = slices.Clone(spec.Fields)
	for i, f := range spec.Fields {
		if !f.Catalog {
			continue
		}
		if j := slices.IndexFunc(fields, func(x sources.FieldSpec) bool { return x.Key == f.Key }); j >= 0 {
			spec.Fields[i].Options = fields[j].Options
		}
	}
	return spec
}

// gemTarget reads ?source= and ?category=; each defaults to the first there
// is. ok is false after answering 400.
func (s *server) gemTarget(w http.ResponseWriter, v url.Values) (source string, cat gems.Category, ok bool) {
	i := 0
	if src := v.Get("source"); src != "" {
		i = slices.IndexFunc(s.GemSources, func(g GemSource) bool { return g.ID == src })
		if i < 0 {
			writeError(w, http.StatusBadRequest, "unknown source "+strconv.Quote(src))
			return "", nil, false
		}
	}
	src := s.GemSources[i]
	id := v.Get("category")
	if id == "" {
		id = src.Categories[0]
	}
	c, found := s.Gems.Category(id)
	if !found || !slices.Contains(src.Categories, id) {
		writeError(w, http.StatusBadRequest, "unknown category "+strconv.Quote(id))
		return "", nil, false
	}
	return src.ID, c, true
}

// gemScan reports the latest scan (null before the first). Why one failed
// or stopped early is for admins: it can quote the database.
func (s *server) gemScan(w http.ResponseWriter, r *http.Request, o subscriptions.Owner) {
	source, cat, ok := s.gemTarget(w, r.URL.Query())
	if !ok {
		return
	}
	scan, ok, err := s.Gems.LatestScan(r.Context(), source, cat.ID())
	if s.fail(w, err) {
		return
	}
	if !ok {
		writeJSON(w, http.StatusOK, nil)
		return
	}
	if !o.Admin {
		scan.Error, scan.Note = "", ""
	}
	writeJSON(w, http.StatusOK, scan)
}

// requestGemScan: ?mode=full (the default: every list page read again) or
// rate (the stored listings rated again).
func (s *server) requestGemScan(w http.ResponseWriter, r *http.Request, _ subscriptions.Owner) {
	v := r.URL.Query()
	source, cat, ok := s.gemTarget(w, v)
	if !ok {
		return
	}
	mode := gems.Full
	if m := v.Get("mode"); m != "" {
		mode = gems.Mode(m)
	}
	if !slices.Contains(gems.Modes, mode) {
		writeError(w, http.StatusBadRequest, "unknown mode "+strconv.Quote(string(mode)))
		return
	}
	err := s.Gems.CheckRequest(r.Context(), source, cat.ID(), mode)
	if errors.Is(err, gems.ErrBusy) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if s.fail(w, err) {
		return
	}
	var before int64
	if last, ok, err := s.Gems.LatestScan(r.Context(), source, cat.ID()); s.fail(w, err) {
		return
	} else if ok {
		before = last.ID
	}
	pctx, cancel := context.WithTimeout(r.Context(), publishTimeout)
	err = s.RequestGemScan(pctx, events.GemScanRequested{Source: source, Category: cat.ID(), Mode: string(mode)})
	cancel()
	if s.fail(w, err) {
		return
	}
	writeJSON(w, http.StatusAccepted, s.awaitScan(r.Context(), source, cat.ID(), mode, before))
}

// awaitScan waits briefly for the scraper to record the scan just
// requested, so the page shows it at once; failing that, it is described as
// requested.
func (s *server) awaitScan(ctx context.Context, source, category string, mode gems.Mode, before int64) gems.Scan {
	for range 20 {
		if scan, ok, err := s.Gems.LatestScan(ctx, source, category); err == nil && ok && scan.ID > before {
			return scan
		}
		if !sleep(ctx, 150*time.Millisecond) {
			break
		}
	}
	return gems.Scan{Source: source, Category: category, Mode: mode, Status: "requested", RequestedAt: time.Now().UTC()}
}

// langCode is a language as the web app names one: "en", "lv".
var langCode = regexp.MustCompile(`^[a-z]{2}$`)

// maxGemParam bounds the numbers a list takes: any real price, year, km or
// page is below it, and it keeps the database's int32 offsets in range.
const maxGemParam = 1e7

// maxGemText bounds the words a list is searched for.
const maxGemText = 200

// gemParams reads the query parameters of a list or an export, remembering
// which it read and what was wrong with one.
type gemParams struct {
	v    url.Values
	read map[string]bool
	bad  string
}

func (p *gemParams) values(key string) []string {
	if p.read == nil {
		p.read = map[string]bool{}
	}
	p.read[key] = true
	return p.v[key]
}

func (p *gemParams) get(key string) string {
	if vs := p.values(key); len(vs) > 0 {
		return vs[0]
	}
	return ""
}

func (p *gemParams) flag(key string) bool {
	s := p.get(key)
	return s == "1" || s == "true"
}

func (p *gemParams) num(key string) float64 {
	s := p.get(key)
	if s == "" || p.bad != "" {
		return 0
	}
	n, err := strconv.ParseFloat(s, 64)
	if err != nil || !(n >= 0 && n <= maxGemParam) {
		p.bad = key + " must be a positive number"
		return 0
	}
	return n
}

// strict makes parameters neither read nor in others an error, as a misspelt
// filter would let everything through.
func (p *gemParams) strict(others ...string) {
	for k := range p.v {
		if !p.read[k] && !slices.Contains(others, k) {
			p.bad = "unknown parameter " + strconv.Quote(k)
		}
	}
}

// filters: ?buy=&minPrice=&maxPrice=&detailed=1&q= (words the ad's text must
// have), and the category's fields: a choice as <key>=value (repeated: any of
// them), a range as <key>_min= and <key>_max=, a list's values it must not
// have as <key>_not=value (repeated: none of them) and, where that can be
// asked, those it must as <key>=value (repeated: all of them); <key>_known=1
// where that can be asked.
func (p *gemParams) filters(spec gems.Spec) gems.Query {
	q := gems.Query{
		Buy: p.get("buy"), MinPrice: p.num("minPrice"), MaxPrice: p.num("maxPrice"), DetailedOnly: p.flag("detailed"),
		Choices: map[string][]string{}, Ranges: map[string][2]float64{}, Without: map[string][]string{}, Having: map[string][]string{}, Text: p.get("q"),
	}
	if len(q.Text) > maxGemText {
		p.bad = "q is too long"
	}
	for _, f := range spec.Fields {
		switch f.Kind {
		case gems.Choice:
			if vs := p.values(f.Key); len(vs) > 0 {
				q.Choices[f.Key] = vs
			}
		case gems.Range:
			if lo, hi := p.num(f.Key+"_min"), p.num(f.Key+"_max"); lo > 0 || hi > 0 {
				q.Ranges[f.Key] = [2]float64{lo, hi}
			}
		case gems.List:
			if vs := p.values(f.Key + "_not"); len(vs) > 0 {
				q.Without[f.Key] = vs
			}
			if f.Control == gems.Has {
				if vs := p.values(f.Key); len(vs) > 0 {
					q.Having[f.Key] = vs
				}
			}
		}
		if f.Known && p.flag(f.Key+"_known") {
			q.Known = append(q.Known, f.Key)
		}
	}
	return q
}

// listGems: ?source=&category=&sort=&page=&lang= (the reader's language, a
// two-letter code), and the filters (gemParams.filters).
func (s *server) listGems(w http.ResponseWriter, r *http.Request, _ subscriptions.Owner) {
	v := r.URL.Query()
	source, cat, ok := s.gemTarget(w, v)
	if !ok {
		return
	}
	p := gemParams{v: v}
	q := p.filters(cat.Spec())
	q.Sort, q.Page = p.get("sort"), int(p.num("page"))
	if lang := p.get("lang"); langCode.MatchString(lang) {
		q.Lang = lang
	}
	if p.bad != "" {
		writeError(w, http.StatusBadRequest, p.bad)
		return
	}
	out, err := s.Gems.List(r.Context(), source, cat.ID(), q)
	if errors.Is(err, gems.ErrBadQuery) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if s.fail(w, err) {
		return
	}
	writeJSON(w, http.StatusOK, out)
}
