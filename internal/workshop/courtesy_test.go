package workshop_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/RedaEkengren/FreeSMS/internal/access"
	"github.com/RedaEkengren/FreeSMS/internal/workshop"
)

// A car lent for a job is a rental booking for the job's customer, ending when
// the job is promised, so everything a rental asks at handover applies; the job
// says which car is out, without a price; and a job promised later asks for the
// loan to be extended, refused when somebody has booked the car after it.
func TestACourtesyCarIsARentalForTheJobsCustomerThatFollowsThePromise(t *testing.T) {
	pool := setup(t)
	ctx := context.Background()
	job := newJob(t, pool)
	v := rentableVanWith(t, pool, "LOA 11N")
	promise := func(at time.Time) {
		if _, err := pool.Exec(ctx, `UPDATE work_orders SET promised_at = $2 WHERE id = $1`, job, at); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := workshop.LendCourtesyCar(ctx, pool, advisor(), job, v.unit, v.plan, "k1"); !errors.Is(err, access.ErrForbidden) {
		t.Errorf("an advisor lent a car from the fleet: %v", err)
	}
	if _, err := workshop.LendCourtesyCar(ctx, pool, rentalDesk(), job, v.unit, v.plan, "k1"); !errors.Is(err, workshop.ErrInvalid) {
		t.Errorf("a loan until a job has no promise: %v", err)
	}
	soon := time.Now().Add(48 * time.Hour)
	promise(soon)
	booking, err := workshop.LendCourtesyCar(ctx, pool, rentalDesk(), job, v.unit, v.plan, "k1")
	if err != nil {
		t.Fatalf("lending: %v", err)
	}
	again, err := workshop.LendCourtesyCar(ctx, pool, rentalDesk(), job, v.unit, v.plan, "k1")
	if err != nil || again != booking {
		t.Errorf("sent again: %q, %v", again, err)
	}
	var loans int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM courtesy_loans WHERE work_order_id = $1`, job).Scan(&loans); err != nil || loans != 1 {
		t.Errorf("%d loans, %v", loans, err)
	}
	b, err := workshop.RentalBookingByID(ctx, pool, rentalDesk(), booking)
	if err != nil || b.Ends.Sub(soon).Abs() > time.Second || b.UnitID != v.unit {
		t.Fatalf("the booking: %+v, %v", b, err)
	}

	// A technician reads which car, not what it costs.
	got, err := workshop.CourtesyOf(ctx, pool, technician(), job)
	if err != nil || len(got) != 1 || got[0].BookingID != booking || got[0].NeedsExtension || got[0].Out {
		t.Fatalf("the job's loans: %+v, %v", got, err)
	}
	// The car is taken: another job cannot have it for the same time.
	other := newJob2(t, pool)
	if _, err := pool.Exec(ctx, `UPDATE work_orders SET promised_at = $2 WHERE id = $1`, other, soon); err != nil {
		t.Fatal(err)
	}
	if _, err := workshop.LendCourtesyCar(ctx, pool, rentalDesk(), other, v.unit, v.plan, "k2"); err == nil {
		t.Error("the same car was lent twice")
	}
	if got, _ := workshop.CourtesyOf(ctx, pool, technician(), other); len(got) != 0 {
		t.Errorf("a job that was refused a car shows another's loan: %+v", got)
	}

	// The job is promised later: the loan is asked to follow.
	later := soon.Add(72 * time.Hour)
	promise(later)
	got, _ = workshop.CourtesyOf(ctx, pool, technician(), job)
	if len(got) != 1 || !got[0].NeedsExtension {
		t.Fatalf("a job promised later: %+v", got)
	}
	if err := workshop.ExtendCourtesyLoan(ctx, pool, advisor(), job, booking); !errors.Is(err, access.ErrForbidden) {
		t.Errorf("an advisor extended a loan: %v", err)
	}
	if err := workshop.ExtendCourtesyLoan(ctx, pool, rentalDesk(), other, booking); !errors.Is(err, workshop.ErrInvalid) {
		t.Errorf("a loan extended for a job it was not lent for: %v", err)
	}
	if err := workshop.ExtendCourtesyLoan(ctx, pool, rentalDesk(), job, booking); err != nil {
		t.Fatalf("extending: %v", err)
	}
	got, _ = workshop.CourtesyOf(ctx, pool, technician(), job)
	if len(got) != 1 || got[0].NeedsExtension || got[0].Ends.Sub(later).Abs() > time.Second {
		t.Errorf("after extending: %+v", got)
	}

	// With a rental booked after it, a longer promise is refused.
	if _, err := v.book(pool, later.Add(24*time.Hour), later.Add(48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	promise(later.Add(5 * 24 * time.Hour))
	if err := workshop.ExtendCourtesyLoan(ctx, pool, rentalDesk(), job, booking); err == nil {
		t.Error("a loan was extended over a booking that follows")
	}

	// Out with the customer: the job knows, so handing back the customer's own car can say so.
	if out, _ := workshop.CourtesyStillOut(ctx, pool, rentalDesk(), job); out {
		t.Error("a car not yet handed over is out")
	}
	if _, err := pool.Exec(ctx, `INSERT INTO rental_booking_events (shop_id, booking_id, kind) VALUES ($1, $2, 'checked_out')`, shopID, booking); err != nil {
		t.Fatal(err)
	}
	if out, err := workshop.CourtesyStillOut(ctx, pool, rentalDesk(), job); err != nil || !out {
		t.Errorf("a car handed over is out: %v, %v", out, err)
	}
	if _, err := workshop.CourtesyStillOut(ctx, pool, rentalDesk(), other); err != nil {
		t.Errorf("another job: %v", err)
	}
	if out, _ := workshop.CourtesyStillOut(ctx, pool, rentalDesk(), other); out {
		t.Error("another job's car is out because of this one")
	}

	// Switched off, the history still reads.
	rentalOff := technician()
	rentalOff.Modules = workshopOnly
	if got, err := workshop.CourtesyOf(ctx, pool, rentalOff, job); err != nil || len(got) != 1 {
		t.Errorf("with the rental off: %+v, %v", got, err)
	}
	workshopOff := rentalDesk()
	workshopOff.Modules = []access.Module{access.Rental}
	if _, err := workshop.LendCourtesyCar(ctx, pool, workshopOff, job, v.unit, v.plan, "k3"); !errors.Is(err, access.ErrModuleOff) {
		t.Errorf("lending with the workshop off: %v", err)
	}
}
