package deals

import (
	"strconv"
	"strings"
)

// Lang is a language the verdicts can be written in. English is the
// package's own; alerts and the gem finder show their readers theirs.
type Lang string

const (
	En Lang = "en"
	Lv Lang = "lv"
)

// Langs are the languages there are, English first.
var Langs = []Lang{En, Lv}

// phrases are every word a verdict uses, in one language. A format string
// takes its arguments in the order its English comment shows; Latvian
// reorders them with %[n] where it must.
type phrases struct {
	verdict  [6]string            // by Verdict
	buy      [4]string            // by Buy
	level    [3]string            // by Level
	trim     [3]string            // by Level
	rating   map[Rating][2]string // engine, gearbox
	mileage  [4]string            // low, usual, high, very high
	class    map[string]string
	fields   [9]string // overall, price, mileage, inspection, engine, gearbox, equipment, reliability, time on sale
	thousand string    // "k km"

	// Price: label, position, median, scope.
	priceLine       string // "%s: %s (%s; %s)"
	atMedian        string // "about the median of %d similar ads"
	belowMedian     string // "%s below the median of %d similar ads"
	aboveMedian     string // "%s above the median of %d similar ads"
	priceSuspicious string
	priceYearOnly   string

	// Mileage: label, km, age, ratio, expected km.
	mileageLine     string
	mileageFromText string             // after it
	mileageUnclear  string             // the label of an ad with two mileages
	mileageTwo      string             // label, the field's km, the text's km
	years           func(n int) string // "6 years"

	inspectionGone   string // "%s" ran-out month
	inspectionNone   string
	inspectionValid  string
	inspectionSoon   string // until, months left
	inspectionUntil  string // until, months left
	monthsLeft       func(n int) string
	reliability      [3]string          // by ReliabilityRating.level
	reliabilityLine  string             // label, fail %, years, typical %, inspection years, count, "inspections"
	inspections      func(n int) string // "inspections" after a count
	equipBetter      string             // better, of
	equipClass       string             // class
	lineClass        string             // class: the equipment line's text when judged by class
	equipHas         string             // list
	equipMissing     string             // list, class
	equipMissingJoin string             // between missing features
	trimLine         string             // had, options, trim by aTrim (after the label)
	aTrim            func(name string) string
	trimLacks        string // list
	trimUnticked     string // list

	mixedVersions [2]string // engine, gearbox: the mixed rating of one with versions
	likely        string    // "%s, most likely": an engine or gearbox told by elimination

	// Time on sale.
	days          func(n int) string // "74 days", after "at least"
	onSaleLong    string             // days
	onSaleCheap   string             // days
	onSaleCut     string             // cut
	onSaleAlsoCut string             // after either of the first two: cut

	// Why, for the overall line and the breakdown.
	whyFairPrice      string
	whySuspicious     string // gap
	whyBelow          string // gap
	whyAbove          string // gap
	whyLowKm          string
	whyVeryHighKm     string
	whyHighKm         string
	whyTwoKm          string
	whyNoInspection   string
	whyInspectionSoon string
	whyDurable        [2]string // engine, gearbox: name
	whyRisky          [2]string // engine, gearbox: name
	whyVersion        [2]string // engine, gearbox: versions by rating
	whyUpkeep         [2]string // engine, gearbox
	whyOftenFails     string
	whyRarelyFails    string
	whyWellEquipped   string
	whyBasic          string
	whyLongOnSale     string // days
	whyCheapUnsold    string // days
	whyCut            string // cut

	overallGood  string // after a good buy
	overallCheck string // after one too cheap to trust
}

var enPhrases = &phrases{
	verdict: [...]string{"Suspiciously cheap", "Steal", "Good price", "Fair", "Pricey", "Overpriced"},
	buy:     [...]string{"Likely a bad buy", "Average buy", "Potentially a good buy", "Too cheap to trust"},
	level:   [...]string{"Basic", "Average", "Well equipped"},
	trim:    [...]string{"Base trim", "Mid trim", "Near top trim"},
	rating: map[Rating][2]string{
		RatingGood: {"Good", "Good"}, RatingOK: {"OK", "OK"}, RatingRisky: {"Risky", "Risky"},
		RatingMixed: {"Depends on upkeep", "Depends on upkeep"},
	},
	mileage:  [...]string{"Low mileage", "Usual mileage", "High mileage", "Very high mileage"},
	class:    map[string]string{},
	fields:   [...]string{"Overall", "Price verdict", "Mileage verdict", "Inspection verdict", "Engine verdict", "Gearbox verdict", "Equipment verdict", "Model verdict", "Time on sale"},
	thousand: "k km",

	priceLine:       "%s: %s (%s; %s)",
	atMedian:        "about the median of %d similar ads",
	belowMedian:     "%s below the median of %d similar ads",
	aboveMedian:     "%s above the median of %d similar ads",
	priceSuspicious: ". Check for damage, a scam or a price typo.",
	priceYearOnly:   ". Mileage unknown, so compared on year only.",

	mileageLine:     "%s: %s at %s, %s× the usual %s for its age.",
	mileageFromText: " Read from the ad's text.",
	mileageUnclear:  "Mileage unclear",
	mileageTwo:      "%s: the ad's field says %s, its text %s. Ask the seller which is right, and check the car's history.",
	years:           func(n int) string { return strconv.Itoa(n) + " " + enPlural(n, "year", "years") },

	inspectionGone:  "Ran out in %s: it may not be driven until it passes again, which may need repairs.",
	inspectionNone:  "No valid technical inspection: it may not be driven until it passes, which may need repairs.",
	inspectionValid: "Valid technical inspection.",
	inspectionSoon:  "Valid until %s, but runs out soon (%s): budget for the next one.",
	inspectionUntil: "Valid until %s (%s).",
	monthsLeft: func(n int) string {
		if n == 0 {
			return "this month"
		}
		return strconv.Itoa(n) + " " + enPlural(n, "month left", "months left")
	},
	reliability:      [...]string{"Often fails inspection", "Usual at inspection", "Rarely fails inspection"},
	reliabilityLine:  "%s: %s%% of such cars (%s) fail the technical inspection at the first attempt, %s%% of all cars that age (CSDD %s, %s %s).",
	inspections:      func(n int) string { return enPlural(n, "inspection", "inspections") },
	equipBetter:      ": better than %d of %d similar ads",
	equipClass:       " for a %s car of its age (too few similar ads with known equipment to compare)",
	lineClass:        "Compared with what %s cars of its age usually have: too few similar ads with known equipment to compare.",
	equipHas:         "Has %s.",
	equipMissing:     "No %s, which %s cars of its age usually have.",
	equipMissingJoin: ", no ",
	trimLine:         ": has %d of the %d options %s could have.",
	aTrim:            enArticle,
	trimLacks:        "Lacks %s.",
	trimUnticked:     "The seller did not tick %s, which every one has, so the list may be incomplete.",

	mixedVersions: [...]string{"Depends on the version", "Depends on the version"},
	likely:        "%s, most likely",

	days:          func(n int) string { return strconv.Itoa(n) + " " + enPlural(n, "day", "days") },
	onSaleLong:    "Long on sale: unsold for at least %s. Buyers may have found something wrong, or it costs too much, so there may be room to haggle.",
	onSaleCheap:   "Cheap, yet unsold: it costs less than similar ads, but has not sold in at least %s. Others have probably looked at it and walked away, so find out why.",
	onSaleCut:     "Price cut lately: by %s in the last month, so the seller may take less still.",
	onSaleAlsoCut: " The price fell by %s in the last month, so the seller may take less still.",

	whyFairPrice:      "priced like similar ads",
	whySuspicious:     "%s below similar ads, which usually means damage, a scam or a typo",
	whyBelow:          "%s below similar ads",
	whyAbove:          "%s above similar ads",
	whyLowKm:          "low mileage for its age",
	whyVeryHighKm:     "very high mileage for its age",
	whyHighKm:         "high mileage for its age",
	whyTwoKm:          "the ad gives two mileages",
	whyNoInspection:   "no valid technical inspection",
	whyInspectionSoon: "technical inspection runs out soon",
	whyDurable:        [...]string{"durable engine (%s)", "durable gearbox (%s)"},
	whyRisky:          [...]string{"risky engine (%s)", "risky gearbox (%s)"},
	whyVersion:        [...]string{"engine depends on the version (%s)", "gearbox depends on the version (%s)"},
	whyUpkeep:         [...]string{"engine depends on its upkeep", "gearbox depends on its upkeep"},
	whyOftenFails:     "such cars often fail inspection",
	whyRarelyFails:    "such cars rarely fail inspection",
	whyWellEquipped:   "well equipped",
	whyBasic:          "basic equipment",
	whyLongOnSale:     "unsold for at least %s",
	whyCheapUnsold:    "cheap, yet unsold for at least %s",
	whyCut:            "price cut by %s lately",

	overallGood:  " Still have it inspected before paying.",
	overallCheck: " Inspect it before anything else.",
}

var lvPhrases = &phrases{
	verdict: [...]string{"Aizdomīgi lēts", "Ļoti izdevīga cena", "Laba cena", "Atbilstoša cena", "Dārgs", "Pārāk dārgs"},
	buy:     [...]string{"Visticamāk slikts piedāvājums", "Vidējs piedāvājums", "Potenciāli labs piedāvājums", "Pārāk lēts, lai uzticētos"},
	level:   [...]string{"Pamata aprīkojums", "Vidējs aprīkojums", "Labi aprīkots"},
	trim:    [...]string{"Bāzes komplektācija", "Vidēja komplektācija", "Gandrīz pilna komplektācija"},
	rating: map[Rating][2]string{
		RatingGood: {"Labs", "Laba"}, RatingOK: {"Normāls", "Normāla"}, RatingRisky: {"Riskants", "Riskanta"},
		RatingMixed: {"Atkarīgs no kopšanas", "Atkarīga no kopšanas"},
	},
	mileage: [...]string{"Mazs nobraukums", "Parasts nobraukums", "Liels nobraukums", "Ļoti liels nobraukums"},
	class: map[string]string{
		"budget": "budžeta", "mainstream": "vidējās klases", "premium": "premium klases", "luxury": "luksusa klases",
	},
	fields:   [...]string{"Kopvērtējums", "Cena", "Nobraukums", "Tehniskā apskate", "Dzinējs", "Ātrumkārba", "Aprīkojums", "Modelis apskatē", "Pārdošanas laiks"},
	thousand: " tūkst. km",

	priceLine:       "%s: %s (%s; %s)",
	atMedian:        "tuvu %d līdzīgu sludinājumu mediānai",
	belowMedian:     "%s zem %d līdzīgu sludinājumu mediānas",
	aboveMedian:     "%s virs %d līdzīgu sludinājumu mediānas",
	priceSuspicious: ". Pārbaudiet, vai nav bojājumu, krāpšanas vai kļūdas cenā.",
	priceYearOnly:   ". Nobraukums nav zināms, tāpēc salīdzināts tikai pēc gada.",

	mileageLine:     "%s: %s %s vecumā, %s× no šim vecumam parastajiem %s.",
	mileageFromText: " Nolasīts no sludinājuma teksta.",
	mileageUnclear:  "Neskaidrs nobraukums",
	mileageTwo:      "%s: sludinājuma laukā norādīti %s, tekstā — %s. Pajautājiet pārdevējam, kurš ir pareizs, un pārbaudiet auto vēsturi.",
	years:           func(n int) string { return strconv.Itoa(n) + " " + lvPlural(n, "gada", "gadu") },

	inspectionGone:  "Beidzās %s: ar to nedrīkst braukt, kamēr tā nav izieta no jauna, un tam var būt vajadzīgs remonts.",
	inspectionNone:  "Nav derīgas tehniskās apskates: ar to nedrīkst braukt, kamēr tā nav izieta, un tam var būt vajadzīgs remonts.",
	inspectionValid: "Derīga tehniskā apskate.",
	inspectionSoon:  "Derīga līdz %s, bet drīz beigsies (%s): rēķinieties ar nākamās apskates izmaksām.",
	inspectionUntil: "Derīga līdz %s (%s).",
	monthsLeft: func(n int) string {
		if n == 0 {
			return "šomēnes"
		}
		return "vēl " + strconv.Itoa(n) + " mēn."
	},
	reliability:      [...]string{"Bieži neiziet apskati", "Apskatē kā parasti", "Reti neiziet apskati"},
	reliabilityLine:  "%s: %s%% šādu auto (%s) neiziet tehnisko apskati ar pirmo reizi, no visiem šī vecuma auto — %s%% (CSDD %s, %s %s).",
	inspections:      func(n int) string { return lvPlural(n, "apskate", "apskates") },
	equipBetter:      ": labāk nekā %d no %d līdzīgiem sludinājumiem",
	equipClass:       " %s auto savam vecumam (par maz līdzīgu sludinājumu ar zināmu aprīkojumu, lai salīdzinātu)",
	lineClass:        "Salīdzināts ar to, kas parasti ir %s auto šajā vecumā: par maz līdzīgu sludinājumu ar zināmu aprīkojumu, lai salīdzinātu.",
	equipHas:         "Ir: %s.",
	equipMissing:     "Nav: %s, lai gan %s auto šajā vecumā tas parasti ir.",
	equipMissingJoin: ", ",
	trimLine:         ": ir %d no %d papildu opcijām, kādas var būt %s.",
	aTrim:            func(name string) string { return name },
	trimLacks:        "Nav: %s.",
	trimUnticked:     "Pārdevējs nav atzīmējis: %s, lai gan tas ir katram, tāpēc saraksts var būt nepilnīgs.",

	mixedVersions: [...]string{"Atkarīgs no versijas", "Atkarīga no versijas"},
	likely:        "%s, visticamāk",

	days:          func(n int) string { return strconv.Itoa(n) + " " + lvPlural(n, "dienu", "dienas") },
	onSaleLong:    "Ilgi pārdošanā: nav pārdots vismaz %s. Iespējams, pircējiem kaut kas nav paticis vai cena ir par augstu, tāpēc var būt vieta kaulēties.",
	onSaleCheap:   "Lēts, bet nav pārdots: maksā mazāk nekā līdzīgi, tomēr nav pārdots vismaz %s. Citi to, visticamāk, ir apskatījuši un atteikušies, tāpēc noskaidrojiet, kāpēc.",
	onSaleCut:     "Cena nesen samazināta: pēdējā mēnesī par %s, tāpēc pārdevējs, iespējams, piekāpsies vēl.",
	onSaleAlsoCut: " Pēdējā mēnesī cena samazināta par %s, tāpēc pārdevējs, iespējams, piekāpsies vēl.",

	whyFairPrice:      "cena kā līdzīgiem sludinājumiem",
	whySuspicious:     "%s lētāk par līdzīgiem; parasti tas nozīmē bojājumus, krāpšanu vai kļūdu",
	whyBelow:          "%s lētāk par līdzīgiem",
	whyAbove:          "%s dārgāk par līdzīgiem",
	whyLowKm:          "mazs nobraukums savam vecumam",
	whyVeryHighKm:     "ļoti liels nobraukums savam vecumam",
	whyHighKm:         "liels nobraukums savam vecumam",
	whyTwoKm:          "sludinājumā ir divi dažādi nobraukumi",
	whyNoInspection:   "nav derīgas tehniskās apskates",
	whyInspectionSoon: "tehniskā apskate drīz beigsies",
	whyDurable:        [...]string{"izturīgs dzinējs (%s)", "izturīga ātrumkārba (%s)"},
	whyRisky:          [...]string{"riskants dzinējs (%s)", "riskanta ātrumkārba (%s)"},
	whyVersion:        [...]string{"dzinējs atkarīgs no versijas (%s)", "ātrumkārba atkarīga no versijas (%s)"},
	whyUpkeep:         [...]string{"dzinējs atkarīgs no kopšanas", "ātrumkārba atkarīga no kopšanas"},
	whyOftenFails:     "šādi auto bieži neiziet apskati",
	whyRarelyFails:    "šādi auto reti neiziet apskati",
	whyWellEquipped:   "labi aprīkots",
	whyBasic:          "pamata aprīkojums",
	whyLongOnSale:     "nav pārdots vismaz %s",
	whyCheapUnsold:    "lēts, bet nav pārdots vismaz %s",
	whyCut:            "cena nesen samazināta par %s",

	overallGood:  " Pirms maksājat, tomēr ļaujiet to pārbaudīt meistaram.",
	overallCheck: " Vispirms to rūpīgi pārbaudiet.",
}

// ph is l's phrases; an unknown language gets English.
func (l Lang) ph() *phrases {
	if l == Lv {
		return lvPhrases
	}
	return enPhrases
}

// decimal writes x with one decimal, as l does: 1.9 or 1,9.
func (l Lang) decimal(x float64) string {
	s := strconv.FormatFloat(x, 'f', 1, 64)
	if l == Lv {
		s = strings.Replace(s, ".", ",", 1)
	}
	return s
}

// km writes a distance in thousands: "210k km", "210 tūkst. km".
func (l Lang) km(v float64) string { return thousands(v) + l.ph().thousand }

// kmRange writes "140–230k km", or one figure when both round the same.
func (l Lang) kmRange(lo, hi float64) string {
	s := thousands(lo)
	if h := thousands(hi); h != s {
		s += "–" + h
	}
	return s + l.ph().thousand
}

func enPlural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// enArticle puts "a" or "an" before a car's name: "an Audi A4 B8".
func enArticle(name string) string {
	if name != "" && strings.Contains("AEIO", name[:1]) {
		return "an " + name
	}
	return "a " + name
}

// lvPlural picks the Latvian form for n: one for 1, 21, 31… (not 11).
func lvPlural(n int, one, many string) string {
	if n%10 == 1 && n%100 != 11 {
		return one
	}
	return many
}
