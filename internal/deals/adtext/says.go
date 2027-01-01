package adtext

import "strings"

// Says reports whether the text has phrase, whole words of folded Latin or
// Cyrillic ("golf r"); a trailing * matches any ending. Said not to be so
// ("nav Golf R") or wanted in exchange ("maiņa pret Golf R") does not count.
func (f Facts) Says(phrase string) bool {
	words := strings.Fields(phrase)
	for i := range f.words {
		if n := len(words); n > 0 && phraseAt(f.words[i:], words) && !denied(f.words, i) && !denied(f.words, i+n-1) && !wanted(f.words, i) {
			return true
		}
	}
	return false
}

// phraseAt reports whether ts begins with words, in one clause.
func phraseAt(ts []token, words []string) bool {
	if len(ts) < len(words) {
		return false
	}
	for i, w := range words {
		same := ts[i].w == w
		if p, open := strings.CutSuffix(w, "*"); open {
			same = strings.HasPrefix(ts[i].w, p)
		}
		if !same || i > 0 && ts[i].brk > capital {
			return false
		}
	}
	// "Golf R-Line" is no Golf R.
	return len(ts) == len(words) || len(words[len(words)-1]) > 1 || ts[len(words)].w != "line"
}

// wanted: word i is what the seller would swap for.
func wanted(ts []token, i int) bool {
	for j := i; j > 0 && j > i-3 && ts[j].brk <= capital; j-- {
		if ts[j-1].is(cAgainst | cSwap) {
			return true
		}
	}
	return false
}
