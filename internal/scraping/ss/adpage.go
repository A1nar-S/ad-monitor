package ss

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"

	"github.com/A1nar-S/advertisiment-monitoring/internal/events"
	"github.com/A1nar-S/advertisiment-monitoring/internal/sources"
)

// An ad's address says nothing about which ad it shows: ss.com's short
// slugs are used again, and a removed ad's page stays up. An ended ad is
// shown from the archive, and where a newer one was removed an older ad that
// had the same slug comes back. What identifies an ad is its number: the
// list's row ID, and on the page what the "compare" link adds.
var (
	adNumberRe = regexp.MustCompile(`ob\.value='(\d+)_`)
	// The archive's notice is a picture: "display time is over, the ad is in
	// the archive".
	archivedRe = regexp.MustCompile(`/img/a_[a-z]{2}\.gif$`)
	adPathRe   = regexp.MustCompile(`^/msg/(?:lv|ru|en)/(transport/cars(?:/[a-z0-9_-]+)+/[a-z0-9]+\.html)$`)
)

// adPage is a fetched ad page.
type adPage struct{ doc *goquery.Document }

func newAdPage(r io.Reader) (adPage, error) {
	doc, err := goquery.NewDocumentFromReader(r)
	if err != nil {
		return adPage{}, fmt.Errorf("parse ad page: %w", err)
	}
	return adPage{doc}, nil
}

// cell is the text of #tdo_<field ID>: a td, or a span for a price with a
// remark beside it.
func (p adPage) cell(id string) string {
	return strings.Join(strings.Fields(p.doc.Find("#tdo_"+id).First().Text()), " ")
}

// number is the ad's number (its ExternalID); "" when the page does not say
// (flats have no compare link).
func (p adPage) number() string {
	m := adNumberRe.FindStringSubmatch(attr(p.doc.Find("a#a_add").First(), "onclick"))
	if m == nil {
		return ""
	}
	return m[1]
}

// archived: the ad has ended and is only shown from the archive.
func (p adPage) archived() bool {
	found := false
	p.doc.Find("table.contacts_table img").EachWithBreak(func(_ int, s *goquery.Selection) bool {
		found = archivedRe.MatchString(attr(s, "src"))
		return !found
	})
	return found
}

// deal is the feed deal the page's heading ends in ("… / Pārdod" = sell);
// "" = another one.
func (p adPage) deal() string {
	head := text(p.doc.Find("h2.headtitle").First())
	name := strings.TrimSpace(head[strings.LastIndex(head, "/")+1:])
	for _, d := range carDeals {
		if d.Name == name {
			return d.ID
		}
	}
	return ""
}

// page GETs an ad's page. A removed ad is sources.ErrGone.
func (c *Client) page(ctx context.Context, u string) (adPage, error) {
	body, err := c.get(ctx, c.adURL(u))
	var se *StatusError
	if errors.As(err, &se) && (se.Code == http.StatusNotFound || se.Code == http.StatusGone) {
		return adPage{}, sources.ErrGone
	}
	if err != nil {
		return adPage{}, err
	}
	if !bytes.Contains(body, []byte("tdo_")) {
		return adPage{}, sources.ErrGone // ss.com shows a "removed" page with 200
	}
	return newAdPage(bytes.NewReader(body))
}

// AdURL implements sources.AdReader: a car ad's address, in any of the
// site's languages and hosts, as the list pages write it. The result is
// built on our own base, so nothing else of raw is ever fetched.
func (*Client) AdURL(raw string) (canonical, category string, ok bool) {
	raw = strings.TrimSpace(raw)
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" {
		return "", "", false
	}
	host := strings.ToLower(u.Host)
	host = strings.TrimPrefix(strings.TrimPrefix(host, "www."), "m.")
	if host != "ss.com" && host != "ss.lv" {
		return "", "", false
	}
	m := adPathRe.FindStringSubmatch(strings.ToLower(u.Path))
	if m == nil {
		return "", "", false
	}
	return baseURL + "/msg/lv/" + m[1], CategoryCars, true
}

// maxTitle is how much of an ad's text the list shows as its title.
const maxTitle = 72

// ReadAd implements sources.AdReader: the ad its own page shows, with what
// both the list and the page say of one, and whether it has ended.
func (c *Client) ReadAd(ctx context.Context, canonical string) (sources.AdPage, error) {
	p, err := c.page(ctx, canonical)
	if err != nil {
		return sources.AdPage{}, err
	}
	cb, err := CarsCodebook()
	if err != nil {
		return sources.AdPage{}, err
	}
	a := &ad{ListingDiscovered: events.ListingDiscovered{
		Source: Source, ExternalID: p.number(), URL: canonical, Location: locationSlug(canonical),
		Price: p.cell("8"), PostedAt: time.Now(), Attrs: map[string]any{},
	}}
	a.PriceValue = priceValue(a.Price)
	if src := attr(p.doc.Find("img.pic_thumbnail.isfoto").First(), "src"); src != "" {
		a.ImageURL = absolute(src)
	}
	// "Audi Q5": the make is the address's, the model what follows its name.
	if slugs := strings.Split(strings.TrimPrefix(a.Location, CarsCategory+"/"), "/"); len(slugs) > 0 {
		if m, ok := cb.MakeBySlug(slugs[0]); ok {
			if model, ok := strings.CutPrefix(p.cell("31"), m.Name+" "); ok {
				a.model = model
			}
		}
	}
	if y, _, _ := strings.Cut(p.cell("18"), " "); y != "" { // "2013 janvāris"
		if n, err := strconv.Atoi(y); err == nil {
			a.Attrs["year"] = float64(n)
		}
	}
	// "2.0 dīzelis"; the fuel is read with the rest of the page below.
	if l := strings.Trim(leadingNum.FindString(p.cell("15")), " .,"); l != "" {
		if v, err := strconv.ParseFloat(strings.Replace(l, ",", ".", 1), 64); err == nil {
			a.Attrs["engine_l"] = v
		}
	}
	if km := priceValue(p.cell("16")); km != nil { // "197 000"
		a.Attrs["mileage_km"] = *km
	}
	l := a.build()
	for k, v := range p.attrs(cb) {
		l.Attrs[k] = v
	}
	d, _ := l.Str(TextAttr)
	if r := []rune(d); len(r) > maxTitle {
		d = strings.TrimSpace(string(r[:maxTitle]))
	}
	l.Title = d
	if deal := p.deal(); deal != "" {
		l.Feed = CarsCategory + "/" + deal
		l.Fingerprint = fingerprint(asListed(l), deal)
	}
	return sources.AdPage{Listing: l, Archived: p.archived()}, nil
}

// asListed is l with its mileage as the list shows it, rounded up to a
// thousand km: what the fingerprints of stored ads are made of.
func asListed(l events.ListingDiscovered) events.ListingDiscovered {
	if km, ok := l.Num("mileage_km"); ok {
		l.Attrs = maps.Clone(l.Attrs)
		l.Attrs["mileage_km"] = math.Ceil(km/1000) * 1000
	}
	return l
}
