package workshop

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/RedaEkengren/FreeSMS/internal/access"
	"github.com/RedaEkengren/FreeSMS/internal/database"
)

// The fleet's tyre change (#233): every car in the fleet that is not on the
// right season's tyres, listed against a date the shop sets, and a job opened
// for each the desk picks. A tyre change is work of a known length, on exactly
// the cars that have rentals coming, so its job holds the car for the time the
// desk says and not, as any other job does, with no end: a rental after that
// stands, and one inside it refuses the job. Time can be set aside ahead, before
// the date the shop wants the fleet done by; the job then takes that length.

var (
	errFleetSeason = fmt.Errorf("%w: summer or winter", ErrInvalid)
	errFleetUnits  = fmt.Errorf("%w: pick from 1 to 100 units", ErrInvalid)
	errFleetTime   = fmt.Errorf("%w: a change takes from 15 minutes to 24 hours", ErrInvalid)
	errFleetBy     = fmt.Errorf("%w: say the date the change is to be done by, later than today", ErrInvalid)
)

// FleetTyreRow is one car of the fleet and what it stands on.
type FleetTyreRow struct {
	UnitID       string
	Label        string
	Registration string
	// The season of the set on the car now, empty when it has none recorded.
	OnSeason string
	// The shop's own sets of the right season in storage, any of which could be fitted.
	StoredRight int
	// Whether it needs a change for the season asked.
	NeedsChange bool
	// How many rentals still to come, held or confirmed, touch the winter
	// period, 1 December to 31 March: for a car that needs a change, each is a
	// handover that will lack its tyres.
	WinterRentals int
	// The time set aside for its change, if there is some still to come.
	AsideFrom, AsideTo *time.Time
	// Whether a job is open on it now: it is in the workshop already.
	InWorkshop bool
}

// FleetTyreMinutes is how long a car is in for its tyres until the desk says
// otherwise.
const FleetTyreMinutes = 60

// activeTyreTime is the time set aside for a unit's change that is still to
// come or running, as a row (block id, from, to); u is the unit's alias.
const activeTyreTime = `
	SELECT k.id, lower(k.period) AS f, upper(k.period) AS t FROM fleet_tyre_blocks fb JOIN resource_blocks k ON k.id = fb.block_id
	WHERE fb.unit_id = u.id AND k.status = 'confirmed' AND upper(k.period) > clock_timestamp() ORDER BY lower(k.period) LIMIT 1`

// seasonsFor are the sets that will do for a season: all-season where allowed,
// which is taken as allowed.
func seasonsFor(season string) []string {
	if season == "winter" {
		return []string{SeasonWinterStudded, SeasonWinterFriction, SeasonAllSeason}
	}
	return []string{SeasonSummer, SeasonAllSeason}
}

// FleetTyreChange lists every car in the fleet now with the season of the set it
// stands on, those that do not suit the season first. For the rental desk, in a
// shop that runs the rental and the workshop.
func FleetTyreChange(ctx context.Context, pool *pgxpool.Pool, scope access.Scope, season string) ([]FleetTyreRow, error) {
	if !scope.Role.HandsOverRentals() {
		return nil, access.ErrForbidden
	}
	if err := scope.Require(access.Rental, access.Workshop); err != nil {
		return nil, err
	}
	if season != "summer" && season != "winter" {
		return nil, errFleetSeason
	}
	var out []FleetTyreRow
	err := database.InScope(ctx, pool, scope, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT u.id::text, u.fleet_number || coalesce(' · ' || reg.registration, ''), coalesce(reg.registration, ''),
			       coalesce((SELECT ts.season FROM tyre_sets ts
			                 WHERE (SELECT e.vehicle_id FROM tyre_set_vehicle_events e WHERE e.tyre_set_id = ts.id ORDER BY e.seq DESC LIMIT 1) = r.vehicle_id
			                   AND NOT EXISTS (SELECT 1 FROM tyre_set_exits x WHERE x.tyre_set_id = ts.id)
			                 ORDER BY ts.created_at DESC LIMIT 1), ''),
			       (SELECT count(*)::int FROM tyre_sets ts JOIN shop_own_customers o ON o.customer_id = ts.customer_id
			        JOIN tyre_set_placements pl ON pl.tyre_set_id = ts.id AND pl.removed_at IS NULL
			        WHERE ts.season = ANY($1)),
			       (SELECT count(*)::int FROM resource_blocks k
			        WHERE k.resource_id = u.resource_id AND k.kind = 'rental' AND k.status IN ('held', 'confirmed')
			          AND NOT (k.status = 'held' AND k.expires_at <= clock_timestamp())
			          AND (upper_inf(k.period) OR upper(k.period) > clock_timestamp())
			          AND EXISTS (SELECT 1 FROM generate_series(extract(year FROM lower(k.period) AT TIME ZONE z.timezone)::int - 1,
			                                                    extract(year FROM CASE WHEN upper_inf(k.period) THEN greatest(lower(k.period), clock_timestamp()) + interval '1 year' ELSE upper(k.period) END AT TIME ZONE z.timezone)::int) y
			                      WHERE k.period && tstzrange(make_timestamptz(y, 12, 1, 0, 0, 0, z.timezone), make_timestamptz(y + 1, 4, 1, 0, 0, 0, z.timezone)))),
			       aside.f, aside.t,
			       EXISTS (SELECT 1 FROM work_orders w WHERE w.vehicle_id = r.vehicle_id
			                AND w.state NOT IN ('closed', 'cancelled', 'declined') AND w.corrects_work_order_id IS NULL)
			FROM rental_units u CROSS JOIN (SELECT timezone FROM shops LIMIT 1) z
			JOIN resources r ON r.id = u.resource_id AND r.retired_at IS NULL AND r.vehicle_id IS NOT NULL
			JOIN fleet_memberships m ON m.unit_id = u.id AND m.left_at IS NULL
			LEFT JOIN vehicle_registrations reg ON reg.vehicle_id = r.vehicle_id AND reg.valid_to IS NULL
			LEFT JOIN LATERAL (`+activeTyreTime+`) aside ON true
			ORDER BY u.fleet_number`, seasonsFor(season))
		if err != nil {
			return fmt.Errorf("read the fleet's tyres: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var f FleetTyreRow
			if err := rows.Scan(&f.UnitID, &f.Label, &f.Registration, &f.OnSeason, &f.StoredRight, &f.WinterRentals,
				&f.AsideFrom, &f.AsideTo, &f.InWorkshop); err != nil {
				return err
			}
			f.NeedsChange = !slices.Contains(seasonsFor(season), f.OnSeason)
			out = append(out, f)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(out, func(a, b FleetTyreRow) int {
		switch {
		case a.NeedsChange && !b.NeedsChange:
			return -1
		case !a.NeedsChange && b.NeedsChange:
			return 1
		}
		return 0
	})
	return out, nil
}

// SetAsideFleetTyreTime sets time aside for the tyre change of each of the
// units: the first free stretch of that many minutes from tomorrow morning to
// the end of the day it is to be done by, as a service block on the unit's car,
// so nothing is rented over it. A unit with time set aside already keeps it.
// One with no such stretch is returned, nothing moved or cancelled, for
// somebody to decide on. For the rental desk, in a shop that runs the rental
// and the workshop.
func SetAsideFleetTyreTime(ctx context.Context, pool *pgxpool.Pool, scope access.Scope, unitIDs []string, season string, by time.Time, minutes int) (set int, unplaced []string, err error) {
	if !scope.Role.HandsOverRentals() {
		return 0, nil, access.ErrForbidden
	}
	if err := scope.Require(access.Rental, access.Workshop); err != nil {
		return 0, nil, err
	}
	if season != "summer" && season != "winter" {
		return 0, nil, errFleetSeason
	}
	if len(unitIDs) < 1 || len(unitIDs) > 100 {
		return 0, nil, errFleetUnits
	}
	if minutes < 15 || minutes > 24*60 {
		return 0, nil, errFleetTime
	}
	for _, id := range unitIDs {
		if !looksLikeUUID(id) {
			return 0, nil, ErrNotFound
		}
	}
	type car struct {
		unit, resource string
		earlier        int
		has            bool
	}
	var cars []car
	var loc *time.Location
	if err := database.InScope(ctx, pool, scope, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		if loc, err = shopLocationTx(ctx, tx); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `
			SELECT u.id::text, u.resource_id::text, (SELECT count(*)::int FROM fleet_tyre_blocks fb WHERE fb.unit_id = u.id),
			       EXISTS (SELECT 1 FROM (`+activeTyreTime+`) a)
			FROM rental_units u JOIN resources r ON r.id = u.resource_id AND r.retired_at IS NULL AND r.vehicle_id IS NOT NULL
			JOIN fleet_memberships m ON m.unit_id = u.id AND m.left_at IS NULL
			WHERE u.id = ANY($1::uuid[]) ORDER BY u.fleet_number`, unitIDs)
		if err != nil {
			return fmt.Errorf("read the units: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var c car
			if err := rows.Scan(&c.unit, &c.resource, &c.earlier, &c.has); err != nil {
				return err
			}
			cars = append(cars, c)
		}
		return rows.Err()
	}); err != nil {
		return 0, nil, err
	}
	if len(cars) != len(unitIDs) {
		return 0, nil, ErrNotFound
	}
	now := time.Now()
	n := now.In(loc)
	// From eight the next morning to the end of the day it is to be done by.
	from := time.Date(n.Year(), n.Month(), n.Day(), 8, 0, 0, 0, loc)
	if !from.After(now) {
		from = from.AddDate(0, 0, 1)
	}
	deadline := time.Date(by.Year(), by.Month(), by.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, 1)
	dur := time.Duration(minutes) * time.Minute
	if by.IsZero() || deadline.Before(from.Add(dur)) {
		return 0, nil, errFleetBy
	}
	for _, c := range cars {
		if c.has {
			continue
		}
		blocks, err := ResourceBlocks(ctx, pool, scope, c.resource, now, deadline)
		if err != nil {
			return set, unplaced, err
		}
		var busy []busyPeriod
		for _, b := range blocks {
			if !b.Active(now) {
				continue
			}
			p := busyPeriod{from: b.From, open: b.To == nil}
			if b.To != nil {
				p.to = *b.To
			}
			busy = append(busy, p)
		}
		start, ok := firstFreeWindow(busy, from, deadline, dur)
		if !ok {
			unplaced = append(unplaced, c.unit)
			continue
		}
		// The key says which time set aside this is of the unit's: one let
		// go earlier is not found again by a new one.
		id, err := BookResource(ctx, pool, scope, ResourceBooking{
			ResourceID: c.resource, Kind: BlockService, From: start, To: start.Add(dur),
			Key:    fmt.Sprintf("tyres:%s:%s:%d", c.unit, season, c.earlier),
			Reason: "Tyre change",
		})
		if isTaken(err) {
			// Something took the time between looking and booking.
			unplaced = append(unplaced, c.unit)
			continue
		}
		if err != nil {
			return set, unplaced, err
		}
		if err := database.InScope(ctx, pool, scope, func(ctx context.Context, tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `
				INSERT INTO fleet_tyre_blocks (shop_id, unit_id, block_id, season, created_by) VALUES ($1, $2, $3, $4, NULLIF($5, '')::uuid)
				ON CONFLICT (block_id) DO NOTHING`, scope.ShopID, c.unit, id, season, scope.UserID)
			return err
		}); err != nil {
			return set, unplaced, err
		}
		set++
	}
	return set, unplaced, nil
}

// OpenFleetTyreJobs opens a job for the tyre change on each of the units, for the
// shop's own customer. The job holds its car from now for the time set aside
// for it, or for that many minutes when there is none, and the time set aside
// is let go in the same transaction. Each is its own transaction: a car the
// availability ledger cannot give for that long -- a rental holds it then --
// is returned and the others are opened, nothing moved or cancelled, and its
// time set aside left where it was. For the rental desk, in a shop that runs
// the rental and the workshop.
func OpenFleetTyreJobs(ctx context.Context, pool *pgxpool.Pool, scope access.Scope, unitIDs []string, complaint string, minutes int) (opened int, refused []string, err error) {
	if !scope.Role.HandsOverRentals() {
		return 0, nil, access.ErrForbidden
	}
	if err := scope.Require(access.Rental, access.Workshop); err != nil {
		return 0, nil, err
	}
	complaint = strings.TrimSpace(complaint)
	if len(unitIDs) < 1 || len(unitIDs) > 100 {
		return 0, nil, errFleetUnits
	}
	if complaint == "" || len(complaint) > 500 {
		return 0, nil, errServiceComplaint
	}
	if minutes < 15 || minutes > 24*60 {
		return 0, nil, errFleetTime
	}
	for _, id := range unitIDs {
		if !looksLikeUUID(id) {
			return opened, refused, ErrNotFound
		}
	}
	for _, id := range unitIDs {
		_, err := startTyreJobForUnit(ctx, pool, scope, id, complaint, minutes)
		switch {
		case err == nil:
			opened++
		case errors.Is(err, ErrResourceTaken):
			refused = append(refused, id)
		default:
			return opened, refused, err
		}
	}
	return opened, refused, nil
}

// startTyreJobForUnit is the job for a unit's car that holds it for a set time:
// the length of the time set aside for its change, which is let go here, or
// minutes when there is none. The complaint is in the shop's words, the
// customer the shop itself.
func startTyreJobForUnit(ctx context.Context, pool *pgxpool.Pool, scope access.Scope, unitID, complaint string, minutes int) (string, error) {
	var job string
	err := database.InScope(ctx, pool, scope, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := lockResourceOfTx(ctx, tx, `SELECT resource_id FROM rental_units WHERE id = $1`, unitID); err != nil {
			return err
		}
		var registration string
		if err := tx.QueryRow(ctx, `
			SELECT coalesce(reg.registration, '') FROM rental_units u JOIN resources r ON r.id = u.resource_id
			LEFT JOIN vehicle_registrations reg ON reg.vehicle_id = r.vehicle_id AND reg.valid_to IS NULL WHERE u.id = $1`, unitID).Scan(&registration); err != nil {
			return err
		}
		if registration == "" {
			return errServiceNoCar
		}
		// The time set aside goes first, and its length is the job's.
		var aside string
		var length time.Duration
		err := tx.QueryRow(ctx, `SELECT a.id::text, a.t - a.f FROM rental_units u, LATERAL (`+activeTyreTime+`) a WHERE u.id = $1`, unitID).Scan(&aside, &length)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			length = time.Duration(minutes) * time.Minute
		case err != nil:
			return fmt.Errorf("read the time set aside: %w", err)
		default:
			if _, err := tx.Exec(ctx, `
				UPDATE resource_blocks SET status = 'released', ended_at = clock_timestamp(), ended_by = NULLIF($2, '')::uuid WHERE id = $1`,
				aside, scope.UserID); err != nil {
				return fmt.Errorf("let the time set aside go: %w", err)
			}
		}
		own, err := ownCustomerTx(ctx, tx, scope)
		if err != nil {
			return err
		}
		// How long the job holds the car, for the trigger that blocks it
		// (migration 0170), and for this job alone.
		if _, err := tx.Exec(ctx, `SELECT set_config('app.job_holds_until', (clock_timestamp() + $1::interval)::text, true)`, length); err != nil {
			return fmt.Errorf("say how long the job holds the car: %w", err)
		}
		if job, err = takeInForTx(ctx, tx, scope, registration, complaint, nil, Details{}, own); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `SELECT set_config('app.job_holds_until', '', true)`)
		return err
	})
	return job, err
}
