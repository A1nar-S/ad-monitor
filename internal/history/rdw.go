package history

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/A1nar-S/advertisiment-monitoring/internal/deals/vin"
)

// rdwURL is the Dutch register's open data on vehicles, free and without a
// key: https://opendata.rdw.nl/d/m9d7-ebf2. It has no VINs, and no mileages:
// only whether the readings are in order and the year of the last.
const rdwURL = "https://opendata.rdw.nl/resource/m9d7-ebf2.json"

type rdw struct {
	http *http.Client
	base string
}

// RDW asks for cars that are or were registered in the Netherlands, by their
// Dutch plate.
func RDW() HistoryProvider { return &rdw{client(), rdwURL} }

func (*rdw) Source() string            { return "rdw" }
func (*rdw) Handles(n vin.Number) bool { return n.Kind == vin.Plate && n.Country == "NL" }

// rdwOdometer: anything else ("Geen oordeel", "Niet geregistreerd") is no
// judgement.
var rdwOdometer = map[string]string{"Logisch": Logical, "Onlogisch": Illogical}

func (s *rdw) Lookup(ctx context.Context, n vin.Number) (Report, error) {
	var a []struct {
		Make     string `json:"merk"`
		Model    string `json:"handelsbenaming"`
		First    string `json:"datum_eerste_toelating"` // "20110714"
		Odometer string `json:"tellerstandoordeel"`
		LastYear string `json:"jaar_laatste_registratie_tellerstand"`
	}
	q := url.Values{
		"kenteken": {n.Value},
		"$select":  {"merk,handelsbenaming,datum_eerste_toelating,tellerstandoordeel,jaar_laatste_registratie_tellerstand"},
	}
	if err := getJSON(ctx, s.http, s.base+"?"+q.Encode(), http.Header{}, &a); err != nil {
		return Report{}, err
	}
	if len(a) == 0 {
		return Report{}, ErrNotFound
	}
	v := a[0]
	r := Report{Vehicle: strings.TrimSpace(v.Make + " " + v.Model), Odometer: rdwOdometer[v.Odometer]}
	if r.Odometer == "" {
		r.Odometer = NoVerdict
	}
	r.OdometerYear, _ = strconv.Atoi(v.LastYear)
	if t, err := time.Parse("20060102", v.First); err == nil {
		r.Registered = t.Format(time.DateOnly)
	}
	return r, nil
}
