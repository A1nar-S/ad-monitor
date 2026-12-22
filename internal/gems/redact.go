package gems

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// redacted stands where something was taken out of a text.
const redacted = "[…]"

// redact takes phone numbers, e-mail addresses, VINs and number plates out of
// a listing's text. It rather takes out too much than too little, but leaves
// what the text is read for: mileages, prices, years, dates, models.
func redact(s string) string {
	for _, r := range redactions {
		s = replace(r.re, s, r.is)
	}
	return s
}

type redaction struct {
	re *regexp.Regexp
	// is decides on one match, given the text right before and after it; nil
	// takes them all. A match's first group, if any, is what is taken out.
	is func(match, before, after string) bool
}

var redactions = []redaction{
	{re: regexp.MustCompile(`(?i)[a-z0-9._%+-]+\s?(?:@|\(at\)|\[at\])\s?[a-z0-9-]+(?:\s?(?:\.|\(dot\)|\[dot\])\s?[a-z0-9-]+)+`)},
	// What a label announces: "VIN: WAU…" (also in groups), "valsts nr. AB 1234".
	{re: regexp.MustCompile(`(?i)(?:vin|šasij\p{L}*|virsb\p{L}* n\p{L}*|вин)(?:[ -]?(?:kods|nr|numurs|код|номер))?[\s.:#№-]*([a-z0-9](?:[ -]?[a-z0-9]){9,19})`), is: vinLike},
	{re: regexp.MustCompile(`(?i)(?:numurs|numurzīme\p{L}*|numura zīme\p{L}*|(?:valsts|reģ|reg)\p{L}*\.? ?nr|гос\.? ?номер|номер)[\s.:#№-]*([a-z0-9]{1,3}[ -]?[a-z0-9]{1,4}(?:[ -]?[a-z0-9]{1,3})?)`), is: plateLike},
	{re: regexp.MustCompile(`[A-Za-z0-9]{16,18}`), is: func(m, before, after string) bool {
		return alone(before, after) && hasDigits(4)(m, before, after) && strings.ContainsFunc(m, unicode.IsLetter)
	}},
	// Phones: with a country code, after "tel.", and by themselves.
	{re: regexp.MustCompile(`(?:\+|00)[ (]*\d(?:[ ()./-]{0,3}\d){7,14}`), is: func(_, before, _ string) bool { return !endsInDigit(before) }},
	{re: regexp.MustCompile(`(?i)(?:tel|tālr|talr|mob|zvan|whats|viber|telegram|тел|моб|звон)[\p{L}]*[^\p{L}\d]{0,5}(\d(?:[ ()./-]{0,3}\d){5,14})`)},
	{re: regexp.MustCompile(`\d(?:[ ./-]{0,3}\d){7,}`), is: phone},
	// Plates: German B-AB 1234; Latvian AB-1234, AB 1234; Danish AB 12 345;
	// Lithuanian and Estonian ABC 123, 123 ABC; Dutch 12-ABC-3.
	{re: regexp.MustCompile(`[A-ZÄÖÜ]{1,3}-[A-Z]{1,2} ?\d{1,4}`), is: func(_, before, after string) bool { return alone(before, after) && !unit(after) }},
	{re: regexp.MustCompile(`(?i)[a-z]{2}[ -]?\d{3,4}`), is: twoLetterPlate},
	{re: regexp.MustCompile(`[A-Z]{2} ?\d{2} ?\d{3}`), is: func(_, before, after string) bool { return alone(before, after) && !unit(after) }},
	{re: regexp.MustCompile(`[A-Z]{3}[ -]?\d{3}|\d{3}[ -]?[A-Z]{3}`), is: threeLetterPlate},
	{re: regexp.MustCompile(`[A-Z0-9]{1,3}-[A-Z0-9]{2,3}-[A-Z0-9]{1,2}`), is: func(m, before, after string) bool {
		return alone(before, after) && hasDigits(1)(m, before, after) && strings.ContainsFunc(m, unicode.IsLetter)
	}},
}

func replace(re *regexp.Regexp, s string, is func(match, before, after string) bool) string {
	var b strings.Builder
	at := 0
	for at < len(s) {
		m := re.FindStringSubmatchIndex(s[at:])
		if m == nil {
			break
		}
		from, to := at+m[0], at+m[1]
		if len(m) > 2 && m[2] >= 0 {
			from, to = at+m[2], at+m[3]
		}
		if from < to && (is == nil || is(s[from:to], s[:from], s[to:])) {
			b.WriteString(s[at:from])
			b.WriteString(redacted)
			at = to
			continue
		}
		// Not one: look again from its next letter.
		_, n := utf8.DecodeRuneInString(s[at+m[0]:])
		b.WriteString(s[at : at+m[0]+n])
		at += m[0] + n
	}
	b.WriteString(s[at:])
	return b.String()
}

// alone reports whether a match is a word of its own.
func alone(before, after string) bool {
	l, _ := utf8.DecodeLastRuneInString(before)
	r, _ := utf8.DecodeRuneInString(after)
	in := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	return (before == "" || !in(l)) && (after == "" || !in(r))
}

func endsInDigit(s string) bool { return s != "" && isDigit(s[len(s)-1]) }

func isDigit(b byte) bool { return '0' <= b && b <= '9' }

func digitsOf(s string) string {
	return strings.Map(func(r rune) rune {
		if r < '0' || r > '9' {
			return -1
		}
		return r
	}, s)
}

func hasDigits(n int) func(match, before, after string) bool {
	return func(m, _, _ string) bool { return len(digitsOf(m)) >= n }
}

var (
	date  = regexp.MustCompile(`^(?:\d{1,2}[./-]\d{1,2}[./-](?:19|20)\d{2}|(?:19|20)\d{2}[./-]\d{1,2}[./-]\d{1,2})$`)
	years = regexp.MustCompile(`^(?:(?:19|20)\d{2}[ ./-]*)+$`)
	// thousands: "297 746", "2 500", with more numbers beside them.
	thousands = regexp.MustCompile(`^\d{1,3}(?:[ .]\d{3})+$`)
)

// phone: a run of digits is a number to call when it is long, or eight
// digits as Latvia's are (2… and 6…). Dates and years are not.
func phone(m, before, after string) bool {
	if endsInDigit(before) || after != "" && isDigit(after[0]) || date.MatchString(m) || years.MatchString(m) || thousands.MatchString(m) {
		return false
	}
	if d := digitsOf(m); len(d) == 8 && (d[0] == '2' || d[0] == '6') || d == m {
		return true
	}
	// Longer: other numbers may stand beside it ("2011 29 123 456"). Only
	// mileages and prices in a row are none.
	return !thousandsRow(m)
}

// thousandsRow: "250 000 2011", "2015 180 000": numbers side by side.
func thousandsRow(m string) bool {
	groups := strings.FieldsFunc(m, func(r rune) bool { return r < '0' || r > '9' })
	for len(groups) > 0 {
		n := 1
		if len(groups[0]) <= 3 {
			for n < len(groups) && len(groups[n]) == 3 {
				n++
			}
			if n == 1 {
				return false
			}
		} else if !years.MatchString(groups[0]) {
			return false
		}
		groups = groups[n:]
	}
	return true
}

// notPlates are two letters before digits that are a model, an engine, a
// gearbox or a word, not a plate.
var notPlates = strings.Fields("ML CL SL GL CT IS GS LS ES NX RX UX LX GX LC RC EV TT RS QX FX EX JX CX XC DS MX HR CR BR FR ID SQ OM EA EN EP DQ DL VL MQ AL HP GT " +
	"NO UN IR AR UZ PA PĒ BE TO TA KA JA LV LT EE RU EU KW NM ZS CC DB PZ CA AP GD GB ON OR SE")

func twoLetterPlate(m, before, after string) bool {
	if !alone(before, after) || unit(after) {
		return false
	}
	letters, digits := strings.ToUpper(m[:2]), digitsOf(m)
	if m[:2] != letters { // "ab-1234", "ab1234", but "no 2011", "ap 2500"
		return !strings.Contains(m, " ") && len(digits) == 4 && !slices.Contains(notPlates, letters)
	}
	return !slices.Contains(notPlates, letters)
}

var notLongPlates = strings.Fields("BMW TDI HDI CDI DCI JTD TSI TFS FSI TFI GTI GTD CRD DTI SDI VAZ UAZ GAZ ZAZ MAN DAF DSG ABS ESP SUV EUR USD AMG KIA VIN PVN GLA GLB GLC GLE GLS CLA CLS CLK SLK MPV " +
	"MAX TOP NEW NAV BEZ VAR PAR LĪD PĒC AIR AWD FWD RWD LED LPG CNG KWH LTD PRO SKN CAN OBD RPM SIA")

func threeLetterPlate(m, before, after string) bool {
	letters := strings.TrimFunc(m, func(r rune) bool { return !unicode.IsLetter(r) })
	return alone(before, after) && !unit(after) && !slices.Contains(notLongPlates, letters)
}

var longWord = regexp.MustCompile(`\p{L}{7}`)

// vinLike: after "VIN", a number, whole or not, rather than words.
func vinLike(m, before, after string) bool {
	return hasDigits(2)(m, before, after) && !longWord.MatchString(m)
}

func plateLike(m, before, after string) bool {
	return hasDigits(2)(m, before, after) && !unit(after)
}

var unitRe = regexp.MustCompile(`^\s?(?i:km|tkm|tūkst|eur|€|kw|zs|hp|nm|kg|cm|mm|л|км|тыс|евро|gad|g\.|год)`)

// unit: what follows says the number before it is an amount.
func unit(after string) bool { return unitRe.MatchString(after) }
