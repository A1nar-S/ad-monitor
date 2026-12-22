package history

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/A1nar-S/advertisiment-monitoring/internal/deals/vin"
)

// synsbasenURL is a paid copy of the Danish vehicle register with every
// inspection's mileage: https://api.synsbasen.dk/v1/docs. Only a 200 counts
// against the plan's monthly requests.
const synsbasenURL = "https://api.synsbasen.dk/v1"

type synsbasen struct {
	http *http.Client
	base string
	key  string
}

// Synsbasen asks for cars that were registered in Denmark, by VIN. key is
// SYNSBASEN_API_KEY.
func Synsbasen(key string) HistoryProvider { return &synsbasen{client(), synsbasenURL, key} }

func (*synsbasen) Source() string            { return "synsbasen" }
func (*synsbasen) Handles(n vin.Number) bool { return n.Kind == vin.VIN }

func (s *synsbasen) Lookup(ctx context.Context, n vin.Number) (Report, error) {
	var a struct {
		Data struct {
			BrandAndModel       string `json:"brand_and_model"`
			FirstRegistration   string `json:"first_registration_date"`
			Mileage             int    `json:"mileage"`
			LastInspectionDate  string `json:"last_inspection_date"`
			InspectionSummaries []struct {
				Date    string `json:"date"`
				Mileage int    `json:"mileage"`
			} `json:"inspections"`
		} `json:"data"`
	}
	h := http.Header{"Authorization": {"Bearer " + s.key}, "Content-Type": {"application/json"}}
	if err := getJSON(ctx, s.http, s.base+"/vehicles/vin/"+n.Value, h, &a); err != nil {
		return Report{}, err
	}
	d := a.Data
	r := Report{Vehicle: d.BrandAndModel, Registered: d.FirstRegistration}
	for _, i := range d.InspectionSummaries {
		if i.Mileage > 0 && i.Date != "" {
			r.Readings = append(r.Readings, Reading{Date: i.Date, Km: i.Mileage})
		}
	}
	if len(r.Readings) == 0 && d.Mileage > 0 {
		r.Readings = []Reading{{Date: d.LastInspectionDate, Km: d.Mileage}}
	}
	slices.SortStableFunc(r.Readings, func(a, b Reading) int { return cmp.Compare(b.Date, a.Date) })
	if strings.TrimSpace(r.Vehicle+r.Registered) == "" && len(r.Readings) == 0 {
		return Report{}, ErrNotFound
	}
	return r, nil
}
