package workshop

import (
	"testing"
	"time"
)

// The figures' definitions (#203), on spans alone.
func TestTheRentalFiguresAreWhatTheirDefinitionsSay(t *testing.T) {
	day := func(d, h int) time.Time { return time.Date(2026, 10, d, h, 0, 0, 0, time.UTC) }
	period := span{day(1, 0), time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)}
	joined := []span{{day(11, 0), day(31, 0).Add(24 * time.Hour)}} // pro rata: 21 days of the month
	rentals := []span{{day(12, 10), day(15, 10)}}
	down := []span{{day(25, 0), day(27, 0)}}
	buffers := []span{{day(15, 10), day(15, 12)}}
	// Closed on the 13th, when it was out -- not lost -- and the 20th.
	closed := []span{{day(13, 0), day(14, 0)}, {day(20, 0), day(21, 0)}}
	available, rented, downtime, held := figuresFor(period, joined, rentals, down, buffers, closed)
	d := 24 * time.Hour
	f := UnitFigures{Available: available, Rented: rented}
	switch {
	case available != 20*d:
		t.Errorf("available %v, want 20 days: 21 in the fleet less one closed and not rented", available)
	case rented != 3*d:
		t.Errorf("rented %v, want 3 days", rented)
	case downtime != 2*d:
		t.Errorf("downtime %v, want 2 days", downtime)
	case held != 2*time.Hour:
		t.Errorf("buffers %v, want 2 hours", held)
	case f.Utilisation() != 150:
		t.Errorf("utilisation %d tenths of a per cent, want 150", f.Utilisation())
	}
	// Left the fleet on the 6th: five days, whatever is booked after.
	if a, r, _, _ := figuresFor(period, []span{{day(1, 0), day(6, 0)}}, rentals, nil, nil, nil); a != 5*d || r != 0 {
		t.Errorf("a unit gone on the 6th: available %v, rented %v", a, r)
	}
	if (UnitFigures{}).Utilisation() != 0 {
		t.Error("a unit never available has a utilisation")
	}
	// Rent spread over the days, rounded half away from zero, adds up.
	if a, b := share(1000, d, 3*d), share(1000, 2*d, 3*d); a != 333 || b != 667 || a+b != 1000 {
		t.Errorf("1000 over 1 and 2 of 3 days: %d and %d", a, b)
	}
	if share(-1000, d, 3*d) != -333 || share(1000, d, 0) != 0 {
		t.Error("a credit spread, or nothing to spread over")
	}
}

// A rental's rent is spread over the time it was out, and one handed back
// within the second it went out is counted whole in the month it went out:
// spread over no time it would be in no month at all, and rent that was
// invoiced would be missing from the figures.
func TestRentIsSpreadOverTheTimeOutAndARentalBackAtOnceIsNotLost(t *testing.T) {
	at := func(day, hour int) time.Time { return time.Date(2026, 3, day, hour, 0, 0, 0, time.UTC) }
	march := span{at(1, 0), time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)}
	april := span{march.to, time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)}
	if got := rentShare(80000, span{at(10, 9), at(12, 9)}, march); got != 80000 {
		t.Errorf("two days in March: %d", got)
	}
	// Out the last two days of March and the first two of April: half each.
	across := span{at(30, 0), time.Date(2026, 4, 3, 0, 0, 0, 0, time.UTC)}
	if m, a := rentShare(80000, across, march), rentShare(80000, across, april); m != 40000 || a != 40000 {
		t.Errorf("across the month end: %d and %d", m, a)
	}
	atOnce := span{at(10, 9), at(10, 9).Add(300 * time.Millisecond)}
	if m, a := rentShare(80000, atOnce, march), rentShare(80000, atOnce, april); m != 80000 || a != 0 {
		t.Errorf("back at once: %d in March and %d in April, want all of it in March", m, a)
	}
}
