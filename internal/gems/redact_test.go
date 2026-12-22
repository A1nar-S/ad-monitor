package gems

import (
	"strings"
	"testing"
)

func TestRedact(t *testing.T) {
	// want has a * for each thing taken out.
	for text, want := range map[string]string{
		"Zvanīt 29123456, Jānis":                  "Zvanīt *, Jānis",
		"tel. 29 123 456":                         "tel. *",
		"Tālrunis: +371 29 12 34 56!":             "Tālrunis: *!",
		"(+371) 26-123-456":                       "(*",
		"00371 67123456":                          "*",
		"2 9 1 2 3 4 5 6":                         "*",
		"29.12.34.56":                             "*",
		"WhatsApp 867123456":                      "WhatsApp *",
		"тел. 8 (916) 123-45-67":                  "тел. *",
		"2011 29123456":                           "*",
		"Raksti janis.berzins@inbox.lv vai zvani": "Raksti * vai zvani",
		"janis (at) inbox.lv":                     "*",
		"VIN: WAUZZZ4F8BN012345":                  "VIN: *",
		"wauzzz4f8bn012345":                       "*",
		"VIN kods WAU ZZZ 4F8 BN0 12345.":         "VIN kods *.",
		"VIN WAUZZZ4F8BN":                         "VIN *",
		"Šasijas nr. WAUZZZ4F8BN012345":           "Šasijas nr. *",
		"AB-1234":                                 "*",
		"Auto AB1234 pārbaudiet CSDD":             "Auto * pārbaudiet CSDD",
		"numurs KS 4321, TA":                      "numurs *, TA",
		"valsts nr. ab123":                        "valsts nr. *",
		"Numurzīme: MK-77":                        "Numurzīme: *",
		"Dānijas numurs AB 12 345":                "Dānijas numurs *",
		"Lietuvā ABC 123":                         "Lietuvā *",
		"Holande 12-ABC-3":                        "Holande *",
		"Vācija B-AB 1234":                        "Vācija *",
		"JANIS@INBOX.LV":                          "*",

		// What the text is read for stays.
		"Nobraukums 297 746 km, 2011. gada jūlijs": "",
		"Nobraukums 370.000 km":                    "",
		"250 000 km 2011 2.7 TDI":                  "",
		"2011 370 000 km":                          "",
		"Cena 2 500 EUR":                           "",
		"TA līdz 25.05.2027":                       "",
		"TA līdz 2027.05.25":                       "",
		"2011-2018, 2019/2020":                     "",
		"BMW 320, BMW 530 xDrive":                  "",
		"Audi A6 2.7 TDI 140 kW":                   "",
		"CX-5, XC90, ML 320, CL500, RX350, CX-30":  "",
		"OM642, EA189, DQ250, DL501, 8HP":          "",
		"VIN pieejams, VIN pieejams 2011":          "",
		"NO 2011. GADA, TA 2027":                   "",
		"no 2011, ap 2500 eur, ab 1000 km":         "",
		"Riepas 255/35/19, 225/45 R17":             "",
		"3.0 TDI 176 kW 239 zs quattro 7 vietas":   "",
		"S-LINE, X-DRIVE, V6, 4x4":                 "",
		"Eļļa mainīta pie 280000 km":               "",
		"":                                         "",
	} {
		if want == "" {
			want = text
		}
		want = strings.ReplaceAll(want, "*", redacted)
		if got := redact(text); got != want {
			t.Errorf("%q\n got %q\nwant %q", text, got, want)
		}
	}
}

func FuzzRedact(f *testing.F) {
	for _, s := range []string{"", "VIN", "+371 29123456", "\xff@x.lv", "AB-1234 AB-1234", "12345678 12345678"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got := redact(s)
		if strings.Contains(got, "29123456") {
			t.Errorf("%q keeps the phone", s)
		}
	})
}

func BenchmarkRedact(b *testing.B) {
	s := strings.Repeat("Pārdodu Audi A6 2.7 TDI quattro, nobraukums 370 000 km. Zvanīt 29 123 456. ", 20)
	for b.Loop() {
		redact(s)
	}
}
