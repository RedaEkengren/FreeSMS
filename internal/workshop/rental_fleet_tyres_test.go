package workshop_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/RedaEkengren/FreeSMS/internal/access"
	"github.com/RedaEkengren/FreeSMS/internal/workshop"
)

// A fleet of three: one on winter tyres, one on summer, one with no set on record.
// The list for winter puts the two that do not suit first; a job is opened for
// each picked, and a car a rental holds is returned with the others opened.
func TestTheFleetsTyreChangeListsWhatIsOnTheWrongSeasonAndOpensJobs(t *testing.T) {
	pool := setup(t)
	addTechnician(t, pool)
	ctx := context.Background()
	add := func(reg, number string) string {
		unit := addUnit(t, pool, workshop.NewRentalUnit{Registration: reg, FleetNumber: number, Category: "Bil"})
		if _, err := workshop.StartFleetMembership(ctx, pool, rentalDesk(), unit, time.Now().AddDate(-1, 0, 0), "bought", ""); err != nil {
			t.Fatal(err)
		}
		return unit
	}
	a, b, c, d := add("FLT 001", "F1"), add("FLT 002", "F2"), add("FLT 003", "F3"), add("FLT 004", "F4")
	vehicleOf := func(unit string) string {
		var v string
		if err := pool.QueryRow(ctx, `SELECT r.vehicle_id::text FROM rental_units u JOIN resources r ON r.id = u.resource_id WHERE u.id = $1`, unit).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	for unit, season := range map[string]string{a: workshop.SeasonWinterFriction, b: workshop.SeasonSummer, d: workshop.SeasonAllSeason} {
		n := summerSet("", vehicleOf(unit))
		n.Season = season
		if _, err := workshop.CreateShopTyreSet(ctx, pool, rentalOwner(), n); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := workshop.FleetTyreChange(ctx, pool, technician(), "winter"); !errors.Is(err, access.ErrForbidden) {
		t.Errorf("a technician read the fleet's tyres: %v", err)
	}
	if _, err := workshop.FleetTyreChange(ctx, pool, rentalDesk(), "spring"); !errors.Is(err, workshop.ErrInvalid) {
		t.Errorf("a season that is not one: %v", err)
	}
	winter, err := workshop.FleetTyreChange(ctx, pool, rentalDesk(), "winter")
	if err != nil || len(winter) != 4 {
		t.Fatalf("the fleet for winter: %+v, %v", winter, err)
	}
	if !winter[0].NeedsChange || !winter[1].NeedsChange || winter[2].NeedsChange || winter[3].NeedsChange {
		t.Errorf("the wrong ones first, and an all-season set does for winter: %+v", winter)
	}
	summer, _ := workshop.FleetTyreChange(ctx, pool, rentalDesk(), "summer")
	needing := 0
	for _, r := range summer {
		if r.NeedsChange {
			needing++
		}
	}
	if needing != 2 {
		t.Errorf("for summer %d need a change, want the winter one and the car with none; all-season does: %+v", needing, summer)
	}

	// A rental holds the third car, from now, for a long time: its job is refused.
	var holdRes string
	if err := pool.QueryRow(ctx, `SELECT resource_id::text FROM rental_units WHERE id = $1`, c).Scan(&holdRes); err != nil {
		t.Fatal(err)
	}
	if _, err := rent(pool, rentalDesk(), holdRes, time.Now().Add(-time.Hour), time.Now().AddDate(0, 0, 30)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := workshop.OpenFleetTyreJobs(ctx, pool, technician(), []string{b}, "Change to winter tyres", 60); !errors.Is(err, access.ErrForbidden) {
		t.Errorf("a technician opened jobs: %v", err)
	}
	if _, _, err := workshop.OpenFleetTyreJobs(ctx, pool, rentalDesk(), nil, "x", 60); !errors.Is(err, workshop.ErrInvalid) {
		t.Errorf("no unit picked: %v", err)
	}
	opened, refused, err := workshop.OpenFleetTyreJobs(ctx, pool, rentalDesk(), []string{b, c}, "Change to winter tyres", 60)
	if err != nil {
		t.Fatal(err)
	}
	var jobs int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM work_orders WHERE complaint = 'Change to winter tyres'`).Scan(&jobs); err != nil {
		t.Fatal(err)
	}
	if opened != 1 || len(refused) != 1 || refused[0] != c || jobs != 1 {
		t.Errorf("opened %d, refused %v, %d jobs", opened, refused, jobs)
	}
	// The job holds its car for the hour it was given: a rental inside it is
	// refused, and one after it stands.
	var res string
	_ = pool.QueryRow(ctx, `SELECT resource_id::text FROM rental_units WHERE id = $1`, b).Scan(&res)
	if _, err := rent(pool, rentalDesk(), res, time.Now().Add(30*time.Minute), time.Now().Add(48*time.Hour)); !errors.Is(err, workshop.ErrResourceTaken) {
		t.Errorf("a rental over a car in for its tyres: %v", err)
	}
	if _, err := rent(pool, rentalDesk(), res, time.Now().Add(24*time.Hour), time.Now().Add(48*time.Hour)); err != nil {
		t.Errorf("a rental the day after an hour's tyre change: %v", err)
	}
}

// fleetCar is a car in the fleet with a number and a plate of its own.
func fleetCar(t *testing.T, pool *pgxpool.Pool, reg, number string) (unit, resource string) {
	t.Helper()
	ctx := context.Background()
	unit = addUnit(t, pool, workshop.NewRentalUnit{Registration: reg, FleetNumber: number, Category: "Bil"})
	if _, err := workshop.StartFleetMembership(ctx, pool, rentalDesk(), unit, time.Now().AddDate(-1, 0, 0), "bought", ""); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT resource_id::text FROM rental_units WHERE id = $1`, unit).Scan(&resource); err != nil {
		t.Fatal(err)
	}
	return unit, resource
}

// A car with a rental coming cannot be given an ordinary job, whose block has
// no end. Its tyre change can: the job holds the car for the time it was given
// and the rental stands. A second job on the car while it is in shares that
// time, and the last job to leave gives back what is left of it.
func TestATyreChangeJobHoldsItsCarForASetTimeAndARentalAfterItStands(t *testing.T) {
	pool := setup(t)
	addTechnician(t, pool)
	ctx := context.Background()
	unit, res := fleetCar(t, pool, "FLT 011", "F11")
	later := time.Now().Add(72 * time.Hour)
	if _, err := rent(pool, rentalDesk(), res, later, later.Add(48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := workshop.TakeIn(ctx, pool, advisor(), "FLT 011", "Bromsar", nil); !errors.Is(err, workshop.ErrResourceTaken) {
		t.Fatalf("an ordinary job on a car with a rental coming: %v", err)
	}
	for _, minutes := range []int{0, 14, 24*60 + 1} {
		if _, _, err := workshop.OpenFleetTyreJobs(ctx, pool, rentalDesk(), []string{unit}, "Däckbyte", minutes); !errors.Is(err, workshop.ErrInvalid) {
			t.Errorf("a change of %d minutes: %v", minutes, err)
		}
	}
	opened, refused, err := workshop.OpenFleetTyreJobs(ctx, pool, rentalDesk(), []string{unit}, "Däckbyte", 90)
	if err != nil || opened != 1 || len(refused) != 0 {
		t.Fatalf("opened %d, refused %v, %v", opened, refused, err)
	}
	var block string
	var length time.Duration
	var bounded bool
	if err := pool.QueryRow(ctx, `
		SELECT id::text, NOT upper_inf(period), coalesce(upper(period) - lower(period), '0') FROM resource_blocks
		WHERE resource_id = $1 AND kind = 'workshop' AND status = 'confirmed'`, res).Scan(&block, &bounded, &length); err != nil {
		t.Fatal(err)
	}
	// The end is said a moment before the job is written, which is when the
	// block starts: the length is short of what was asked by that moment.
	if !bounded || (90*time.Minute-length).Abs() > time.Second {
		t.Fatalf("the job's block has an end: %v, and is %v long, want 90 minutes", bounded, length)
	}
	rows, _ := workshop.FleetTyreChange(ctx, pool, rentalDesk(), "winter")
	if len(rows) != 1 || !rows[0].InWorkshop {
		t.Errorf("the list does not say a job is open on it: %+v", rows)
	}
	// The saying of how long does not outlast the job it was said for: the
	// next job in another transaction has an open end again.
	_, otherRes := fleetCar(t, pool, "FLT 012", "F12")
	if _, err := workshop.TakeIn(ctx, pool, advisor(), "FLT 012", "Bromsar", nil); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM resource_blocks WHERE resource_id = $1 AND kind = 'workshop' AND upper_inf(period)`, otherRes); n != 1 {
		t.Errorf("an ordinary job after a tyre change has %d open-ended blocks, want 1", n)
	}

	// A second job on the car while it is in shares the block and adds none.
	second, err := workshop.TakeIn(ctx, pool, advisor(), "FLT 011", "Torkarblad", nil)
	if err != nil {
		t.Fatalf("a second job on a car in for a set time: %v", err)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM resource_blocks WHERE resource_id = $1 AND kind = 'workshop'`, res); n != 1 {
		t.Errorf("%d workshop blocks, want the one both jobs share", n)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM resource_block_jobs WHERE block_id = $1`, block); n != 2 {
		t.Errorf("%d jobs share the block, want 2", n)
	}
	var first string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM work_orders WHERE complaint = 'Däckbyte'`).Scan(&first); err != nil {
		t.Fatal(err)
	}
	left := func() bool {
		return countRows(t, pool, `SELECT count(*) FROM resource_blocks WHERE id = $1 AND upper(period) > clock_timestamp()`, block) == 1
	}
	if err := workshop.SetState(ctx, pool, advisor(), first, workshop.StateCancelled); err != nil {
		t.Fatal(err)
	}
	if !left() {
		t.Error("the block ended with the first job, while the second still has the car")
	}
	if err := workshop.SetState(ctx, pool, advisor(), second, workshop.StateCancelled); err != nil {
		t.Fatal(err)
	}
	if left() {
		t.Error("the last job left and the car is still held for the rest of the time")
	}
	if _, err := rent(pool, rentalDesk(), res, time.Now().Add(time.Minute), time.Now().Add(time.Hour)); err != nil {
		t.Errorf("rented once every job has ended: %v", err)
	}
}

// A job still open on the car when the time it was given has run out holds
// nothing, so a rental's handover lists it: whoever runs the shop may let it
// go with a reason, and the job ending takes it away. While the car is in for
// a set time that ends before the rental starts, nothing is lacking.
func TestAJobStillOpenPastItsTimeIsSomethingAHandoverLacks(t *testing.T) {
	pool := setup(t)
	ctx := context.Background()
	v := rentableVan(t, pool)
	lacks := func(booking string) bool {
		gaps, err := workshop.RentalBookingGaps(ctx, pool, rentalDesk(), booking)
		if err != nil {
			t.Fatal(err)
		}
		for _, g := range gaps {
			if g.Code == workshop.GapJobOpen {
				return true
			}
		}
		return false
	}
	booking, err := v.book(pool, in2031(10, 9), in2031(12, 9))
	if err != nil {
		t.Fatal(err)
	}
	other, err := v.book(pool, in2031(20, 9), in2031(22, 9))
	if err != nil {
		t.Fatal(err)
	}
	if lacks(booking) {
		t.Fatal("a car with no job open lacks one being closed")
	}
	if opened, _, err := workshop.OpenFleetTyreJobs(ctx, pool, rentalDesk(), []string{v.unit}, "Däckbyte", 60); err != nil || opened != 1 {
		t.Fatalf("opened %d, %v", opened, err)
	}
	if lacks(booking) {
		t.Error("a car in for an hour, years before the rental, is held up by it")
	}
	// The hour runs out with the job still open.
	if _, err := pool.Exec(ctx, `
		UPDATE resource_blocks SET period = tstzrange(clock_timestamp() - interval '2 hours', clock_timestamp() - interval '1 hour')
		WHERE resource_id = $1 AND kind = 'workshop'`, v.resource); err != nil {
		t.Fatal(err)
	}
	if !lacks(booking) || !lacks(other) {
		t.Fatal("a job still open past its time is not something the handover lacks")
	}
	if err := workshop.OverrideHandoverGap(ctx, pool, rentalDesk(), booking, workshop.GapJobOpen, "Bilen är klar"); !errors.Is(err, access.ErrForbidden) {
		t.Errorf("the rental desk let it go: %v", err)
	}
	if err := workshop.OverrideHandoverGap(ctx, pool, rentalOwner(), booking, workshop.GapJobOpen, "Bilen är klar, jobbet stängs i kväll"); err != nil {
		t.Fatal(err)
	}
	if lacks(booking) {
		t.Error("a gap let go is still a gap")
	}
	if !lacks(other) {
		t.Error("letting it go for one rental let it go for another")
	}
	var job string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM work_orders WHERE complaint = 'Däckbyte'`).Scan(&job); err != nil {
		t.Fatal(err)
	}
	if err := workshop.SetState(ctx, pool, advisor(), job, workshop.StateCancelled); err != nil {
		t.Fatal(err)
	}
	if lacks(other) {
		t.Error("the job ended and the handover still lacks it")
	}
}

// Time is set aside for a tyre change in the first free stretch before the
// date it is to be done by, and nothing is rented over it. A car with no such
// stretch is named and nothing of its moved. The job takes the length set
// aside and lets that time go; a job that cannot have the car leaves it.
func TestTimeIsSetAsideForATyreChangeAndTheJobTakesItsLength(t *testing.T) {
	pool := setup(t)
	addTechnician(t, pool)
	ctx := context.Background()
	free, freeRes := fleetCar(t, pool, "FLT 021", "F21")
	busy, busyRes := fleetCar(t, pool, "FLT 022", "F22")
	full, fullRes := fleetCar(t, pool, "FLT 023", "F23")
	now := time.Now()
	by := now.AddDate(0, 0, 5)
	// One is out for a day and a half, one for longer than there is.
	out := now.Add(36 * time.Hour)
	if _, err := rent(pool, rentalDesk(), busyRes, now.Add(-time.Hour), out); err != nil {
		t.Fatal(err)
	}
	if _, err := rent(pool, rentalDesk(), fullRes, now.Add(-time.Hour), now.AddDate(0, 0, 10)); err != nil {
		t.Fatal(err)
	}
	all := []string{free, busy, full}
	if _, _, err := workshop.SetAsideFleetTyreTime(ctx, pool, technician(), all, "winter", by, 60); !errors.Is(err, access.ErrForbidden) {
		t.Errorf("a technician set time aside: %v", err)
	}
	for name, try := range map[string]func() error{
		"a season that is not one": func() error {
			_, _, err := workshop.SetAsideFleetTyreTime(ctx, pool, rentalDesk(), all, "spring", by, 60)
			return err
		},
		"no unit picked": func() error {
			_, _, err := workshop.SetAsideFleetTyreTime(ctx, pool, rentalDesk(), nil, "winter", by, 60)
			return err
		},
		"five minutes": func() error {
			_, _, err := workshop.SetAsideFleetTyreTime(ctx, pool, rentalDesk(), all, "winter", by, 5)
			return err
		},
		"no date": func() error {
			_, _, err := workshop.SetAsideFleetTyreTime(ctx, pool, rentalDesk(), all, "winter", time.Time{}, 60)
			return err
		},
		"a date gone by": func() error {
			_, _, err := workshop.SetAsideFleetTyreTime(ctx, pool, rentalDesk(), all, "winter", now.AddDate(0, 0, -1), 60)
			return err
		},
	} {
		if err := try(); !errors.Is(err, workshop.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if n := countRows(t, pool, `SELECT count(*) FROM fleet_tyre_blocks`); n != 0 {
		t.Fatalf("a refused request set %d times aside", n)
	}

	set, unplaced, err := workshop.SetAsideFleetTyreTime(ctx, pool, rentalDesk(), all, "winter", by, 60)
	if err != nil || set != 2 || len(unplaced) != 1 || unplaced[0] != full {
		t.Fatalf("set %d, unplaced %v (want the one rented throughout), %v", set, unplaced, err)
	}
	rows, err := workshop.FleetTyreChange(ctx, pool, rentalDesk(), "winter")
	if err != nil {
		t.Fatal(err)
	}
	aside := map[string]workshop.FleetTyreRow{}
	for _, r := range rows {
		aside[r.UnitID] = r
	}
	if r := aside[free]; r.AsideFrom == nil || r.AsideTo.Sub(*r.AsideFrom) != time.Hour || !r.AsideFrom.After(now) || r.AsideFrom.After(now.Add(25*time.Hour)) {
		t.Errorf("the free car's hour, from the next morning: %+v", r)
	}
	if r := aside[busy]; r.AsideFrom == nil || r.AsideFrom.Sub(out).Abs() > time.Second || r.AsideTo.Sub(*r.AsideFrom) != time.Hour {
		t.Errorf("the rented car's hour, from when it is back at %v: %+v", out, r)
	}
	if r := aside[full]; r.AsideFrom != nil {
		t.Errorf("time set aside on a car rented throughout: %+v", r)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM resource_blocks WHERE kind = 'rental' AND status = 'confirmed'`); n != 2 {
		t.Errorf("%d rentals stand, want both untouched", n)
	}
	// Asked again, the time already set aside is kept and none is added.
	if set, _, err := workshop.SetAsideFleetTyreTime(ctx, pool, rentalDesk(), []string{free, busy}, "winter", by, 120); err != nil || set != 0 {
		t.Errorf("asked again: set %d, %v", set, err)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM resource_blocks WHERE kind = 'service'`); n != 2 {
		t.Errorf("%d service blocks, want the two", n)
	}
	// Nothing is rented over it.
	from := *aside[free].AsideFrom
	if _, err := rent(pool, rentalDesk(), freeRes, from.Add(-time.Hour), from.Add(30*time.Minute)); !errors.Is(err, workshop.ErrResourceTaken) {
		t.Errorf("a rental over the time set aside: %v", err)
	}

	// The job takes the hour set aside, not the minutes asked, and lets the
	// time set aside go.
	if opened, refused, err := workshop.OpenFleetTyreJobs(ctx, pool, rentalDesk(), []string{free}, "Däckbyte", 15); err != nil || opened != 1 || len(refused) != 0 {
		t.Fatalf("opened %d, refused %v, %v", opened, refused, err)
	}
	var length time.Duration
	if err := pool.QueryRow(ctx, `SELECT upper(period) - lower(period) FROM resource_blocks WHERE resource_id = $1 AND kind = 'workshop'`, freeRes).Scan(&length); err != nil || (time.Hour-length).Abs() > time.Second {
		t.Errorf("the job holds the car for %v, want the hour set aside, %v", length, err)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM resource_blocks WHERE resource_id = $1 AND kind = 'service' AND status = 'released'`, freeRes); n != 1 {
		t.Error("the time set aside was not let go when the job took it")
	}
	// A job that cannot have the car leaves its time set aside: the rented
	// car is out now.
	if opened, refused, err := workshop.OpenFleetTyreJobs(ctx, pool, rentalDesk(), []string{busy}, "Däckbyte", 15); err != nil || opened != 0 || len(refused) != 1 {
		t.Fatalf("a job on a car that is out: opened %d, refused %v, %v", opened, refused, err)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM resource_blocks WHERE resource_id = $1 AND kind = 'service' AND status = 'confirmed'`, busyRes); n != 1 {
		t.Error("a refused job let the time set aside go")
	}
	// Let go, the car can be given time again.
	if _, err := pool.Exec(ctx, `UPDATE resource_blocks SET status = 'released', ended_at = clock_timestamp() WHERE resource_id = $1 AND kind = 'service'`, busyRes); err != nil {
		t.Fatal(err)
	}
	if set, _, err := workshop.SetAsideFleetTyreTime(ctx, pool, rentalDesk(), []string{busy}, "winter", by, 60); err != nil || set != 1 {
		t.Errorf("time set aside again after it was let go: set %d, %v", set, err)
	}
}

// A profile that asks for winter tyres in the winter: a rental between
// 1 December and 31 March on a car not standing on a winter or an all-season set
// lacks them at handover, whoever runs the shop may let it go with a reason, and
// neither a summer rental nor a profile that does not ask is held up.
func TestAWinterRentalOnTheWrongTyresLacksThemAndMayBeLetGoWithAReason(t *testing.T) {
	pool := setup(t)
	ctx := context.Background()
	v := rentableVan(t, pool)
	car := profileFor(t, pool, workshop.ProfileCar)
	winterDay := func(d int) time.Time { return time.Date(2031, 1, d, 9, 0, 0, 0, time.UTC) }
	hasGap := func(booking, code string) bool {
		gaps, err := workshop.RentalBookingGaps(ctx, pool, rentalDesk(), booking)
		if err != nil {
			t.Fatal(err)
		}
		for _, g := range gaps {
			if g.Code == code {
				return true
			}
		}
		return false
	}
	// A profile that does not ask: no gap, whatever the car stands on.
	notAsked, err := v.book(pool, winterDay(10), winterDay(12))
	if err != nil {
		t.Fatal(err)
	}
	if hasGap(notAsked, workshop.GapWinterTyres) {
		t.Fatal("a profile that does not ask lacks winter tyres")
	}
	rules := car.Rules
	rules.WinterTyresRequired = true
	if _, err := workshop.SaveRentalProfile(ctx, pool, rentalOwner(), car.ID, rules); err != nil {
		t.Fatal(err)
	}
	winter, err := v.book(pool, winterDay(20), winterDay(22))
	if err != nil {
		t.Fatal(err)
	}
	if !hasGap(winter, workshop.GapWinterTyres) {
		t.Fatal("a winter rental with no set on the car does not lack winter tyres")
	}
	summer, err := v.book(pool, in2031(10, 9), in2031(12, 9))
	if err != nil {
		t.Fatal(err)
	}
	if hasGap(summer, workshop.GapWinterTyres) {
		t.Error("a rental in May lacks winter tyres")
	}
	// Summer tyres on the car do not do; the rental desk may not let it go.
	var vehicle string
	if err := pool.QueryRow(ctx, `SELECT r.vehicle_id::text FROM resources r WHERE r.id = $1`, v.resource).Scan(&vehicle); err != nil {
		t.Fatal(err)
	}
	if _, err := workshop.CreateShopTyreSet(ctx, pool, rentalOwner(), summerSet("", vehicle)); err != nil {
		t.Fatal(err)
	}
	if !hasGap(winter, workshop.GapWinterTyres) {
		t.Error("summer tyres on the car do for the winter")
	}
	if err := workshop.OverrideHandoverGap(ctx, pool, rentalDesk(), winter, workshop.GapWinterTyres, "Kunden hämtar däck"); !errors.Is(err, access.ErrForbidden) {
		t.Errorf("the rental desk let it go: %v", err)
	}
	if err := workshop.OverrideHandoverGap(ctx, pool, rentalOwner(), winter, workshop.GapWinterTyres, " "); !errors.Is(err, workshop.ErrInvalid) {
		t.Errorf("let go with no reason: %v", err)
	}
	if err := workshop.OverrideHandoverGap(ctx, pool, rentalOwner(), winter, workshop.GapWinterTyres, "Vinterdäcken sätts på vid hämtningen"); err != nil {
		t.Fatal(err)
	}
	if hasGap(winter, workshop.GapWinterTyres) {
		t.Error("a gap let go is still a gap")
	}
	// A winter set fitted takes the gap away on its own.
	other, err := v.book(pool, winterDay(25), winterDay(27))
	if err != nil {
		t.Fatal(err)
	}
	if !hasGap(other, workshop.GapWinterTyres) {
		t.Fatal("another winter rental does not lack them")
	}
	n := summerSet("", "")
	n.Season = workshop.SeasonWinterFriction
	id, err := workshop.CreateShopTyreSet(ctx, pool, rentalOwner(), n)
	if err != nil {
		t.Fatal(err)
	}
	if err := workshop.MoveTyreSet(ctx, pool, rentalOwner(), id, vehicle); err != nil {
		t.Fatalf("fitting a winter set: %v", err)
	}
	if hasGap(other, workshop.GapWinterTyres) {
		t.Error("a winter set on the car still lacks winter tyres")
	}
}

// A car that needs a change for winter says how many rentals still to come fall
// in the winter period, so the desk sees the handovers that will lack tyres.
func TestACarOnTheWrongTyresSaysHowManyWinterRentalsAreComing(t *testing.T) {
	pool := setup(t)
	ctx := context.Background()
	v := rentableVan(t, pool)
	if _, err := v.book(pool, time.Date(2031, 1, 10, 9, 0, 0, 0, time.UTC), time.Date(2031, 1, 12, 9, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	// One that starts in November and runs into December counts; one in May does not.
	if _, err := v.book(pool, time.Date(2030, 11, 29, 9, 0, 0, 0, time.UTC), time.Date(2030, 12, 2, 9, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if _, err := v.book(pool, in2031(10, 9), in2031(12, 9)); err != nil {
		t.Fatal(err)
	}
	rows, err := workshop.FleetTyreChange(ctx, pool, rentalDesk(), "winter")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.WinterRentals == 2 {
			return
		}
	}
	t.Errorf("no car counts two winter rentals: %+v", rows)
}
