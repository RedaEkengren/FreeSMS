package workshop

import "testing"

// What is left to pay is the total less each trade-in's equity -- its
// credit less the loan it settles -- and the price of the car sold is what
// it was: a trade-in is a purchase of its own, never a discount (#165).
func TestWhatIsLeftToPayIsTheTotalLessEachTradeInsEquityAndThePriceStands(t *testing.T) {
	d := Deal{Terms: SaleTerms{PriceMinor: 15000000, TradeIns: []TradeIn{
		{Registration: "GML001", CreditMinor: 4000000},
		{Registration: "GML002", CreditMinor: 3000000, LoanMinor: 1000000, Lender: "Banken"},
	}}}
	if got := d.TotalMinor(); got != 15000000 {
		t.Errorf("the total with two trade-ins is %d, want the car's full price", got)
	}
	if got := d.DueAfterTradeInsMinor(); got != 15000000-4000000-2000000 {
		t.Errorf("left to pay is %d", got)
	}
	if got := (Deal{Terms: SaleTerms{PriceMinor: 15000000}}).DueAfterTradeInsMinor(); got != 15000000 {
		t.Errorf("with no trade-in, left to pay is %d", got)
	}
}
