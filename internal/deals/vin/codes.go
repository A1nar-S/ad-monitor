package vin

import "strings"

type maker struct {
	makes []string
	years bool // position 10 is the model year
}

// makers are the makers by a VIN's first three characters.
var makers = func() map[string]maker {
	out := map[string]maker{}
	for _, m := range []struct {
		makes string
		years bool
		codes string
	}{
		// These put the model year in position 10 in Europe too. The others
		// do so in North America only, where it is the law, so theirs is not
		// read: a wrong year is worse than none.
		{"Audi", true, "WAU WA1 WUA TRU"},
		{"Volkswagen", true, "WVW WVG WV1 WV2 WV3 1VW 3VW 9BW"},
		{"Skoda", true, "TMB"},
		{"Seat|Cupra", true, "VSS"},
		{"Porsche", true, "WP0 WP1"},
		{"Bentley", true, "SCB"},
		{"Lamborghini", true, "ZHW"},
		{"Volvo", true, "YV1 YV4 LYV"},
		{"Saab", true, "YS3"},
		{"Jaguar", true, "SAJ SAD"},
		{"Land Rover", true, "SAL"},
		{"Opel|Vauxhall|Chevrolet", true, "W0L"},
		{"Tesla", true, "5YJ 7SA LRW XP7"},

		{"Opel|Vauxhall", false, "W0V"},
		{"BMW|Alpina", false, "WBA WBS WBX WBY 4US 5UX 5UM 5YM"},
		{"Mini", false, "WMW"},
		{"Rolls Royce", false, "SCA"},
		{"Mercedes|Maybach", false, "WDB WDD WDC WDF W1K W1N W1V 4JG 55S WMX VSA"},
		{"Smart", false, "WME"},
		{"Ford", false, "WF0 NM0 1FA 1FB 1FD 1FM 1FT 2FA 2FM 3FA"},
		{"Lincoln", false, "1LN 5LM 2LM"},
		{"Toyota", false, "JTD JTE JTM JTN JT1 JT2 JT3 JT4 SB1 NMT VNK 4T1 4T3 5TD 5TF 2T1 2T3"},
		{"Lexus", false, "JTH JTJ JT6 JT8 58A 2T2"},
		{"Nissan|Infinity", false, "JN1 JN8 SJN SJK VSK 1N4 1N6 3N1 5N1 JNK"},
		{"Mazda", false, "JMZ JM1 JM3 JM7 1YV 4F2 4F4"},
		{"Honda", false, "JHM JHL SHH SHS NLA 1HG 2HG 2HK 5FN 5J6 7FA"},
		{"Acura", false, "JH4 19U 5J8 2HN"},
		{"Subaru", false, "JF1 JF2 4S3 4S4"},
		{"Mitsubishi", false, "JMB JMY JA3 JA4 4A3 4A4 XMC MMC"},
		{"Suzuki", false, "JSA TSM MA3 VSE"},
		{"Hyundai", false, "KMH KMF KM8 TMA NLH 5NP 5NM"},
		{"Kia", false, "KNA KNB KNC KND KNE U5Y U6Y 5XX 5XY"},
		{"SsangYong", false, "KPT KPB"},
		{"Chevrolet|Daewoo", false, "KL1 KLA 1G1 1GN 1GC 2G1 3GN"},
		{"Cadillac", false, "1G6 1GY"},
		{"Gmc", false, "1GK 1GT"},
		{"Chrysler|Dodge|Jeep|Lancia|Fiat", false, "1C3 1C4 2C3 2C4 3C3 3C4 1C8 2C8"},
		{"Dodge", false, "1B3 2B3 1D4 1D8 2D4 2D8"},
		{"Jeep", false, "1J4 1J8 ZAC"},
		{"Peugeot", false, "VF3 VR3"},
		{"Citroen|DS", false, "VF7 VR7 VR1"},
		{"Renault|Dacia", false, "VF1 VF2"},
		{"Dacia|Renault", false, "UU1"},
		{"Fiat|Abarth", false, "ZFA"},
		{"Alfa Romeo", false, "ZAR ZAS"},
		{"Lancia", false, "ZLA"},
		{"Ferrari", false, "ZFF"},
		{"Maserati", false, "ZAM"},
		{"Lada|Vaz|Niva", false, "XTA"},
		{"Gaz", false, "XTH"},
		{"Uaz", false, "XTT"},
		{"Mg", false, "LSJ"},
	} {
		for _, c := range strings.Fields(m.codes) {
			out[c] = maker{strings.Split(m.makes, "|"), m.years}
		}
	}
	return out
}()

// models are the VW Group's by make and model code, positions 7 and 8. One
// that is missing is only not told; a wrong one accuses an honest ad. So
// "Coupe", "Cabrio" and "Quattro", which a site lists as models too, are left
// out: sellers put any such Audi there.
var models = map[string]map[string]Model{
	"Audi": codes(
		"8A|80 / 90|80,90", "89|80 / 90|80,90", "8B|Coupe|80,S2", "8C|80|80", "8G|80 Cabriolet|80",
		"44|100 / 200|100,200", "4A|100 / A6|A6,100,S4,S6|C4", "4C|V8|V8",
		"8D|A4|A4,S4,RS4|B5", "8E|A4|A4,S4,RS4|B6,B7", "8H|A4 Cabriolet|A4,S4,RS4|B6,B7",
		"8K|A4|A4,S4,RS4,Allroad|B8", "8W|A4|A4,S4,RS4,Allroad|B9", "F4|A4|A4,S4,RS4,Allroad|B9",
		"8T|A5|A5,S5,RS5|8T", "8F|A5 Cabriolet|A5,S5,RS5|8T", "F5|A5|A5,S5,RS5|F5",
		"4B|A6|A6,S6,RS6,Allroad|C5", "4F|A6|A6,S6,RS6,Allroad|C6", "4G|A6 / A7|A6,S6,RS6,A7,S7,RS7,Allroad|C7",
		"4K|A6 / A7|A6,S6,RS6,A7,S7,RS7,Allroad|C8", "F2|A6 / A7|A6,S6,RS6,A7,S7,RS7,Allroad|C8",
		"4D|A8|A8,S8", "4E|A8|A8,S8", "4H|A8|A8,S8", "F8|A8|A8,S8",
		"8L|A3|A3,S3", "8P|A3|A3,S3,RS3", "8V|A3|A3,S3,RS3", "GY|A3|A3,S3,RS3",
		"8X|A1|A1", "GB|A1|A1", "8Z|A2|A2", "GA|Q2|Q2", "8U|Q3|Q3", "F3|Q3|Q3", "8R|Q5|Q5", "FY|Q5|Q5",
		"4L|Q7|Q7", "4M|Q7|Q7,Q8", "8N|TT|TT", "8J|TT|TT", "FV|TT|TT",
	),
	"Volkswagen": codes(
		"17|Golf|Golf 1", "19|Golf / Jetta|Golf 2,Jetta", "1G|Golf / Jetta|Golf 2,Jetta",
		"1H|Golf / Vento|Golf 3,Golf Variant,Vento,Jetta", "1E|Golf Cabriolet|Golf 3,Golf 4",
		"1J|Golf / Bora|Golf 4,Golf Variant,Bora,Jetta", "1K|Golf / Jetta|Golf 5,Golf 6,Golf Variant,Golf Plus,Jetta,Scirocco",
		"5K|Golf|Golf 6", "AJ|Golf|Golf 5,Golf 6,Golf Variant,Jetta", "5M|Golf Plus|Golf Plus,Golf 5,Golf 6",
		"AU|Golf|Golf 7,Golf Variant,Golf Sportsvan", "CD|Golf|Golf 8,Golf Variant",
		"16|Jetta / Beetle|Jetta,Beetle", "9C|Beetle|Beetle", "1Y|Beetle Cabriolet|Beetle", "1C|Beetle|Beetle",
		"31|Passat|Passat (B3),Passat (B4),Passat Variant", "3A|Passat|Passat (B3),Passat (B4),Passat Variant",
		"3B|Passat|Passat (B5),Passat Variant", "3C|Passat|Passat (B6),Passat (B7),Passat (B8),Passat Variant,Passat CC,Passat Alltrack",
		"3G|Passat|Passat (B8),Passat Variant,Passat Alltrack", "35|CC|Passat CC,CC", "3H|Arteon|Arteon", "3D|Phaeton|Phaeton",
		"6N|Polo|Polo", "9N|Polo|Polo", "6R|Polo|Polo", "AW|Polo|Polo", "6X|Lupo|Lupo", "5Z|Fox|Fox", "AA|Up!|Up",
		"1T|Touran|Touran", "5T|Touran|Touran", "5N|Tiguan|Tiguan", "7L|Touareg|Touareg", "7P|Touareg|Touareg", "CR|Touareg|Touareg",
		"7M|Sharan|Sharan", "7N|Sharan|Sharan", "13|Scirocco|Scirocco", "1F|Eos|Eos", "A1|T-Roc|T-Roc", "C1|T-Cross|T-Cross",
		"9K|Caddy|Caddy", "2K|Caddy|Caddy", "SB|Caddy|Caddy", "2H|Amarok|Amarok", "2D|LT|LT", "2E|Crafter|Crafter", "SY|Crafter|Crafter",
		"70|T4|T4,Transporter,Caravelle,Multivan,California", "7H|T5 / T6|T5,T6,Transporter,Caravelle,Multivan,California",
		"7J|T5 / T6|T5,T6,Transporter,Caravelle,Multivan,California",
	),
	"Skoda": codes(
		"1U|Octavia|Octavia", "1Z|Octavia|Octavia", "5E|Octavia|Octavia", "NE|Octavia|Octavia", "NX|Octavia|Octavia",
		"6Y|Fabia|Fabia", "5J|Fabia / Roomster|Fabia,Roomster,Praktik", "NJ|Fabia|Fabia", "PJ|Fabia|Fabia",
		"3U|Superb|Superb", "3T|Superb|Superb", "3V|Superb|Superb", "5L|Yeti|Yeti", "NH|Rapid|Rapid",
		"NS|Kodiaq|Kodiaq", "NU|Karoq|Karoq", "NW|Scala / Kamiq|Scala,Kamiq", "NF|Citigo|Citigo", "NY|Enyaq|Enyaq",
	),
	"Seat": codes(
		"6K|Ibiza / Cordoba|Ibiza,Cordoba", "6L|Ibiza / Cordoba|Ibiza,Cordoba", "6J|Ibiza|Ibiza", "KJ|Ibiza / Arona|Ibiza,Arona",
		"1L|Toledo|Toledo", "1M|Leon / Toledo|Leon,Toledo", "1P|Leon|Leon", "5F|Leon|Leon", "KL|Leon|Leon",
		"5P|Altea / Toledo|Altea,Toledo", "KG|Toledo|Toledo", "7M|Alhambra|Alhambra", "7N|Alhambra|Alhambra",
		"KH|Ateca|Ateca", "KN|Tarraco|Tarraco", "3R|Exeo|Exeo", "6H|Arosa|Arosa",
	),
}

// codes reads "code|name|the sources' names|generations".
func codes(list ...string) map[string]Model {
	out := map[string]Model{}
	for _, l := range list {
		f := append(strings.Split(l, "|"), "")
		m := Model{Name: f[1], Models: strings.Split(f[2], ",")}
		if f[3] != "" {
			m.Generations = strings.Split(f[3], ",")
		}
		out[f[0]] = m
	}
	return out
}
