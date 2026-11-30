package money

import (
	"errors"
	"math/big"
	"testing"
)

// The textbook case, checked by hand: 100 000 kr over twelve months at 12 per
// cent nominal is 1 per cent a month, an instalment of 8 884,88 kr and an
// effective yearly rate of (1,01)^12 - 1 = 12,6825 per cent, which is 1268 basis
// points to the nearest one.
func TestCreditMatchesTheTextbookAnnuity(t *testing.T) {
	q, err := Credit(CreditTerms{PriceMinor: 10_000_000, Months: 12, NominalRateBp: 1200})
	if err != nil {
		t.Fatal(err)
	}
	if q.InstalmentMinor != 888_488 || q.MonthlyMinor != 888_488 || q.TotalPayableMinor != 888_488*12 {
		t.Errorf("the instalment: %+v", q)
	}
	if q.EffectiveRateBp != 1268 {
		t.Errorf("the effective rate is %d bp, want 1268", q.EffectiveRateBp)
	}
	if q.CostOfCreditMinor != 888_488*12-10_000_000 {
		t.Errorf("the cost of credit: %d", q.CostOfCreditMinor)
	}
}

// Without interest the effective rate is zero with no fees, and fees alone
// raise it: a set-up fee and a notice fee on a loan with no interest cost money
// all the same, and the rate says so.
func TestCreditEffectiveRateCountsTheFees(t *testing.T) {
	plain, _ := Credit(CreditTerms{PriceMinor: 12_000_000, Months: 12})
	if plain.EffectiveRateBp != 0 || plain.InstalmentMinor != 1_000_000 {
		t.Errorf("no interest, no fees: %+v", plain)
	}
	fees, err := Credit(CreditTerms{PriceMinor: 12_000_000, Months: 12, SetUpFeeMinor: 39_500, NoticeFeeMinor: 6_000})
	if err != nil {
		t.Fatal(err)
	}
	if fees.EffectiveRateBp <= 0 {
		t.Errorf("fees on an interest-free loan: %+v", fees)
	}
	withInterest, _ := Credit(CreditTerms{PriceMinor: 12_000_000, Months: 12, NominalRateBp: 600})
	dearer, _ := Credit(CreditTerms{PriceMinor: 12_000_000, Months: 12, NominalRateBp: 600, SetUpFeeMinor: 39_500, NoticeFeeMinor: 6_000})
	if dearer.EffectiveRateBp <= withInterest.EffectiveRateBp {
		t.Errorf("fees must raise the effective rate: %d vs %d", dearer.EffectiveRateBp, withInterest.EffectiveRateBp)
	}
}

// A down payment lowers the credit, a residual lowers the instalments and is
// paid at the end, and the total is the sum of what is paid.
func TestCreditWithADownPaymentAndAResidual(t *testing.T) {
	q, err := Credit(CreditTerms{PriceMinor: 30_000_000, DownPaymentMinor: 6_000_000, Months: 60, NominalRateBp: 499, ResidualMinor: 8_000_000})
	if err != nil {
		t.Fatal(err)
	}
	if q.CreditMinor != 24_000_000 {
		t.Errorf("the credit: %d", q.CreditMinor)
	}
	if q.TotalPayableMinor != q.MonthlyMinor*60+8_000_000 {
		t.Errorf("the total: %+v", q)
	}
	noResidual, _ := Credit(CreditTerms{PriceMinor: 30_000_000, DownPaymentMinor: 6_000_000, Months: 60, NominalRateBp: 499})
	if q.InstalmentMinor >= noResidual.InstalmentMinor {
		t.Errorf("a residual should lower the instalment: %d vs %d", q.InstalmentMinor, noResidual.InstalmentMinor)
	}
	// With no fees the effective rate is the nominal rate compounded monthly:
	// 4,99 % nominal is (1+0,0499/12)^12 - 1 = 5,1055 %.
	if noResidual.EffectiveRateBp != 511 {
		t.Errorf("effective rate %d, want 511", noResidual.EffectiveRateBp)
	}
}

func TestCreditRefusesTermsThatCannotBeQuoted(t *testing.T) {
	ok := CreditTerms{PriceMinor: 10_000_000, Months: 24, NominalRateBp: 500}
	for name, bad := range map[string]func(*CreditTerms){
		"no price":            func(c *CreditTerms) { c.PriceMinor = 0 },
		"down payment is all": func(c *CreditTerms) { c.DownPaymentMinor = c.PriceMinor },
		"no months":           func(c *CreditTerms) { c.Months = 0 },
		"too many months":     func(c *CreditTerms) { c.Months = 241 },
		"negative rate":       func(c *CreditTerms) { c.NominalRateBp = -1 },
		"negative fee":        func(c *CreditTerms) { c.NoticeFeeMinor = -1 },
		"residual is all":     func(c *CreditTerms) { c.ResidualMinor = c.PriceMinor },
	} {
		c := ok
		bad(&c)
		if _, err := Credit(c); !errors.Is(err, ErrCreditTerms) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := Credit(ok); err != nil {
		t.Errorf("the good terms: %v", err)
	}
}

// The set-up fee is added to the credit and repaid with it; a half minor unit
// rounds away from zero, both ways.
func TestCreditAddsTheSetUpFeeToTheCreditAndRoundsHalvesAway(t *testing.T) {
	q, _ := Credit(CreditTerms{PriceMinor: 12_000_000, Months: 12, SetUpFeeMinor: 39_500})
	if q.CreditMinor != 12_039_500 || q.InstalmentMinor != 1_003_292 {
		t.Errorf("a set-up fee on the credit: %+v", q)
	}
	for _, c := range []struct {
		num, den, want int64
	}{{5, 2, 3}, {-5, 2, -3}, {7, 2, 4}, {1, 3, 0}, {-1, 3, 0}, {2, 3, 1}} {
		if got := roundRat(big.NewRat(c.num, c.den)); got != c.want {
			t.Errorf("%d/%d rounds to %d, want %d", c.num, c.den, got, c.want)
		}
	}
}
