// Package adtext reads facts from what a seller wrote about a car, in
// Latvian or Russian: who sells it, its mileage, power, defects, work done, driven
// wheels. They are plain rules over whole words (tokens.go holds the
// vocabulary), so they are cheap enough to run each time ads are rated.
//
// What a text does not say is unknown, never "no": no Flag "rust" means that
// the seller does not mention rust.
package adtext

import (
	"math"
	"slices"
	"strings"
)

// Seller is who seems to sell the car. It is a guess.
type Seller string

const (
	Dealer        Seller = "dealer"
	Private       Seller = "private"
	SellerUnknown Seller = "unknown"
)

// Drive is which wheels are driven.
type Drive string

const (
	AWD          Drive = "awd"
	FWD          Drive = "fwd"
	DriveUnknown Drive = "unknown"
)

// Flags: what a text mentions against the car.
const (
	Rust         = "rust"
	Defects      = "defects"
	NoInspection = "no_inspection"
)

// Pluses: what a text mentions for it.
const (
	ChainDone      = "chain_done"
	BeltDone       = "belt_done"
	OneOwner       = "one_owner"
	ServiceHistory = "service_history"
)

// AllFlags and AllPluses are every value there is, in the order they are
// given.
var (
	AllFlags  = []string{Rust, Defects, NoInspection}
	AllPluses = []string{ChainDone, BeltDone, OneOwner, ServiceHistory}
)

// Facts are what a text says.
type Facts struct {
	Seller    Seller
	Drive     Drive
	MileageKm float64 // 0 = not said, or said twice differently
	Power     Power
	Flags     []string
	Pluses    []string
	words     []token // see Says
}

// Read reads text; an empty one leaves everything unknown.
func Read(text string) Facts {
	ts := tokenize(text)
	return Facts{Seller: seller(ts), Drive: drive(ts), MileageKm: mileage(ts), Power: power(ts), Flags: flags(ts), Pluses: pluses(ts), words: ts}
}

// SameKm reports whether two mileages may be one: within 5%, or within the
// thousand km a site rounds to.
func SameKm(a, b float64) bool {
	d := math.Abs(a - b)
	return d <= 0.05*a || d <= 1000
}

// denied reports whether word i is said not to be so: "bez rūsas", "nav
// nekādas rūsas", "rūsas nav". A form that only follows a "no" (rūsas,
// defektu) is reached over commas too: "bez defektiem, rūsas".
func denied(ts []token, i int) bool {
	far := ts[i].is(cDenied)
	// Over a comma only when nothing else follows it: "bez avārijām, rūsas
	// perēkļi" has some.
	last := i+1 == len(ts) || ts[i+1].brk != none || ts[i+1].is(cAnd)
	for j, n := i, 0; j > 0 && n < 5; n++ {
		over := ts[j].brk
		if over == hard || over != none && (!far || !last) {
			break
		}
		j--
		t := ts[j]
		if t.is(cNo) {
			if over == soft && t.is(cNoAfter) || spent(ts, j) {
				break // "TA nav, rūsas perēkļi": that one was about the TA
			}
			hardly := j > 0 && ts[j].brk != hard && ts[j-1].is(cHardly)
			return !hardly && !slices.ContainsFunc(ts[j+1:i], func(x token) bool { return x.is(cMuch) })
		}
		if t.is(cIs) {
			break
		}
	}
	// After it: next to it, a little further when the form asks for a "no".
	reach := 1
	if far {
		reach = 3
	}
	for j := i + 1; j < len(ts) && j <= i+reach && ts[j].brk == none; j++ {
		if ts[j].is(cNoAfter) {
			hardly := ts[j-1].is(cHardly)
			much := j+1 < len(ts) && ts[j+1].brk == none && ts[j+1].is(cMuch)
			return !hardly && !much
		}
		if ts[j].is(cIs) {
			break
		}
	}
	return false
}

// spent: the "no" at j already denies the word before it: "defektu nav".
func spent(ts []token, j int) bool {
	return j > 0 && ts[j].is(cNoAfter) && ts[j].brk == none && (ts[j-1].is(cDenied) || ts[j-1].ta())
}

// near reports whether a word of class c is within n words of i on either
// side, in the same clause.
func near(ts []token, i, n int, c class) bool {
	for j := i; j > 0 && j > i-n && ts[j].brk <= capital; j-- {
		if ts[j-1].is(c) {
			return true
		}
	}
	for j := i + 1; j < len(ts) && j <= i+n && ts[j].brk <= capital; j++ {
		if ts[j].is(c) {
			return true
		}
	}
	return false
}

// at reports whether word i exists, goes on from the one before, and is of
// (one of) class c.
func at(ts []token, i int, c class) bool {
	return i > 0 && i < len(ts) && ts[i].brk <= capital && ts[i].is(c)
}

func flags(ts []token) []string {
	var rust, defects, uninspected bool
	for i, t := range ts {
		switch {
		case t.is(cRust):
			protected := at(ts, i, cRust) && (ts[i-1].is(cAgainst) || i > 1 && ts[i-1].brk <= capital && ts[i-2].is(cAgainst))
			rust = rust || !protected && !at(ts, i+1, cColour) && !denied(ts, i)
		case t.is(cBroken), t.is(cWorks) && at(ts, i, cWorks) && ts[i-1].is(cNo):
			defects = true
		case t.is(cDefect):
			defects = defects || !denied(ts, i)
		}
		uninspected = uninspected || t.ta() && noInspection(ts, i)
	}
	return pick(AllFlags, rust, defects, uninspected)
}

// noInspection: "bez TA", "nav derīgas skates", "TA nav", "skate beigusies".
// "TA bez piezīmēm" has one.
func noInspection(ts []token, i int) bool {
	if strings.HasPrefix(ts[i].w, "tehnisk") && i+1 < len(ts) && ts[i+1].brk == none && !ts[i+1].is(cInspect|cPassed|cOver|cNoAfter) {
		return false // "nav tehniskas problēmas"
	}
	for j, n := i, 0; j > 0 && n < 2 && ts[j].brk <= capital; n++ {
		j--
		if ts[j].is(cNo) {
			return !spent(ts, j)
		}
		if !ts[j].is(cPassed) && !ts[j].is(cInspection) {
			break
		}
	}
	for j := i + 1; j < len(ts) && j <= i+2 && ts[j].brk == none; j++ {
		if ts[j].is(cOver) {
			return true
		}
		if ts[j].is(cNoAfter) {
			// "TA nav" and "TA nav izieta", not "TA nav problēmu iziet".
			return j+1 == len(ts) || ts[j+1].brk != none || ts[j+1].is(cPassed)
		}
	}
	return false
}

func pluses(ts []token) []string {
	var chain, belt, owner, history bool
	for i, t := range ts {
		switch {
		case t.is(cChain):
			chain = chain || changed(ts, i)
		case t.is(cBelt):
			belt = belt || !near(ts, i, 1, cOtherBelt) && changed(ts, i)
		case t.is(cOwner):
			// "pirmais īpašnieks Latvijā" had others abroad.
			here := at(ts, i+1, cHere) || at(ts, i+2, cHere) && ts[i+1].brk <= capital // "в Латвии"
			first := at(ts, i, cOwner) && ts[i-1].is(cOne) && !denied(ts, i-1) || at(ts, i+1, cOne)
			owner = owner || first && !here
		case t.is(cBook):
			history = history || (at(ts, i, cBook) && ts[i-1].is(cService) || at(ts, i+1, cService)) && !denied(ts, i)
		}
	}
	return pick(AllPluses, chain, belt, owner, history)
}

// changed reports whether part i was replaced: "ķēde mainīta", "jauna
// ķēde", and in a list, "nomainīta eļļa, filtri, ķēde". Not "ķēde negrab",
// "ķēde nav mainīta" or "jāmaina ķēde".
func changed(ts []token, i int) bool {
	undone := func(from, to int) bool {
		return slices.ContainsFunc(ts[from:to], func(x token) bool { return x.is(cNo | cNeed) })
	}
	if at(ts, i+1, cSound) {
		return false
	}
	// After it, in its clause.
	for j := i + 1; j < len(ts) && j <= i+4 && ts[j].brk == none; j++ {
		if ts[j].is(cNo | cNeed) {
			return false
		}
		if ts[j].is(cChanged) {
			return !undone(clauseStart(ts, i), i)
		}
	}
	// Before it, in its clause.
	j := i
	for ; j > 0 && ts[j].brk == none; j-- {
		if ts[j-1].is(cChanged) && i-j < 5 {
			return !undone(clauseStart(ts, i), j-1)
		}
	}
	// As an item of a list: its clause names it and nothing else.
	end := i + 1
	for end < len(ts) && ts[end].brk == none && ts[end].is(cKit) {
		end++
	}
	if end < len(ts) && ts[end].brk == none && !ts[end].is(cAnd) || i-clauseStart(ts, i) > 1 {
		return false
	}
	for n := 0; j > 0 && n < 12 && ts[j].brk != hard; n++ {
		j--
		if ts[j].is(cNo | cNeed) {
			return false
		}
		if ts[j].is(cChanged) {
			newTA := j+1 < len(ts) && ts[j+1].ta() // "jauna TA, zobsiksna"
			return !newTA && !undone(clauseStart(ts, j), j)
		}
	}
	return false
}

func clauseStart(ts []token, i int) int {
	for i > 0 && ts[i].brk == none {
		i--
	}
	return i
}

func drive(ts []token) Drive {
	var all, front, notAll, notQuattro bool
	for i, t := range ts {
		switch {
		case t.is(cAWD), t.is(cDriven) && at(ts, i, cDriven) && (ts[i-1].is(cAllWheels) || i > 1 && ts[i-2].is(cAllWheels)):
			switch {
			case at(ts, i, t.c) && ts[i-1].is(cNo) && !spent(ts, i-1), i+1 < len(ts) && ts[i+1].brk == none && ts[i+1].is(cNoAfter):
				notAll = true
				notQuattro = notQuattro || t.is(cQuattro)
			case at(ts, i, t.c) && ts[i-1].is(cAgainst): // to swap for one
			default:
				all = true
			}
		case t.is(cFWD), t.is(cDriven) && at(ts, i, cDriven) && (ts[i-1].is(cFront) || i > 1 && ts[i-2].is(cFront)):
			front = front || !denied(ts, i)
		}
	}
	switch {
	case all && (front || notAll):
		return DriveUnknown
	case all:
		return AWD
	case front, notQuattro: // an Audi that is not quattro
		return FWD
	}
	return DriveUnknown
}

func pick(names []string, on ...bool) []string {
	var out []string
	for i, n := range names {
		if on[i] {
			out = append(out, n)
		}
	}
	return out
}
