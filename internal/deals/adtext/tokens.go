package adtext

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/A1nar-S/advertisiment-monitoring/internal/platform/textutil"
)

// class is what a word means to the rules, a bit each: a word can be of
// several. Rules look at classes, never at letters, so they match whole
// words only.
type class uint64

const (
	cNo         class = 1 << iota // bez, nav, без, нет: denies what follows
	cNoAfter                      // nav, нет: also denies what it comes after
	cHardly                       // gandrīz, почти: "almost no rust" is some
	cMuch                         // daudz, lielu: "not much rust" is some
	cIs                           // ir, ar, есть: ends what an earlier "no" denies
	cAgainst                      // pret, от: rust protection is no rust
	cNeed                         // jā-, vajag, надо: still to be done
	cRust                         // rūsa, sarūsējis, ржавчина
	cDefect                       // defekts, bojāts, дефект
	cBroken                       // nestrādā, jāremontē: a defect as it stands
	cWorks                        // strādā, работает: a defect after "no"
	cDenied                       // a form that follows "no" even over a comma: rūsas, defektu
	cColour                       // krāsa, цвет, aizsardzība: a rust-coloured car, rust protection
	cInspection                   // tehniskā, skate, техосмотр (TA: see token.ta)
	cInspect                      // apskate: "tehniskā" of it, not "tehniskas problēmas"
	cOver                         // beigusies, закончился
	cPassed                       // izieta, derīga, пройден
	cChain                        // ķēde, цепь
	cBelt                         // zobsiksna, ремень
	cOtherBelt                    // ģeneratora, drošības: not the timing belt
	cChanged                      // mainīta, jauna, заменена
	cSound                        // negrab, neklab: how it runs, not what was done
	cKit                          // komplekts: "ķēdes komplekts"
	cAnd                          // un, и
	cOne                          // viens, pirmais, 1, один
	cOwner                        // īpašnieks, хозяин
	cHere                         // Latvijā: one owner here says nothing of before
	cBook                         // grāmatiņa, vēsture, история
	cService                      // servisa, apkopes, сервисная
	cAWD                          // quattro, 4x4, pilnpiedziņa
	cQuattro                      // quattro: an Audi without it is driven at the front
	cFWD                          // priekšpiedziņa
	cFront                        // priekšējā, передний
	cAllWheels                    // pilnā, visu, полный
	cDriven                       // piedziņa, привод
	cLabel                        // nobraukums, odometrs, пробег
	cKm                           // km, км
	cThousand                     // tūkst., т., тыс.
	cAt                           // pirms, pie, pēc: a distance of something else
	cAgo                          // atpakaļ, назад
	cWork                         // mainīt, eļļa, apkope, garantija
	cEngine                       // dzinējs, kārba: a part with its own mileage
	cWith                         // ar, с
	cLeasing                      // līzings, autoplacis, рассрочка
	cPart                         // samaksas, nomaksa
	cShare                        // daļa, daļām
	cTopUp                        // piemaksa, доплата
	cSwap                         // maiņa, обмен
	cFirst                        // pirmā, первый
	cPayment                      // iemaksa, взнос
	cCompany                      // uzņēmums, фирма (SIA: see token.sia)
	cSells                        // pārdod, продаёт
	cWeSell                       // piedāvājam, продаём
	cISell                        // pārdodu, продаю
	cMine                         // savu, свою
	cPrivate                      // privātpersona, частник
	cReseller                     // pārpircēji, перекупы: told not to call
	cKW                           // kW, кВт
	cHP                           // zs, hp, лс (z.s. and л. с.: see horses)
)

// words are the vocabulary, folded (textutil.Fold, ё as е); a trailing *
// matches any ending. Latvian, Russian, and the English sellers mix in.
var words = map[class]string{
	cNo:         "bez nav nebija nekad ne neviena nekad* без нет не ни никакой никаких никакого",
	cNoAfter:    "nav nebija нет",
	cHardly:     "gandriz praktiski почти практически",
	cMuch:       "daudz liel* много больш*",
	cIs:         "ir ar есть имеется с со tikai только",
	cAgainst:    "pret anti от против against",
	cNeed:       "vajag vajadz* nepieciesam* vajadzetu jamain* janomain* jasamain* надо нужно нужна нужен нужны требует* необходим*",
	cRust:       "rusa rusas rusu rusai rusam rusina* ruse rusej* sarus* aizrus* izrus* caurrus* korozija korozijas koroziju rust rusty ржав* ржа ржи ржу заржав* проржав* поржав* рыжик* коррози*",
	cDefect:     "defekts defekta defekti defektu defektus defektiem defektins defektini bojats bojata bojati bojatas bojatu bojajum* sists sista sisti dauzits dauzita plais* стучит течет подтекает трещин* дефект* поврежд* неисправ* бит битый битая бита битое",
	cBroken:     "nestrada nedarbojas jaremonte jasalabo remontejams remontejama неисправен неисправна",
	cWorks:      "strada darbojas работает работают",
	cDenied:     "rusas korozijas ржавчины коррозии defektu defektiem bojajumu bojajumiem дефектов повреждений",
	cColour:     "kras* цвет* aizsardz* защит*",
	cInspection: "tehniska tehniskas tehnisko tehniskajai skate skates skati техосмотр*",
	cInspect:    "apskat* skat*",
	cOver:       "beigusies beigusas beidzies закончил* кончил* просроч* истек*",
	cPassed:     "izieta iziets iziet izgajis derig* пройден* свеж*",
	cChain:      "kede kedes kedi kedem zobkede zobkedes sadalkede цепь цепи цепью",
	cBelt:       "zobsiksn* siksna siksnas siksnu sadalsiksn* ремень ремня ремни грм",
	cOtherBelt:  "generator* kilsiksn* kondicion* drosib* stur* генератор* кондиц* безопасност* приводн*",
	cChanged: "mainita mainits mainiti mainitas nomainita nomainits nomainiti nomainitas samainita samainits samainitas apmainita nomainiju mainiju jauna jauns jauni jaunas jaunu " +
		"заменен* замена замену поменян* поменял* новая новый новые новой новую replaced changed",
	cSound:     "negrab grab grabona neklab klab kluss klusa klusi skan trok* тихо тихая гремит шумит",
	cKit:       "komplekts komplektu komplekta комплект*",
	cAnd:       "un и and",
	cOne:       "viens viena vienam vienigais vieniga pirmais pirma pirmajam 1 один одного одни первый первого единственн* one first",
	cOwner:     "ipasniek* ipasniec* saimniek* saimniec* владел* хозяи* хозяе* owner",
	cHere:      "latvija lv lr латвии",
	cBook:      "gramat* vesture vesturi vestures книж* истори* history book",
	cService:   "servis* apkop* сервис* обслуж* service",
	cAWD:       "quattro 4x4 4wd awd 4motion 4matic xdrive pilnpiedz* полноприв*",
	cQuattro:   "quattro",
	cFWD:       "prieksped* priekspiedz* fwd передноприв* переднеприв*",
	cFront:     "priekseja priekseju prieksejo prieksejie prieksejiem передний передним",
	cAllWheels: "pilna pilnu visu полный полным полного",
	cDriven:    "piedzina piedzinu piedzinas привод приводом привода",
	cLabel:     "nobraukum* nobraukts nobraukta nobraukti nobraucis nobraukusi noskrej* noskriets odometr* пробег* проехал* mileage",
	cKm:        "km kilometri kilometru км километр*",
	cThousand:  "t tukst tuks tukstosi tukstosu tkm т тыс тысяч тысячи ткм k",
	cAt:        "pirms pie pec lidz ik katrus katri kops через до после при каждые каждых before after until every",
	cAgo:       "atpakal назад ago",
	cWork:      "main* nomain* samain* ella ellas ellu apkop* garant* interval* remont* veikt* resurs* замен* помен* масл* гарант* интервал* ремонт* обслуж* сервис*",
	cEngine:    "dzinej* motor* karba atrumkarba двигател* мотор* коробк* engine",
	cWith:      "ar с with",
	cLeasing:   "lizing* autolizing* autoplac* autotirg* лизинг* рассрочк* kredit* кредит* автоплощадк* autosalons",
	cPart:      "samaksas nomaksa nomaksu nomaksas",
	cShare:     "dala dalas dalu dalam",
	cTopUp:     "piemaks* доплат*",
	cSwap:      "maina mainu mainas обмен* меняю",
	cFirst:     "pirma pirmo pirmas первый первоначальн*",
	cPayment:   "iemaks* взнос*",
	cCompany:   "uznemums firma компания фирма",
	cSells:     "pardod pardodas tirgo piedava продает предлагает",
	cWeSell:    "pardodam piedavajam продаем предлагаем",
	cISell:     "pardodu продаю",
	cMine:      "savu savs personigo personigais свой свою свое личный личное",
	cPrivate:   "privatpersona* privatipasn* частник* частное",
	cReseller:  "parpirc* uzpirc* perekup* перекуп*",
	cKW:        "kw квт",
	cHP:        "zs hp ps bhp лс zirgsp*",
}

var (
	exact    = map[string]class{}
	prefixes = map[rune][]prefix{} // by first letter
)

type prefix struct {
	s string
	c class
}

func init() {
	for c, list := range words {
		for _, w := range strings.Fields(list) {
			w = fold(w)
			if p, ok := strings.CutSuffix(w, "*"); ok {
				r, _ := utf8.DecodeRuneInString(p)
				prefixes[r] = append(prefixes[r], prefix{p, c})
			} else {
				exact[w] |= c
			}
		}
	}
}

func fold(s string) string { return strings.ReplaceAll(textutil.Fold(s), "ё", "е") }

func classOf(w string) class {
	c := exact[w]
	r, _ := utf8.DecodeRuneInString(w)
	for _, p := range prefixes[r] {
		if strings.HasPrefix(w, p.s) {
			c |= p.c
		}
	}
	return c
}

// brk is what stands between a word and the one before it.
type brk int

const (
	none    brk = iota
	capital     // only a capital letter: a line break, or a name
	soft        // a comma, a dash, brackets: a list may go on over it
	hard        // the end of a sentence, "but"
)

// token is one word or number of a text.
type token struct {
	w     string // folded
	raw   string
	c     class
	brk   brk
	num   float64 // of a whole number
	digit bool    // a whole number, thousands joined when written 370.000
	lone  bool    // digit: with no separator inside, so "000" may follow
}

func (t token) is(c class) bool { return t.c&c != 0 }

// ta: "TA" is the technical inspection; "tā" and "ta" are "that", which
// folding cannot tell from it.
func (t token) ta() bool {
	return t.raw == "TA" || t.raw == "Ta" || t.raw == "ТА" || t.is(cInspection)
}

// sia: the company form, in capitals.
func (t token) sia() bool { return t.raw == "SIA" || t.raw == "IK" || t.is(cCompany) }

// wheel are the words that begin with a digit.
var wheel = []string{"4x4", "4х4", "4wd", "4motion", "4matic"}

// abbreviations end in a full stop that ends no sentence.
var abbreviations = map[string]bool{"tukst": true, "t": true, "т": true, "тыс": true, "apt": true, "nobr": true, "g": true, "г": true, "nr": true, "km": true, "км": true}

func isWord(r rune) bool { return unicode.IsLetter(r) || r == '\'' || r == '’' }

// tokenize splits an ad's text into words and numbers with what stands
// between them.
func tokenize(s string) []token {
	s = strings.NewReplacer("T.A.", "TA ", "T/A", "TA ", "\u00a0", " ").Replace(s)
	rs := []rune(s)
	var out []token
	next := none
	add := func(t token) {
		t.brk = max(t.brk, next)
		if len(out) == 0 {
			t.brk = hard
		}
		out = append(out, t)
		next = none
	}
	for i := 0; i < len(rs); {
		r := rs[i]
		switch {
		case unicode.IsDigit(r):
			if w := wheelAt(rs[i:]); w != "" {
				add(token{w: "4x4", raw: w, c: cAWD})
				i += len([]rune(w))
				continue
			}
			t, n := number(rs[i:])
			add(t)
			i += n
		case unicode.IsLetter(r):
			j := i
			for j < len(rs) && (isWord(rs[j]) || unicode.IsDigit(rs[j])) {
				j++
			}
			raw := string(rs[i:j])
			w := fold(raw)
			t := token{w: w, raw: raw, c: classOf(w)}
			switch {
			case w == "bet" || w == "tomer" || w == "tacu" || w == "но" || w == "однако":
				next = hard
			case unicode.IsUpper(r) && len(out) > 0 && (!allCaps(raw) || !allCaps(out[len(out)-1].raw)):
				next = max(next, capital) // line breaks are gone from the text; this may be one
			}
			add(t)
			i = j
		default:
			next = max(next, breakAt(rs, i, out))
			i++
		}
	}
	return out
}

func allCaps(s string) bool { return strings.ToUpper(s) == s && strings.ToLower(s) != s }

func wheelAt(rs []rune) string {
	for _, w := range wheel {
		n := len([]rune(w))
		if len(rs) >= n && strings.EqualFold(string(rs[:n]), w) {
			return w
		}
	}
	return ""
}

// number reads digits, with thousands written 370.000 or 370'000 joined; a
// decimal (2.7) is a word, not a number.
func number(rs []rune) (token, int) {
	digits := func(i int) int {
		n := 0
		for i+n < len(rs) && unicode.IsDigit(rs[i+n]) {
			n++
		}
		return n
	}
	n := digits(0)
	val := string(rs[:n])
	t := token{digit: true, lone: true}
	for n < len(rs) && strings.ContainsRune(".,'’`", rs[n]) {
		d := digits(n + 1)
		if d == 0 {
			break
		}
		if d != 3 {
			t.digit = false // 2.7, 15.02
		}
		t.lone = false
		val += string(rs[n+1 : n+1+d])
		n += 1 + d
	}
	t.raw = string(rs[:n])
	t.w = t.raw
	if t.digit && len(val) <= 9 {
		for _, r := range val {
			t.num = t.num*10 + float64(r-'0')
		}
	} else {
		t.digit = false
	}
	t.c = classOf(t.w)
	return t, n
}

// breakAt is how much the character at i, not of a word, separates.
func breakAt(rs []rune, i int, before []token) brk {
	spaced := i > 0 && unicode.IsSpace(rs[i-1]) || i+1 < len(rs) && unicode.IsSpace(rs[i+1])
	switch rs[i] {
	case '.':
		if n := len(before); n > 0 {
			last := before[n-1]
			if abbreviations[last.w] {
				return none
			}
			// "1. īpašnieks", but not "147000. Jauna ķēde".
			for j := i + 1; last.digit && j < len(rs); j++ {
				if !unicode.IsSpace(rs[j]) {
					if unicode.IsLower(rs[j]) {
						return none
					}
					break
				}
			}
		}
		return hard
	case '!', '?', ';', '\n', '|', '•':
		return hard
	case ',', '(', ')', '+', '*', '"', '„', '“':
		return soft
	case '-', '–', '—':
		if spaced {
			return soft
		}
	}
	return none
}
