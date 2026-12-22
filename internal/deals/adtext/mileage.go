package adtext

// The mileage a text gives. A labelled one ("nobraukums 370 000 km") counts
// over a bare distance ("329tkm"), and a distance that belongs to something
// else (an oil change, a warranty, another engine) not at all.

const (
	minKm     = 1000
	minBareKm = 20000 // a bare distance below it is likelier a service interval
	maxKm     = 999999
)

// distance is a number of km in a text, words from to end (not included).
type distance struct {
	from, end int
	km        float64
	unit      bool // "km" is written
}

func mileage(ts []token) float64 {
	var labelled, bare []float64
	for i := 0; i < len(ts); i++ {
		d, ok := distanceAt(ts, i)
		if !ok {
			continue
		}
		switch label := labelOf(ts, d); {
		case label >= 0:
			if d.km >= minKm && !ofSomethingElse(ts, d, label) {
				labelled = append(labelled, d.km)
			}
		case d.unit && d.km >= minBareKm && !aboutWork(ts, d):
			bare = append(bare, d.km)
		}
		i = d.end - 1
	}
	if len(labelled) > 0 {
		return agreed(labelled)
	}
	return agreed(bare)
}

// agreed is the figure all of kms agree on, 0 when they do not.
func agreed(kms []float64) float64 {
	for _, km := range kms {
		if !SameKm(kms[0], km) {
			return 0
		}
	}
	if len(kms) == 0 {
		return 0
	}
	return kms[0]
}

// distanceAt reads "147000 km", "370 000", "329tkm", "329 tūkst. km" at i.
func distanceAt(ts []token, i int) (distance, bool) {
	if !ts[i].digit {
		return distance{}, false
	}
	d := distance{from: i, km: ts[i].num, end: i + 1}
	group := func(j int) bool {
		return j < len(ts) && ts[j].brk == none && ts[j].digit && ts[j].lone && len(ts[j].raw) == 3
	}
	if ts[i].lone && len(ts[i].raw) <= 3 && ts[i].num > 0 && group(i+1) {
		if group(i + 2) {
			return distance{}, false // "6 370 000": an A6 with 370 000
		}
		d.km = d.km*1000 + ts[i+1].num
		d.end++
	}
	next := func(c class) bool {
		return d.end < len(ts) && ts[d.end].brk == none && ts[d.end].is(c)
	}
	thousands := false
	if next(cThousand) {
		if d.km < 1000 {
			d.km *= 1000
			thousands = true
		}
		d.unit = ts[d.end].w == "tkm" || ts[d.end].w == "ткм"
		d.end++
	}
	if next(cKm) {
		d.unit = true
		d.end++
	}
	// "200 km/h" is a speed, "25 000 eur" a price; miles are no km.
	if d.end < len(ts) && ts[d.end].brk == none {
		switch ts[d.end].w {
		case "h", "st", "ч", "час", "eur", "eiro", "euro", "евро", "miles", "mi", "judzes", "judzu", "миль":
			return distance{}, false
		}
	}
	if d.km > maxKm || !d.unit && !thousands && d.km < 10000 {
		return distance{}, false // "nobraukums 370" may be anything
	}
	return d, true
}

// labelOf is the word that says d is the car's mileage: up to four words
// before it, or right after it; -1 when there is none.
func labelOf(ts []token, d distance) int {
	for j, n := d.from, 0; j > 0 && n < 4 && ts[j].brk != hard; n++ {
		j--
		if ts[j].is(cLabel) {
			return j
		}
		if ts[j].digit {
			break
		}
	}
	if d.end < len(ts) && ts[d.end].brk == none && ts[d.end].is(cLabel) {
		return d.end
	}
	return -1
}

// ofSomethingElse: the labelled distance d is not the car's: "mainīta pie
// nobraukuma 250 000", "dzinējs ar nobraukumu 120 000", "nobraukums kopš
// remonta 10 000", "10 000 km nobraukums pēc remonta".
func ofSomethingElse(ts []token, d distance, label int) bool {
	for j := min(label, d.from); j < d.from; j++ {
		if j != label && ts[j].is(cAt|cWork) {
			return true
		}
	}
	first, last := min(label, d.from), max(label+1, d.end)
	if first > 0 && ts[first].brk == none {
		if ts[first-1].is(cAt) {
			return true
		}
		if ts[first-1].is(cWith) && (near(ts, first-1, 3, cEngine) || near(ts, first-1, 3, cWork)) {
			return true
		}
	}
	return last < len(ts) && ts[last].brk == none && ts[last].is(cAt|cAgo)
}

// aboutWork: the bare distance d says when something was or will be done:
// "ķēde mainīta pirms 80 000 km", "250 000 km nomainīta siksna".
func aboutWork(ts []token, d distance) bool {
	for j := d.from; j > 0 && d.from-j < 8 && ts[j].brk == none; j-- {
		if ts[j-1].is(cAt | cWork | cEngine) {
			return true
		}
	}
	for j := d.end; j < len(ts) && j < d.end+2 && ts[j].brk == none; j++ {
		if ts[j].is(cAt | cAgo | cWork) {
			return true
		}
	}
	return false
}
