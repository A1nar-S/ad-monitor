package adtext

import (
	"math"
	"slices"
	"strings"
	"testing"
)

func TestSeller(t *testing.T) {
	for text, want := range map[string]Seller{
		"Pieejams līzings bez pirmās iemaksas":                   Dealer,
		"Доступен лизинг, гарантия":                              Dealer,
		"Iespējama samaksas daļa ar jūsu auto":                   Dealer,
		"Iespējama piemaksa":                                     Dealer,
		"Auto apskatāms autoplacī Rīgā":                          Dealer,
		"SIA Auto Plus pārdod Audi A6":                           Dealer,
		"Uzņēmums pārdod":                                        Dealer,
		"Pieņemam jūsu auto kā pirmā iemaksa":                    Dealer,
		"Piedāvājam labu auto, iespējama maiņa":                  Dealer,
		"Pārdodu auto, iespējams līzings":                        Dealer,
		"Iespējama maiņa":                                        SellerUnknown,
		"Iespējama maiņa ar piemaksu":                            SellerUnknown,
		"Возможен обмен с доплатой":                              SellerUnknown,
		"Iespējama maiņa, piemaksa":                              SellerUnknown,
		"Labs auto, TA līdz 05.2027":                             SellerUnknown,
		"Apkope veikta SIA Moller Auto":                          SellerUnknown, // SIA, but not selling
		"Audi no Āzijas (Asia)":                                  SellerUnknown, // whole words
		"Īpašnieks nav ieinteresēts":                             SellerUnknown,
		"Pārdodu savu auto, nav līzingā":                         Private,
		"Pārdodu koptu Audi A6":                                  Private,
		"Pārdod īpašnieks, iespējama maiņa":                      Private,
		"Privātpersona pārdod auto":                              Private,
		"Продаю свой автомобиль, без лизинга":                    Private,
		"Pārpircējus lūdzu netraucēt":                            Private,
		"Privātpersona. Iespējams līzings":                       SellerUnknown, // says both
		"Ceļa nodoklis nomaksāts, samaksas veids pēc vienošanās": SellerUnknown,
		"": SellerUnknown,
	} {
		if got := Read(text).Seller; got != want {
			t.Errorf("%q: seller %q, want %q", text, got, want)
		}
	}
}

func TestMileage(t *testing.T) {
	for text, want := range map[string]float64{
		"Nobraukums 147000 km":                             147000,
		"nobraukums 370 000 km":                            370000,
		"Nobraukums: 370.000 km":                           370000,
		"Reālais nobraukums ir 370'000":                    370000,
		"329tkm":                                           329000,
		"Audi A6 2.7 TDI, 329 tkm, ķēde mainīta":           329000,
		"nobraukums 329 tūkst. km":                         329000,
		"Nobraukums 329 tūkst.":                            329000,
		"пробег 297746 km":                                 297746,
		"Пробег: 297 тыс. км":                              297000,
		"297746 км пробег, все работает":                   297746,
		"160650 km Audi Q5 2, 0 Tdi Quattro":               160650,
		"Audi A6 370 000 km":                               370000,
		"Audi 6 370 000 km":                                370000,
		"Noskrējis 250 000 km":                             250000,
		"Eļļa mainīta pirms 1000km, nobraukums 370 000 km": 370000,
		"Mainīta eļļa. Nobraukums 370 000 km. Zobsiksna mainīta pie 280000km": 370000,
		"Nobraukums 5000 km": 5000,

		// A service interval, another part's distance, a warranty, a speed.
		"eļļa mainīta pirms 1000km":                            0,
		"ķēde mainīta pirms 8000km":                            0,
		"ķēde mainīta pirms 80 000 km":                         0,
		"Zobsiksna mainīta pie 280000km":                       0,
		"250 000 km nomainīta siksna":                          0,
		"Siksna mainīta pie nobraukuma 250 000 km":             0,
		"замена масла 25000 км назад":                          0,
		"ремень заменен на 250000 км":                          0,
		"Nomainīts dzinējs ar nobraukumu 120 000 km":           0,
		"Garantija līdz 200000 km":                             0,
		"10 000 km nobraukums pēc remonta":                     0,
		"Max 250 km/h, 177 zs":                                 0,
		"Patēriņš 6.5l/100km":                                  0,
		"Cena 25 000 eur":                                      0,
		"Nobraukums 120 000 miles":                             0,
		"Nobraukums 370":                                       0,
		"Tel. 29 123 456":                                      0,
		"Nobraukums neliels":                                   0,
		"Nobraukums 250 000 km, bet nobraukums ir 370 000 km!": 0, // which?
		"": 0,
	} {
		if got := Read(text).MileageKm; got != want {
			t.Errorf("%q: %v km, want %v", text, got, want)
		}
	}
}

func TestPower(t *testing.T) {
	for text, want := range map[string]Power{
		"Audi A4 1.8 Tfsi, 125kw, manuāla":              {KW: []float64{125}},
		"1.8 benzīns 88kw/120zs":                        {KW: []float64{88}},
		"Audi A4 Allroad Quattro 155 kW / 211 ZS Auto":  {KW: []float64{155}},
		"118 kw kw-160 zs, Mehānika":                    {KW: []float64{118}},
		"Tiptronic 165 kW / 221 ZS Automāts":            {KW: []float64{165}}, // English horsepower
		"1.8TFSI, quattro, 170zs. - mehāniskā":          {KW: []float64{125, 127}},
		"бензин, 180 л. с. ) Пробег: 170000":            {KW: []float64{132, 134}},
		"2.4d (120квт, 163лс), автомат":                 {KW: []float64{120}},
		"2.2D Awd(4x4) 145kw(200z. s). 100% orģ.":       {KW: []float64{145}},
		"Audi A4, S-Line, 163Kw/211Zs":                  {KW: []float64{163, 155, 157}, Disputed: true},
		"2.0 Tfsi 132Kw/179Hp + stage 1 230 hp":         {KW: []float64{132, 132, 133, 169, 172}, Disputed: true},
		"Webasto 5 kW, baterija 64 kWh":                 {},
		"Pilna bāka 50 л. Salons tīrs":                  {},
		"Nobraukums 210000 km, 2012. gads, 18 zs diski": {},
		"Jauda 125, kw nezinu":                          {},
		"":                                              {},
	} {
		got := Read(text).Power
		same := slices.EqualFunc(got.KW, want.KW, func(a, b float64) bool { return math.Round(a) == b })
		if !same || got.Disputed != want.Disputed {
			t.Errorf("%q: %+v, want %+v", text, got, want)
		}
	}
}

func TestSays(t *testing.T) {
	for _, tt := range []struct {
		text, phrase string
		want         bool
	}{
		{"Pārdodu Golf R, 199 kW", "golf r", true},
		{"Golf 6 R-Line", "golf 6 r", false},
		{"Golf R line pakete", "golf r", false},
		{"Scirocco R18 diski", "scirocco r", false},
		{"Motors CDNC.", "cdnc", true},
		{"Adaptīvā kruīzkontrole", "adaptiva kruiz*", true},
		{"kruīzkontrole", "adaptiva kruiz*", false},
		{"", "golf r", false},
		{"Nav adaptīvā kruīza", "adaptiva kruiz*", false},
		{"Adaptīvā kruīza nav", "adaptiva kruiz*", false},
		{"Maiņa pret Golf R", "golf r", false},
		{"Nav rūsas. Golf R", "golf r", true},
		{"Golf. R17 diski", "golf r", false},
	} {
		if got := Read(tt.text).Says(tt.phrase); got != tt.want {
			t.Errorf("%q says %q: %v", tt.text, tt.phrase, got)
		}
	}
}

func TestSameKm(t *testing.T) {
	for _, tt := range []struct {
		field, text float64
		same        bool
	}{
		{337000, 370000, false}, {337000, 337000, true}, {300000, 315000, true}, {300000, 315001, false},
		{300000, 280000, false}, {9000, 8200, true}, // the list rounds to a thousand
	} {
		if got := SameKm(tt.field, tt.text); got != tt.same {
			t.Errorf("SameKm(%v, %v) = %v", tt.field, tt.text, got)
		}
	}
}

func TestFlags(t *testing.T) {
	for text, want := range map[string]string{
		"Rūsa uz sliekšņiem":                        Rust,
		"Nedaudz rūsas uz arkām":                    Rust,
		"Sarūsējuši sliekšņi":                       Rust,
		"Есть ржавчина на арках":                    Rust,
		"Nav ideāls, rūsa uz arkām":                 Rust,
		"Bez defektiem, rūsa uz arkām":              Rust,
		"Gandrīz bez rūsas":                         Rust,
		"Nav daudz rūsas":                           Rust,
		"Defektu nav Rūsa uz sliekšņiem":            Rust, // the line break is lost
		"TA nav, rūsas perēkļi uz arkām":            Rust + " " + NoInspection,
		"Bez avārijām, rūsas perēkļi uz sliekšņiem": Rust,
		"Korozijas aizsardzība veikta":              "",
		"Не ржавая":                                 "",
		"Мотор не стучит, масло не течет":           "",
		"Мотор стучит":                              Defects,
		"Nav plaisu":                                "",
		"Nav tehniskas problēmas":                   "",
		"Jauna TA Nav rūsas Jaunas riepas":          "",
		"AUTO BEZ RŪSAS, TA NAV":                    NoInspection,
		"TA beidzas 05.2027":                        "",
		"TA beigsies 05.2027":                       "",
		"TA beigusies":                              NoInspection,
		"bez rūsas":                                 "",
		"без ржавчины":                              "",
		"rūsas nav":                                 "",
		"Rūsas nekur nav":                           "",
		"Ржавчины нигде нет":                        "",
		"nav nekādas rūsas":                         "",
		"Bez defektiem un rūsas":                    "",
		"Bez defektiem, rūsas":                      "",
		"Nav ne rūsas, ne defektu":                  "",
		"Nerūsējošā tērauda izpūtējs":               "",
		"Нержавеющий глушитель":                     "",
		"Apstrādāts pret rūsu":                      "",
		"Обработан от ржавчины":                     "",
		"Rūsas krāsas salons":                       "",
		"Krievu valodā, русский":                    "",
		"Ir defekti, sīkāk pa tālruni":              Defects,
		"Bojāts kreisais spārns":                    Defects,
		"Nestrādā kondicionieris":                   Defects,
		"Не работает кондиционер":                   Defects,
		"Все работает":                              "",
		"Требует ремонта, стучит":                   Defects,
		"Не битая, не крашеная":                     "",
		"Defektu nav, sēdies un brauc":              "",
		"bez defektiem":                             "",
		"Без дефектов":                              "",
		"Дефектов нет":                              "",
		"Bez bojājumiem":                            "",
		"Veikta pilna defektācija":                  "",
		"Auto bez TA":                               NoInspection,
		"TA nav":                                    NoInspection,
		"TA nav izieta":                             NoInspection,
		"Bez tehniskās apskates":                    NoInspection,
		"Nav derīgas skates":                        NoInspection,
		"Tehniskā apskate beigusies":                NoInspection,
		"Без техосмотра":                            NoInspection,
		"Техосмотра нет":                            NoInspection,
		"Jauna TA, bez aizrādījumiem":               "",
		"TA izieta bez piezīmēm":                    "",
		"Defektu nav, TA līdz 05.2027":              "",
		"Defektu nav TA līdz 05.2027":               "",
		"Bez tā nekur, nav tā kā jauns":             "", // tā, not TA
		"Bez TA, bojāts, rūsē":                      strings.Join(AllFlags, " "),
		"Auto bez defektiem. Rūsas nav. TA ir":      "",
		"":                                          "",
	} {
		if got := strings.Join(Read(text).Flags, " "); got != want {
			t.Errorf("%q: flags %q, want %q", text, got, want)
		}
	}
}

func TestPluses(t *testing.T) {
	for text, want := range map[string]string{
		"Ķēde mainīta pirms 8000km":                       ChainDone,
		"Nomainīta sadales ķēde":                          ChainDone,
		"Jauna ķēde":                                      ChainDone,
		"Mainīts ķēdes komplekts":                         ChainDone,
		"Nomainīta eļļa, filtri, ķēde, bremžu diski":      ChainDone,
		"Цепь заменена":                                   ChainDone,
		"Новая цепь":                                      ChainDone,
		"Ķēde negrab":                                     "",
		"Mainīta eļļa, ķēde negrab":                       "",
		"Mainīta eļļa ķēde negrab":                        "",
		"Ķēde nav mainīta":                                "",
		"Ķēde jāmaina":                                    "",
		"Vajag jaunu ķēdi":                                "",
		"Надо менять цепь":                                "",
		"Dzinējs ar ķēdi":                                 "",
		"Jauna TA, zobsiksna":                             "",
		"Mainīta eļļa, dzinējs ar ķēdi":                   "",
		"Mainīta zobsiksna un ūdenssūknis":                BeltDone,
		"Ремень ГРМ заменен":                              BeltDone,
		"Mainīta ģeneratora siksna":                       "",
		"Jaunas drošības siksnas":                         "",
		"Zobsiksna nav mainīta":                           "",
		"Viens īpašnieks":                                 OneOwner,
		"Auto no pirmā īpašnieka":                         OneOwner,
		"1. īpašnieks":                                    OneOwner,
		"Один хозяин":                                     OneOwner,
		"Viens īpašnieks Latvijā":                         "",
		"Один владелец в Латвии":                          "",
		"Otrais īpašnieks":                                "",
		"Nav pirmais īpašnieks":                           "",
		"Pilna servisa vēsture":                           ServiceHistory,
		"Полная история обслуживания":                     ServiceHistory,
		"Ir servisa grāmatiņa":                            ServiceHistory,
		"Nav servisa grāmatiņas":                          "",
		"Bez servisa vēstures":                            "",
		"Viens īpašnieks, servisa grāmatiņa, jauna ķēde.": ChainDone + " " + OneOwner + " " + ServiceHistory,
		"": "",
	} {
		if got := strings.Join(Read(text).Pluses, " "); got != want {
			t.Errorf("%q: pluses %q, want %q", text, got, want)
		}
	}
}

func TestDrive(t *testing.T) {
	for text, want := range map[string]Drive{
		"Audi A6 2.7 TDI quattro":       AWD,
		"Defektu nav, quattro":          AWD,
		"Defektu nav Quattro":           AWD,
		"4x4, 4Motion":                  AWD,
		"Visu riteņu piedziņa":          AWD,
		"Полный привод":                 AWD,
		"nav quattro":                   FWD,
		"Nav Quattro":                   FWD,
		"priekšpiedziņa":                FWD,
		"Priekšējo riteņu piedziņa":     FWD,
		"Передний привод":               FWD,
		"nav 4x4":                       DriveUnknown, // may be driven at the back
		"Aizmugures piedziņa":           DriveUnknown,
		"Maiņa pret 4x4":                DriveUnknown,
		"quattro, priekšējā piedziņa":   DriveUnknown, // says both
		"Labs auto, 4 riepas, 4 durvis": DriveUnknown,
		"":                              DriveUnknown,
	} {
		if got := Read(text).Drive; got != want {
			t.Errorf("%q: drive %q, want %q", text, got, want)
		}
	}
}

// Every fact is one of the values there are, whatever the text.
func FuzzRead(f *testing.F) {
	for _, s := range []string{"", "TA", "nav", "370 000 000 000", "4x", "9999999999999 km", "bez, rūsas nav - ķēde", "\xff 1. ."} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got := Read(s)
		for _, x := range got.Flags {
			if !slices.Contains(AllFlags, x) {
				t.Errorf("flag %q", x)
			}
		}
		if got.MileageKm < 0 || got.MileageKm > maxKm {
			t.Errorf("%v km", got.MileageKm)
		}
	})
}

func BenchmarkRead(b *testing.B) {
	s := strings.Repeat("Pārdodu Audi A6 2.7 TDI quattro, nobraukums 370 000 km. Bez rūsas, ķēde mainīta pirms 8000km. ", 10)
	for b.Loop() {
		Read(s)
	}
}
