package adtext

import "slices"

// seller guesses who sells the car. A dealer shows by what only a business
// offers (leasing, payment in parts, a car lot, a company
// selling); weaker hints (an exchange, "we offer") need another beside
// them. A private seller says so ("pārdodu savu", "privātpersona"), or at
// least writes "I sell", which a dealer sometimes does too. Firm hints of
// both, or none, leave it unknown.
func seller(ts []token) Seller {
	strong, private, iSell := false, false, false
	weak := map[class]bool{}
	for i, t := range ts {
		switch {
		case t.is(cLeasing):
			strong = strong || !denied(ts, i)
		case t.is(cPart):
			// "samaksas daļa", "nomaksa"; "samaksas" alone is any payment.
			strong = strong || (t.w != "samaksas" || at(ts, i+1, cShare)) && !denied(ts, i)
		case t.is(cTopUp):
			// "maiņa ar piemaksu" is what private sellers write too.
			swap := slices.ContainsFunc(ts[max(0, i-4):min(len(ts), i+5)], func(x token) bool { return x.is(cSwap) })
			strong = strong || !swap && !denied(ts, i)
		case t.is(cPayment):
			strong = strong || at(ts, i, cPayment) && ts[i-1].is(cFirst) && !denied(ts, i)
		case t.sia():
			strong = strong || near(ts, i, 4, cSells|cWeSell)
		case t.is(cSwap):
			weak[cSwap] = weak[cSwap] || !denied(ts, i)
		case t.is(cWeSell):
			weak[cWeSell] = true
		case t.is(cPrivate), t.is(cReseller):
			private = true
		case t.is(cISell):
			iSell = true
		case t.is(cSells):
			// "pārdod īpašnieks"
			private = private || at(ts, i+1, cOwner)
		case t.is(cMine):
			private = private || near(ts, i, 2, cISell|cSells)
		}
	}
	dealer := strong || weak[cSwap] && weak[cWeSell]
	switch {
	case dealer && private:
		return SellerUnknown
	case dealer:
		return Dealer
	case private, iSell:
		return Private
	}
	return SellerUnknown
}
