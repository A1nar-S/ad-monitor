package adtext

import "math"

// The engine power a text gives: "125 kW", "170 zs", "125kw/170zs",
// "180 л. с.".

const (
	minKW = 30 // less is a heater or a charger
	maxKW = 600
	// Sellers convert by either horsepower: 165 kW is 224 of the metric ones
	// papers use and 221 of the English.
	kwPerPS = 0.7355
	kwPerHP = 0.7457
	// sameKW is how far apart two figures of one engine may be: they round by
	// hand ("132 kW / 177 zs").
	sameKW = 3
)

// Power is what a text says of the engine's power.
type Power struct {
	// KW is every figure it may mean: the one in kW or, when only horsepower
	// is given, that by either unit. None = not said.
	KW []float64
	// Disputed: the text gives figures that cannot be one engine's (a tuned
	// one's before and after, a typo). KW has them all.
	Disputed bool
}

func power(ts []token) Power {
	var kw, hp []float64
	for i, t := range ts {
		if !t.digit || !t.lone || i+1 == len(ts) || ts[i+1].brk > capital {
			continue
		}
		switch {
		case ts[i+1].is(cKW):
			if t.num >= minKW && t.num <= maxKW {
				kw = append(kw, t.num)
			}
		case ts[i+1].is(cHP), horses(ts, i+1):
			if p := t.num * kwPerPS; p >= minKW && p <= maxKW {
				hp = append(hp, p, t.num*kwPerHP)
			}
		}
	}
	all := append(kw, hp...)
	if len(all) == 0 {
		return Power{}
	}
	for _, p := range kw {
		if math.Abs(p-all[0]) > sameKW {
			return Power{KW: all, Disputed: true}
		}
	}
	for i := 0; i < len(hp); i += 2 {
		if all[0] < hp[i]-sameKW || all[0] > hp[i+1]+sameKW {
			return Power{KW: all, Disputed: true}
		}
	}
	if len(kw) > 0 {
		return Power{KW: kw[:1]}
	}
	return Power{KW: hp[:2]}
}

// horses: "z.s.", "л. с." from word i on, which the full stops part.
func horses(ts []token, i int) bool {
	if i+1 >= len(ts) {
		return false
	}
	a, b := ts[i].w, ts[i+1].w
	return a == "z" && b == "s" || a == "л" && b == "с"
}
