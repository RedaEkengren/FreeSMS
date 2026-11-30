package money

import (
	"errors"
	"math/big"
)

// A credit quote: what a car costs per month on credit, and what the credit
// costs as a whole (#184). FreeSMS grants no credit and decides no application;
// this is the arithmetic a salesperson shows a customer, and it is written once
// so that the figure on the screen and the figure on the printed quote cannot
// disagree.
//
// There is no float anywhere in it. The payment and the rate are worked out in
// exact fractions (math/big.Rat), which grow large for a long term but never
// round until the last step, and the effective rate is found by halving an
// interval until it is narrower than a hundredth of a percentage point. An
// amount comes out rounded half away from zero to a whole minor unit, as
// everywhere else in this package.

// CreditTerms is what a quote is made from. Amounts are minor units; the rate
// is the nominal annual rate in basis points (1 per cent is 100).
type CreditTerms struct {
	PriceMinor       int64
	DownPaymentMinor int64
	Months           int
	NominalRateBp    int
	SetUpFeeMinor    int64 // added to the credit, paid with the instalments
	NoticeFeeMinor   int64 // paid with every instalment
	ResidualMinor    int64 // what is left to pay at the end, or none
}

// CreditQuote is what the terms come to.
type CreditQuote struct {
	// The credit granted: the price less the down payment, and the set-up fee.
	CreditMinor int64
	// The instalment of the loan alone, and what is paid each month with the
	// notice fee.
	InstalmentMinor int64
	MonthlyMinor    int64
	// Everything paid from the day after the down payment: every month, and the
	// residual at the end.
	TotalPayableMinor int64
	// What the credit costs: the total payable less what it paid for.
	CostOfCreditMinor int64
	// The effective annual rate in basis points, to the nearest one.
	EffectiveRateBp int
}

var (
	ErrCreditTerms = errors.New("money: those credit terms cannot be quoted")
)

// Credit works a quote out. The set-up fee is added to the credit and repaid
// with it; the notice fee is paid on top of every instalment; a residual is
// paid at the end. The effective rate is the yearly rate at which what the
// customer receives (the price less the down payment) equals the present value
// of everything they pay, fees included.
func Credit(t CreditTerms) (CreditQuote, error) {
	credit := t.PriceMinor - t.DownPaymentMinor + t.SetUpFeeMinor
	if t.PriceMinor <= 0 || t.DownPaymentMinor < 0 || t.DownPaymentMinor >= t.PriceMinor ||
		t.Months < 1 || t.Months > 240 || t.NominalRateBp < 0 || t.NominalRateBp > 100_000 ||
		t.SetUpFeeMinor < 0 || t.NoticeFeeMinor < 0 || t.ResidualMinor < 0 || t.ResidualMinor >= credit ||
		t.PriceMinor > 1_000_000_000_00 {
		return CreditQuote{}, ErrCreditTerms
	}
	n := t.Months
	i := big.NewRat(int64(t.NominalRateBp), 120_000) // the monthly nominal rate
	loan := new(big.Rat).SetInt64(credit)
	resid := new(big.Rat).SetInt64(t.ResidualMinor)

	var pmt *big.Rat
	if i.Sign() == 0 {
		pmt = new(big.Rat).Quo(new(big.Rat).Sub(loan, resid), big.NewRat(int64(n), 1))
	} else {
		// pmt = (L - R v^n) i / (1 - v^n), v = 1/(1+i)
		vn := new(big.Rat).Inv(ratPow(new(big.Rat).Add(big.NewRat(1, 1), i), n))
		num := new(big.Rat).Mul(new(big.Rat).Sub(loan, new(big.Rat).Mul(resid, vn)), i)
		pmt = num.Quo(num, new(big.Rat).Sub(big.NewRat(1, 1), vn))
	}
	instalment := roundRat(pmt)
	monthly := instalment + t.NoticeFeeMinor
	total := monthly*int64(n) + t.ResidualMinor
	q := CreditQuote{
		CreditMinor: credit, InstalmentMinor: instalment, MonthlyMinor: monthly,
		TotalPayableMinor: total, CostOfCreditMinor: total - (t.PriceMinor - t.DownPaymentMinor),
	}
	q.EffectiveRateBp = effectiveRateBp(t.PriceMinor-t.DownPaymentMinor, monthly, n, t.ResidualMinor)
	return q, nil
}

// effectiveRateBp finds the monthly rate m at which received equals the present
// value of n payments and a final residual, by halving [0, 1] until it is
// narrower than 1e-9, then turns it into a yearly rate: (1+m)^12 - 1.
func effectiveRateBp(received, monthly int64, n int, residual int64) int {
	pv := func(m *big.Rat) *big.Rat {
		one := big.NewRat(1, 1)
		g := ratPow(new(big.Rat).Add(one, m), n) // (1+m)^n
		// sum of monthly/(1+m)^k = monthly * (1 - 1/g) / m ; at m = 0 it is monthly*n.
		var annuity *big.Rat
		if m.Sign() == 0 {
			annuity = new(big.Rat).Mul(big.NewRat(monthly, 1), big.NewRat(int64(n), 1))
		} else {
			a := new(big.Rat).Sub(one, new(big.Rat).Inv(g))
			annuity = a.Mul(a, big.NewRat(monthly, 1))
			annuity.Quo(annuity, m)
		}
		return annuity.Add(annuity, new(big.Rat).Quo(big.NewRat(residual, 1), g))
	}
	target := big.NewRat(received, 1)
	lo, hi := new(big.Rat), big.NewRat(1, 1)
	// pv falls as the rate rises: at the right rate it equals what was received.
	if pv(lo).Cmp(target) <= 0 {
		return 0
	}
	eps := big.NewRat(1, 1_000_000_000)
	half := big.NewRat(1, 2)
	for k := 0; k < 64 && new(big.Rat).Sub(hi, lo).Cmp(eps) > 0; k++ {
		mid := new(big.Rat).Mul(new(big.Rat).Add(lo, hi), half)
		if pv(mid).Cmp(target) > 0 {
			lo = mid
		} else {
			hi = mid
		}
		// Keep the denominators from growing without limit: a nine-digit
		// grid is finer than the precision asked for.
		lo, hi = snap(lo), snap(hi)
	}
	m := new(big.Rat).Mul(new(big.Rat).Add(lo, hi), half)
	year := ratPow(new(big.Rat).Add(big.NewRat(1, 1), m), 12)
	year.Sub(year, big.NewRat(1, 1))
	return int(roundRat(year.Mul(year, big.NewRat(10_000, 1))))
}

// snap rounds a rate to the nearest 1e-12, so repeated halving stays cheap.
func snap(r *big.Rat) *big.Rat {
	scale := big.NewRat(1_000_000_000_000, 1)
	x := new(big.Rat).Mul(r, scale)
	return new(big.Rat).Quo(new(big.Rat).SetInt64(roundRat(x)), scale)
}

func ratPow(x *big.Rat, n int) *big.Rat {
	out := big.NewRat(1, 1)
	for k := 0; k < n; k++ {
		out.Mul(out, x)
	}
	return out
}

// roundRat rounds half away from zero.
func roundRat(r *big.Rat) int64 {
	num, den := r.Num(), r.Denom()
	two := big.NewInt(2)
	q := new(big.Int)
	rem := new(big.Int)
	abs := new(big.Int).Abs(num)
	q.QuoRem(abs, den, rem)
	if new(big.Int).Mul(rem, two).Cmp(den) >= 0 {
		q.Add(q, big.NewInt(1))
	}
	if num.Sign() < 0 {
		q.Neg(q)
	}
	return q.Int64()
}
