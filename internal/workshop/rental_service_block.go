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

// Time set aside for a service that falls due (#205): the first free stretch
// before the due date, long enough, as a held block on the unit's resource. It
// never takes time from anything booked, and when there is none it moves and
// cancels nothing: the service is left for somebody to decide on.

// ServiceHorizonDays is how far ahead a service that falls due is set aside for,
// until the shop says otherwise.
const ServiceHorizonDays = 30

var errServiceHorizon = fmt.Errorf("%w: from 1 to 365 days ahead", ErrInvalid)

func horizonTx(ctx context.Context, tx pgx.Tx) (int, error) {
	n := ServiceHorizonDays
	err := tx.QueryRow(ctx, `SELECT horizon_days FROM fleet_service_settings ORDER BY changed_at DESC, id LIMIT 1`).Scan(&n)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return 0, err
	}
	return n, nil
}

// SetServiceHorizon says how far ahead services that fall due are set aside time
// for. Whoever runs the shop.
func SetServiceHorizon(ctx context.Context, pool *pgxpool.Pool, scope access.Scope, days int) error {
	if !scope.Role.RunsTheShop() {
		return access.ErrForbidden
	}
	if err := scope.Require(access.Rental); err != nil {
		return err
	}
	if days < 1 || days > 365 {
		return errServiceHorizon
	}
	return database.InScope(ctx, pool, scope, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO fleet_service_settings (shop_id, horizon_days, changed_by) VALUES ($1, $2, NULLIF($3, '')::uuid)`,
			scope.ShopID, days, scope.UserID)
		return err
	})
}

// ServiceHorizonOf reads the horizon the shop has chosen. For the rental desk.
func ServiceHorizonOf(ctx context.Context, pool *pgxpool.Pool, scope access.Scope) (int, error) {
	if !scope.Role.HandsOverRentals() {
		return 0, access.ErrForbidden
	}
	var n int
	err := database.InScope(ctx, pool, scope, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		n, err = horizonTx(ctx, tx)
		return err
	})
	return n, err
}

type busyPeriod struct {
	from, to time.Time
	open     bool
}

// firstFreeWindow is the earliest start from from at which dur fits before
// deadline without touching any of the busy periods, and whether there is one.
func firstFreeWindow(busy []busyPeriod, from, deadline time.Time, dur time.Duration) (time.Time, bool) {
	slices.SortFunc(busy, func(a, b busyPeriod) int { return a.from.Compare(b.from) })
	cur := from
	for _, b := range busy {
		if !b.open && !b.to.After(cur) {
			continue
		}
		if !b.from.Before(cur.Add(dur)) {
			break
		}
		if b.open {
			return time.Time{}, false
		}
		cur = b.to
	}
	if cur.Add(dur).After(deadline) {
		return time.Time{}, false
	}
	return cur, true
}

// ServicesDueSoon lists what falls due within the horizon, soonest first, and
// whether time is set aside for each. For the rental desk. Reading is Core's.
func ServicesDueSoon(ctx context.Context, pool *pgxpool.Pool, scope access.Scope, horizonDays int) ([]ServiceRow, error) {
	if !scope.Role.HandsOverRentals() {
		return nil, access.ErrForbidden
	}
	var out []ServiceRow
	err := database.InScope(ctx, pool, scope, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		out, err = dueSoonTx(ctx, tx, horizonDays, time.Now())
		return err
	})
	return out, err
}

func dueSoonTx(ctx context.Context, tx pgx.Tx, horizonDays int, now time.Time) ([]ServiceRow, error) {
	rows, loc, err := serviceRowsTx(ctx, tx, "", now)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return withinHorizon(rows, loc, horizonDays, now), nil
}

// withinHorizon keeps the rows that fall due by the end of the day horizonDays ahead.
func withinHorizon(rows []ServiceRow, loc *time.Location, horizonDays int, now time.Time) []ServiceRow {
	n := now.In(loc)
	limit := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, horizonDays+1)
	var out []ServiceRow
	for _, r := range rows {
		if r.DueOn != nil && r.DueOn.Before(limit) {
			out = append(out, r)
		}
	}
	return out
}

// PlanDueServices sets time aside for every service that falls due within the
// horizon and has none: a held block in the first free stretch before the due
// date, held until that date. Services for which there is no stretch are
// returned, with nothing moved or cancelled, for somebody who plans to decide
// on. Run twice it sets nothing aside twice. For the rental desk, in a shop
// that runs the rental module.
func PlanDueServices(ctx context.Context, pool *pgxpool.Pool, scope access.Scope, horizonDays int) (planned int, unplaced []ServiceRow, err error) {
	if !scope.Role.HandsOverRentals() {
		return 0, nil, access.ErrForbidden
	}
	if err := scope.Require(access.Rental); err != nil {
		return 0, nil, err
	}
	if horizonDays < 1 || horizonDays > 365 {
		return 0, nil, fmt.Errorf("%w: from 1 to 365 days ahead", ErrInvalid)
	}
	now := time.Now()
	var due []ServiceRow
	var loc *time.Location
	if err := database.InScope(ctx, pool, scope, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		if due, err = dueSoonTx(ctx, tx, horizonDays, now); err != nil {
			return err
		}
		loc, err = shopLocationTx(ctx, tx)
		return err
	}); err != nil {
		return 0, nil, err
	}
	for _, group := range sameWeek(due) {
		id, err := planOne(ctx, pool, scope, group, now, loc)
		if err != nil {
			return planned, unplaced, err
		}
		if id == "" {
			unplaced = append(unplaced, group...)
			continue
		}
		planned += len(group)
	}
	return planned, unplaced, nil
}

// sameWeek gathers the services with nothing set aside, a unit at a time, so
// that those falling due within a week of the first of them share one block:
// the car goes to the workshop once. due is in date order already.
func sameWeek(due []ServiceRow) [][]ServiceRow {
	var groups [][]ServiceRow
	open := map[string]int{} // unit -> index of the group still taking more
	for _, r := range due {
		if r.Planned() || r.DueOn == nil {
			continue
		}
		if i, ok := open[r.UnitID]; ok {
			if first := groups[i][0].DueOn; r.DueOn.Sub(*first) <= 7*24*time.Hour {
				groups[i] = append(groups[i], r)
				continue
			}
		}
		open[r.UnitID] = len(groups)
		groups = append(groups, []ServiceRow{r})
	}
	return groups
}

// planOne sets time aside for one row, or returns "" when there is none to be
// had. The block is booked first, with a key of its own so a repeat finds it,
// and the row saying what it is for written after.
func planOne(ctx context.Context, pool *pgxpool.Pool, scope access.Scope, group []ServiceRow, now time.Time, loc *time.Location) (string, error) {
	// The earliest due date sets the deadline; the work of all of them is
	// done in one stay, so the durations add.
	r := group[0]
	for _, g := range group[1:] {
		r.Duration += g.Duration
	}
	n := now.In(loc)
	// From eight the next morning, to the end of the due day; a service already
	// due or past is looked for a fortnight ahead.
	from := time.Date(n.Year(), n.Month(), n.Day(), 8, 0, 0, 0, loc)
	if !from.After(now) {
		from = from.AddDate(0, 0, 1)
	}
	deadline := time.Date(r.DueOn.Year(), r.DueOn.Month(), r.DueOn.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, 1)
	if !deadline.After(from.Add(r.Duration)) {
		deadline = from.AddDate(0, 0, 14)
	}
	blocks, err := ResourceBlocks(ctx, pool, scope, r.ResourceID, now, deadline)
	if err != nil {
		return "", err
	}
	var busy []busyPeriod
	for _, b := range blocks {
		if !b.Active(now) {
			continue
		}
		busy = append(busy, busyPeriod{from: b.From, to: b.To.UTC(), open: b.To.IsZero()})
	}
	start, ok := firstFreeWindow(busy, from, deadline, r.Duration)
	if !ok {
		return "", nil
	}
	hold := deadline
	id, err := BookResource(ctx, pool, scope, ResourceBooking{
		ResourceID: r.ResourceID, Kind: BlockService, From: start, To: start.Add(r.Duration), HoldUntil: &hold,
		Key:    "service:" + r.PlanID + ":" + r.DueOn.Format("2006-01-02"),
		Reason: "Service due",
	})
	if err != nil {
		// Something took the time between looking and booking: no stretch.
		if isTaken(err) {
			return "", nil
		}
		return "", err
	}
	err = database.InScope(ctx, pool, scope, func(ctx context.Context, tx pgx.Tx) error {
		for _, g := range group {
			if _, err := tx.Exec(ctx, `
				INSERT INTO fleet_service_blocks (shop_id, plan_id, block_id, due_on, created_by) VALUES ($1, $2, $3, $4, NULLIF($5, '')::uuid)
				ON CONFLICT (block_id, plan_id) DO NOTHING`, scope.ShopID, g.PlanID, id, g.DueOn.Format("2006-01-02"), scope.UserID); err != nil {
				return err
			}
		}
		return nil
	})
	return id, err
}

func isTaken(err error) bool { return err != nil && errors.Is(err, ErrResourceTaken) }

// serviceWaiting is the queue's part of this (#158): how many services fall due
// within the horizon with no time set aside, for the rental desk. One count; the
// page it opens says which.
func serviceWaiting(ctx context.Context, pool *pgxpool.Pool, scope access.Scope) ([]ActionItem, error) {
	if !scope.Role.HandsOverRentals() {
		return nil, nil
	}
	var out []ActionItem
	err := database.InScope(ctx, pool, scope, func(ctx context.Context, tx pgx.Tx) error {
		// The plans first: a shop with none asks nothing more of the database.
		now := time.Now()
		all, loc, err := serviceRowsTx(ctx, tx, "", now)
		if err != nil || len(all) == 0 {
			return err
		}
		horizon, err := horizonTx(ctx, tx)
		if err != nil {
			return err
		}
		rows := withinHorizon(all, loc, horizon, now)
		unplanned := 0
		for _, r := range rows {
			if !r.Planned() {
				unplanned++
			}
		}
		if unplanned > 0 {
			out = append(out, ActionItem{Kind: "service_due", Module: access.Rental, SubjectKind: "rental_service", Count: unplanned, Urgency: UrgencySoon})
		}
		return nil
	})
	return out, err
}

var errServiceBlock = fmt.Errorf("%w: there is no time set aside for that service to confirm", ErrInvalid)

// ConfirmServiceBlock makes the time set aside for a service a booking: it no
// longer runs out on the due date. For the rental desk.
func ConfirmServiceBlock(ctx context.Context, pool *pgxpool.Pool, scope access.Scope, blockID string) error {
	if !scope.Role.HandsOverRentals() {
		return access.ErrForbidden
	}
	if err := scope.Require(access.Rental); err != nil {
		return err
	}
	if !looksLikeUUID(blockID) {
		return ErrNotFound
	}
	var ok bool
	if err := database.InScope(ctx, pool, scope, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM fleet_service_blocks WHERE block_id = $1)`, blockID).Scan(&ok)
	}); err != nil {
		return err
	}
	if !ok {
		return errServiceBlock
	}
	return ConfirmBlock(ctx, pool, scope, blockID)
}

// StartServiceJob opens a workshop job on the unit's car for a service that has
// time set aside, and lets that time go in the same transaction so the job's own
// block takes its place: from now, for the time the kind's plan gives. A rental
// booked after that stands; if the car cannot be had for that long, nothing is
// done. The
// shop's own customer is the job's. The complaint is the shop's own words. For
// the rental desk, in a shop that runs both the rental and the workshop.
func StartServiceJob(ctx context.Context, pool *pgxpool.Pool, scope access.Scope, unitID, kind, complaint string) (string, error) {
	if !scope.Role.HandsOverRentals() {
		return "", access.ErrForbidden
	}
	if err := scope.Require(access.Rental, access.Workshop); err != nil {
		return "", err
	}
	if !looksLikeUUID(unitID) {
		return "", ErrNotFound
	}
	if !slices.Contains(ServiceKinds, kind) {
		return "", errServiceKind
	}
	complaint = strings.TrimSpace(complaint)
	if complaint == "" || len(complaint) > 500 {
		return "", errServiceComplaint
	}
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
		// The time set aside for this kind goes first, in this transaction.
		if _, err := tx.Exec(ctx, `
			UPDATE resource_blocks b SET status = 'released', ended_at = clock_timestamp(), ended_by = NULLIF($3, '')::uuid
			FROM fleet_service_blocks f JOIN fleet_service_plans p ON p.id = f.plan_id
			WHERE b.id = f.block_id AND p.unit_id = $1 AND p.kind = $2 AND b.status IN ('held', 'confirmed')
			  AND `+blockSharedWithUndone,
			unitID, kind, scope.UserID); err != nil {
			return err
		}
		own, err := ownCustomerTx(ctx, tx, scope)
		if err != nil {
			return err
		}
		// A service is work of a known length: the job holds the car for
		// the time its plan gives and not with no end, so a rental booked
		// after it stands (migration 0170). With no plan for the kind there
		// is no length to go by, and the job is open-ended as any other.
		var minutes int
		err = tx.QueryRow(ctx, `
			SELECT p.duration_minutes FROM fleet_service_plans p
			WHERE p.unit_id = $1 AND p.kind = $2 AND p.in_use
			  AND NOT EXISTS (SELECT 1 FROM fleet_service_plans n WHERE n.replaces_id = p.id)`, unitID, kind).Scan(&minutes)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("read the service plan: %w", err)
		}
		if minutes > 0 {
			if _, err := tx.Exec(ctx, `SELECT set_config('app.job_holds_until', (clock_timestamp() + $1::interval)::text, true)`,
				time.Duration(minutes)*time.Minute); err != nil {
				return fmt.Errorf("say how long the job holds the car: %w", err)
			}
		}
		if job, err = takeInForTx(ctx, tx, scope, registration, complaint, nil, Details{}, own); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `SELECT set_config('app.job_holds_until', '', true)`)
		return err
	})
	return job, err
}

var (
	errServiceComplaint = fmt.Errorf("%w: say what the job is, in 500 characters or fewer", ErrInvalid)
	errServiceNoCar     = fmt.Errorf("%w: a unit that is not a car with a registration has no workshop job", ErrInvalid)
)

// blockSharedWithUndone is the condition that lets a block go only when no
// other kind of service it was set aside for is still waiting to be done: a
// block shared by two kinds outlasts the first of them.
const blockSharedWithUndone = `NOT EXISTS (
	SELECT 1 FROM fleet_service_blocks f2 JOIN fleet_service_plans p2 ON p2.id = f2.plan_id
	WHERE f2.block_id = f.block_id AND p2.unit_id = p.unit_id AND p2.kind <> p.kind
	  AND NOT EXISTS (SELECT 1 FROM fleet_service_done d WHERE d.unit_id = p2.unit_id AND d.kind = p2.kind AND d.created_at >= f2.created_at))`
