package workshop

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/RedaEkengren/FreeSMS/internal/access"
	"github.com/RedaEkengren/FreeSMS/internal/database"
)

var (
	errCourtesyNoPromise  = fmt.Errorf("%w: the job has no promised time to lend the car until; set one first", ErrInvalid)
	errCourtesyNoCustomer = fmt.Errorf("%w: the job is the shop's own, there is nobody to lend a car to", ErrInvalid)
	errCourtesyJobOver    = fmt.Errorf("%w: the job is over", ErrInvalid)
	errCourtesyNotOurs    = fmt.Errorf("%w: that booking was not lent for this job", ErrInvalid)
)

// LendCourtesyCar books a car from the rental fleet for the customer of a job,
// from now until the time the job is promised. It is an ordinary rental
// booking, so everything the profile asks at handover -- the agreement, the
// licence check, the protocols, the regulatory checks -- applies to a loan that
// costs nothing as much as to one that does, and the booking is made on the
// availability ledger: a car taken by a rental is refused with the ledger's own
// sentence. The price is the plan's, which may be zero. For the rental desk, in
// a shop that runs both modules. Sent again with the same key it finds the
// booking it made.
func LendCourtesyCar(ctx context.Context, pool *pgxpool.Pool, scope access.Scope, jobID, unitID, planID, key string) (string, error) {
	if !scope.Role.HandsOverRentals() {
		return "", access.ErrForbidden
	}
	if err := scope.Require(access.Rental, access.Workshop); err != nil {
		return "", err
	}
	if !looksLikeUUID(jobID) || !looksLikeUUID(unitID) {
		return "", ErrNotFound
	}
	var renter string
	var promised time.Time
	err := database.InScope(ctx, pool, scope, func(ctx context.Context, tx pgx.Tx) error {
		var state string
		var customer string
		var at *time.Time
		err := tx.QueryRow(ctx, `
			SELECT w.state, coalesce(w.customer_id::text, ''), w.promised_at
			FROM work_orders w WHERE w.id = $1`, jobID).Scan(&state, &customer, &at)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if state == "closed" || state == "cancelled" || state == "declined" || state == "invoiced" {
			return errCourtesyJobOver
		}
		var own bool
		if customer != "" {
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM shop_own_customers WHERE customer_id = $1)`, customer).Scan(&own); err != nil {
				return err
			}
		}
		if customer == "" || own {
			return errCourtesyNoCustomer
		}
		if at == nil || !at.After(time.Now()) {
			return errCourtesyNoPromise
		}
		promised = *at
		if err := tx.QueryRow(ctx, `SELECT id::text FROM parties WHERE customer_id = $1`, customer).Scan(&renter); err != nil {
			return fmt.Errorf("the job's customer as a party: %w", err)
		}
		// The customer becomes a renter, once; the role is how a rental names them.
		var is bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM party_roles WHERE party_id = $1 AND role = 'renter' AND valid_to IS NULL)`, renter).Scan(&is); err != nil {
			return err
		}
		if !is {
			return startPartyRoleTx(ctx, tx, scope, renter, "renter", "Lent a courtesy car")
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	booking, err := BookRental(ctx, pool, scope, NewRentalBooking{
		UnitID: unitID, RenterID: renter, From: time.Now().Add(time.Minute), To: promised, PlanID: planID, Key: key,
	})
	if err != nil {
		return "", err
	}
	err = database.InScope(ctx, pool, scope, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			INSERT INTO courtesy_loans (shop_id, work_order_id, booking_id, created_by)
			VALUES ($1, $2, $3, NULLIF($4, '')::uuid) ON CONFLICT (booking_id) DO NOTHING`, scope.ShopID, jobID, booking, scope.UserID)
		return err
	})
	return booking, err
}

// ExtendCourtesyLoan moves the end of a loan to the job's promised time, which
// has moved. It is the rental's own extension, so a car somebody has booked
// after it is refused with the ledger's sentence and the desk offers another.
func ExtendCourtesyLoan(ctx context.Context, pool *pgxpool.Pool, scope access.Scope, jobID, bookingID string) error {
	if !scope.Role.HandsOverRentals() {
		return access.ErrForbidden
	}
	if err := scope.Require(access.Rental, access.Workshop); err != nil {
		return err
	}
	if !looksLikeUUID(jobID) || !looksLikeUUID(bookingID) {
		return ErrNotFound
	}
	var to time.Time
	err := database.InScope(ctx, pool, scope, func(ctx context.Context, tx pgx.Tx) error {
		var at *time.Time
		err := tx.QueryRow(ctx, `
			SELECT w.promised_at FROM courtesy_loans c JOIN work_orders w ON w.id = c.work_order_id
			WHERE c.work_order_id = $1 AND c.booking_id = $2`, jobID, bookingID).Scan(&at)
		if errors.Is(err, pgx.ErrNoRows) {
			return errCourtesyNotOurs
		}
		if err != nil {
			return err
		}
		if at == nil {
			return errCourtesyNoPromise
		}
		to = *at
		return nil
	})
	if err != nil {
		return err
	}
	return ExtendRentalBooking(ctx, pool, scope, bookingID, to, "The job is promised later")
}

// CourtesyLoan is what a job's page says about a car lent for it. No money:
// a technician reads this too.
type CourtesyLoan struct {
	BookingID string
	Reference string
	Unit      string
	State     string
	Ends      time.Time
	// The job is promised later than the loan runs: somebody must extend it.
	NeedsExtension bool
	// The car is out, or has not come back though the customer's own is ready.
	Out bool
}

// CourtesyOf lists the cars lent for a job, newest first. Reading is Core's
// for the workshop's people: a shop that switched the rental off keeps the
// history, and a technician sees which car and when, never the price.
func CourtesyOf(ctx context.Context, pool *pgxpool.Pool, scope access.Scope, jobID string) ([]CourtesyLoan, error) {
	if !scope.Role.WorksInTheWorkshop() && !scope.Role.HandsOverRentals() {
		return nil, access.ErrForbidden
	}
	if !looksLikeUUID(jobID) {
		return nil, ErrNotFound
	}
	var out []CourtesyLoan
	err := database.InScope(ctx, pool, scope, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT b.id::text, b.number, u.fleet_number || coalesce(' · ' || reg.registration, ' · ' || r.name, ''),
			       `+rentalState+`, b.ends_at, coalesce(w.promised_at > b.ends_at, false)
			FROM courtesy_loans c
			JOIN work_orders w ON w.id = c.work_order_id
			JOIN rental_bookings b ON b.id = c.booking_id
			JOIN resource_blocks k ON k.id = b.block_id
			JOIN rental_units u ON u.id = b.unit_id
			JOIN resources r ON r.id = u.resource_id
			LEFT JOIN vehicle_registrations reg ON reg.vehicle_id = r.vehicle_id AND reg.valid_to IS NULL
			WHERE c.work_order_id = $1 ORDER BY c.created_at DESC, c.id`, jobID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var l CourtesyLoan
			var n int
			if err := rows.Scan(&l.BookingID, &n, &l.Unit, &l.State, &l.Ends, &l.NeedsExtension); err != nil {
				return err
			}
			l.Reference = fmt.Sprintf("R-%d", n)
			l.Out = l.State == RentalCheckedOut
			l.NeedsExtension = l.NeedsExtension && (l.State == RentalConfirmed || l.State == RentalCheckedOut)
			out = append(out, l)
		}
		return rows.Err()
	})
	return out, err
}

// CourtesyStillOut reports whether a car lent for the job is out with the
// customer. Handing the customer's own car back while it is, is warned about.
func CourtesyStillOut(ctx context.Context, pool *pgxpool.Pool, scope access.Scope, jobID string) (bool, error) {
	if !scope.Role.WorksInTheWorkshop() && !scope.Role.HandsOverRentals() {
		return false, access.ErrForbidden
	}
	loans, err := CourtesyOf(ctx, pool, scope, jobID)
	if err != nil {
		return false, err
	}
	for _, l := range loans {
		if l.Out {
			return true, nil
		}
	}
	return false, nil
}
