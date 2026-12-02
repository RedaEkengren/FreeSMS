package workshop

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/RedaEkengren/FreeSMS/internal/access"
	"github.com/RedaEkengren/FreeSMS/internal/database"
)

// The purposes a plate is handed out for.
var PlateUsePurposes = []string{"test_drive", "transport", "inspection", "other"}

var (
	errPlateLicence    = fmt.Errorf("%w: a licence has a reference, an insurer and a policy, and ends no earlier than it starts", ErrInvalid)
	errPlateWhat       = fmt.Errorf("%w: give the plate, as it reads", ErrInvalid)
	errPlateExpired    = fmt.Errorf("%w: the dealer licence has expired, so no plate of it can be handed out", ErrInvalid)
	errPlateGone       = fmt.Errorf("%w: that plate is lost or retired and cannot be handed out", ErrInvalid)
	errPlateOut        = fmt.Errorf("%w: that plate is out on another car already, or this car already carries a plate", ErrInvalid)
	errPlatePurpose    = fmt.Errorf("%w: say what it is for: test drive, transport, inspection or other", ErrInvalid)
	errPlateDriver     = fmt.Errorf("%w: say whose driving licence was checked (category and when it ends), and when the car is expected back", ErrInvalid)
	errPlateDriverGone = fmt.Errorf("%w: the driver's licence has ended or ends before the car is back", ErrInvalid)
	errPlateBack       = fmt.Errorf("%w: that use is not out", ErrInvalid)
	errPlateEvent      = fmt.Errorf("%w: say lost, found or retired, and why, in 300 characters or fewer", ErrInvalid)
)

// DealerLicence is a licence for dealer plates and what insures them.
type DealerLicence struct {
	ID                 string
	Reference          string
	ValidFrom, ValidTo time.Time
	Insurer, Policy    string
	Expired, EndsSoon  bool
}

// AddDealerLicence records a licence, or its renewal: another row beside the
// old. For whoever runs the shop, in a shop that runs the car sales.
func AddDealerLicence(ctx context.Context, pool *pgxpool.Pool, scope access.Scope, l DealerLicence) (string, error) {
	if !scope.Role.RunsTheShop() {
		return "", access.ErrForbidden
	}
	if err := scope.Require(access.Dealer); err != nil {
		return "", err
	}
	l.Reference, l.Insurer, l.Policy = strings.TrimSpace(l.Reference), strings.TrimSpace(l.Insurer), strings.TrimSpace(l.Policy)
	if l.Reference == "" || l.Insurer == "" || l.Policy == "" || utf8.RuneCountInString(l.Reference) > 100 ||
		utf8.RuneCountInString(l.Insurer) > 200 || utf8.RuneCountInString(l.Policy) > 100 || l.ValidFrom.IsZero() || l.ValidTo.Before(l.ValidFrom) {
		return "", errPlateLicence
	}
	var id string
	err := database.InScope(ctx, pool, scope, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			INSERT INTO dealer_licences (shop_id, reference, valid_from, valid_to, insurer, policy, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, NULLIF($7, '')::uuid) RETURNING id::text`,
			scope.ShopID, l.Reference, l.ValidFrom, l.ValidTo, l.Insurer, l.Policy, scope.UserID).Scan(&id)
	})
	return id, err
}

// AddDealerPlate puts a plate under a licence.
func AddDealerPlate(ctx context.Context, pool *pgxpool.Pool, scope access.Scope, licenceID, plate string) (string, error) {
	if !scope.Role.RunsTheShop() {
		return "", access.ErrForbidden
	}
	if err := scope.Require(access.Dealer); err != nil {
		return "", err
	}
	plate = NormaliseRegistration(plate)
	if plate == "" || utf8.RuneCountInString(plate) > 20 {
		return "", errPlateWhat
	}
	if !looksLikeUUID(licenceID) {
		return "", ErrNotFound
	}
	var id string
	err := database.InScope(ctx, pool, scope, func(ctx context.Context, tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			INSERT INTO dealer_plates (shop_id, licence_id, plate, created_by)
			SELECT $1, l.id, $3, NULLIF($4, '')::uuid FROM dealer_licences l WHERE l.id = $2
			RETURNING id::text`, scope.ShopID, licenceID, plate, scope.UserID).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if isUniqueViolation(err, "dealer_plates_shop_id_plate_key") {
			return fmt.Errorf("%w: the shop has that plate already", ErrInvalid)
		}
		return err
	})
	return id, err
}

// MarkDealerPlate says a plate is lost, found again or retired.
func MarkDealerPlate(ctx context.Context, pool *pgxpool.Pool, scope access.Scope, plateID, kind, reason string) error {
	if !scope.Role.SellsVehicles() {
		return access.ErrForbidden
	}
	if err := scope.Require(access.Dealer); err != nil {
		return err
	}
	reason = strings.TrimSpace(reason)
	if (kind != "lost" && kind != "found" && kind != "retired") || reason == "" || utf8.RuneCountInString(reason) > 300 {
		return errPlateEvent
	}
	if !looksLikeUUID(plateID) {
		return ErrNotFound
	}
	return database.InScope(ctx, pool, scope, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('plate:' || $1))`, plateID); err != nil {
			return err
		}
		var one string
		if err := tx.QueryRow(ctx, `SELECT id::text FROM dealer_plates WHERE id = $1`, plateID).Scan(&one); errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		state, err := plateStateTx(ctx, tx, plateID)
		if err != nil {
			return err
		}
		if state == "retired" || (kind == "found" && state != "lost") || (kind == "lost" && state == "lost") {
			return fmt.Errorf("%w: the plate is %s already", ErrInvalid, state)
		}
		_, err = tx.Exec(ctx, `INSERT INTO dealer_plate_events (shop_id, plate_id, kind, reason, by) VALUES ($1, $2, $3, $4, NULLIF($5, '')::uuid)`,
			scope.ShopID, plateID, kind, reason, scope.UserID)
		return err
	})
}

// plateStateTx is "usable", "lost" or "retired": the newest event says.
func plateStateTx(ctx context.Context, tx pgx.Tx, plateID string) (string, error) {
	var kind string
	err := tx.QueryRow(ctx, `SELECT kind FROM dealer_plate_events WHERE plate_id = $1 ORDER BY seq DESC LIMIT 1`, plateID).Scan(&kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return "usable", nil
	}
	switch kind {
	case "lost", "retired":
		return kind, err
	}
	return "usable", err
}

// PlateHandOut is a plate going out on a car.
type PlateHandOut struct {
	PlateID   string
	VehicleID string
	// Or the car's registration, as it reads, when the id is not at hand.
	Registration string
	DriverID     string
	Purpose      string
	Expected     time.Time
	KmOut        *int
	Category     string
	LicenceEnd   time.Time
}

// HandOutPlate puts a plate on a car and sends it out. The driver's licence is
// recorded as checked -- category and when it ends, never the number -- and has
// to last until the car is expected back. A plate cannot be out twice, a car
// cannot carry two, a lost or retired plate cannot go, and a licence that has
// expired refuses everything. A car with a registration of its own is let go
// with a warning kept on the row, because whether the licence covers that is
// for the lawyer (#221). For the sales roles.
func HandOutPlate(ctx context.Context, pool *pgxpool.Pool, scope access.Scope, h PlateHandOut) (string, error) {
	if !scope.Role.SellsVehicles() {
		return "", access.ErrForbidden
	}
	if err := scope.Require(access.Dealer); err != nil {
		return "", err
	}
	if !looksLikeUUID(h.PlateID) || (h.VehicleID != "" && !looksLikeUUID(h.VehicleID)) || (h.VehicleID == "" && strings.TrimSpace(h.Registration) == "") || (h.DriverID != "" && !looksLikeUUID(h.DriverID)) {
		return "", ErrNotFound
	}
	if !slicesHas(PlateUsePurposes, h.Purpose) {
		return "", errPlatePurpose
	}
	h.Category = strings.TrimSpace(h.Category)
	if h.Category == "" || utf8.RuneCountInString(h.Category) > 20 || h.LicenceEnd.IsZero() || !h.Expected.After(time.Now()) {
		return "", errPlateDriver
	}
	if h.KmOut != nil && *h.KmOut < 0 {
		return "", errPlateDriver
	}
	var id string
	err := database.InScope(ctx, pool, scope, func(ctx context.Context, tx pgx.Tx) error {
		// The plate is the lock, as the rental unit is its own: two hand-outs of one
		// plate are made one after the other.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('plate:' || $1))`, h.PlateID); err != nil {
			return err
		}
		if h.VehicleID == "" {
			err := tx.QueryRow(ctx, `SELECT vehicle_id::text FROM vehicle_registrations WHERE normalised = $1 AND valid_to IS NULL`, NormaliseRegistration(h.Registration)).Scan(&h.VehicleID)
			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("%w: no car carries that registration", ErrInvalid)
			}
			if err != nil {
				return err
			}
		}
		var licenceEnds time.Time
		err := tx.QueryRow(ctx, `SELECT l.valid_to FROM dealer_plates p JOIN dealer_licences l ON l.id = p.licence_id WHERE p.id = $1`, h.PlateID).Scan(&licenceEnds)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		loc, err := shopLocationTx(ctx, tx)
		if err != nil {
			return err
		}
		today := time.Now().In(loc)
		if licenceEnds.Before(time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, licenceEnds.Location())) {
			return errPlateExpired
		}
		if state, err := plateStateTx(ctx, tx, h.PlateID); err != nil {
			return err
		} else if state != "usable" {
			return errPlateGone
		}
		expected := h.Expected.In(loc)
		if h.LicenceEnd.Before(time.Date(expected.Year(), expected.Month(), expected.Day(), 0, 0, 0, 0, h.LicenceEnd.Location())) {
			return errPlateDriverGone
		}
		var registered bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM vehicle_registrations WHERE vehicle_id = $1 AND valid_to IS NULL)`, h.VehicleID).Scan(&registered); err != nil {
			return err
		}
		err = tx.QueryRow(ctx, `
			INSERT INTO dealer_plate_uses (shop_id, plate_id, vehicle_id, driver_party_id, purpose, expected_back, km_out,
			                               licence_category, licence_expires, checked_by, registered_warning, handed_out_by)
			VALUES ($1, $2, $3, NULLIF($4, '')::uuid, $5, $6, $7, $8, $9, NULLIF($10, '')::uuid, $11, NULLIF($10, '')::uuid)
			RETURNING id::text`,
			scope.ShopID, h.PlateID, h.VehicleID, h.DriverID, h.Purpose, h.Expected, h.KmOut, h.Category, h.LicenceEnd, scope.UserID, registered).Scan(&id)
		if isExclusionViolation(err) {
			return errPlateOut
		}
		return err
	})
	return id, err
}

func slicesHas(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// ReturnPlate brings a plate back. The odometer is optional: a plate returned
// late with no reading is still returned, and says so by having none.
func ReturnPlate(ctx context.Context, pool *pgxpool.Pool, scope access.Scope, useID string, kmIn *int) error {
	if !scope.Role.SellsVehicles() {
		return access.ErrForbidden
	}
	if err := scope.Require(access.Dealer); err != nil {
		return err
	}
	if !looksLikeUUID(useID) {
		return ErrNotFound
	}
	if kmIn != nil && *kmIn < 0 {
		return errPlateDriver
	}
	return database.InScope(ctx, pool, scope, func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE dealer_plate_uses SET in_at = clock_timestamp(), km_in = $2 WHERE id = $1 AND in_at IS NULL`, useID, kmIn)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			var one int
			if err := tx.QueryRow(ctx, `SELECT 1 FROM dealer_plate_uses WHERE id = $1`, useID).Scan(&one); errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return errPlateBack
		}
		return nil
	})
}

// PlateUse is one use of a plate. The driver's name is given to the roles that
// see customer personal data, and left empty for the others.
type PlateUse struct {
	ID, Plate, VehicleID, Purpose string
	Out, Expected                 time.Time
	In                            *time.Time
	KmOut, KmIn                   *int
	Driver                        string
	LicenceCategory               string
	LicenceExpires                time.Time
	Warned                        bool
	Late                          bool
}

const plateUseSelect = `
	SELECT u.id::text, p.plate, u.vehicle_id::text, u.purpose, u.out_at, u.expected_back, u.in_at, u.km_out, u.km_in,
	       CASE WHEN $1 THEN ` + partyNameSQL + ` ELSE '' END, u.licence_category, u.licence_expires, u.registered_warning,
	       u.in_at IS NULL AND u.expected_back < clock_timestamp()
	FROM dealer_plate_uses u JOIN dealer_plates p ON p.id = u.plate_id LEFT JOIN parties pa ON pa.id = u.driver_party_id
	LEFT JOIN customers c ON c.id = pa.customer_id LEFT JOIN people cp ON cp.id = c.person_id LEFT JOIN people pp ON pp.id = pa.person_id`

func scanPlateUse(row pgx.Row) (PlateUse, error) {
	var u PlateUse
	err := row.Scan(&u.ID, &u.Plate, &u.VehicleID, &u.Purpose, &u.Out, &u.Expected, &u.In, &u.KmOut, &u.KmIn, &u.Driver,
		&u.LicenceCategory, &u.LicenceExpires, &u.Warned, &u.Late)
	return u, err
}

// PlateUses lists the uses, newest first, of one plate when given or of all.
func PlateUses(ctx context.Context, pool *pgxpool.Pool, scope access.Scope, plateID string, limit int) ([]PlateUse, error) {
	if !scope.Role.SellsVehicles() {
		return nil, access.ErrForbidden
	}
	if err := scope.Require(access.Dealer); err != nil {
		return nil, err
	}
	if plateID != "" && !looksLikeUUID(plateID) {
		return nil, ErrNotFound
	}
	if limit < 1 || limit > 500 {
		limit = 100
	}
	var out []PlateUse
	err := database.InScope(ctx, pool, scope, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, plateUseSelect+` WHERE ($2 = '' OR u.plate_id = NULLIF($2, '')::uuid) ORDER BY u.out_at DESC, u.id LIMIT $3`,
			scope.Role.SeesCustomerPersonalData(), plateID, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			u, err := scanPlateUse(rows)
			if err != nil {
				return err
			}
			out = append(out, u)
		}
		return rows.Err()
	})
	return out, err
}

// WhoHadPlate answers a fine: which use of a plate covers a moment. Nil when
// none does, which is its own answer -- a fine for a time with no recorded use.
func WhoHadPlate(ctx context.Context, pool *pgxpool.Pool, scope access.Scope, plate string, at time.Time) (*PlateUse, error) {
	if !scope.Role.SellsVehicles() {
		return nil, access.ErrForbidden
	}
	if err := scope.Require(access.Dealer); err != nil {
		return nil, err
	}
	plate = NormaliseRegistration(plate)
	var out *PlateUse
	err := database.InScope(ctx, pool, scope, func(ctx context.Context, tx pgx.Tx) error {
		u, err := scanPlateUse(tx.QueryRow(ctx, plateUseSelect+` WHERE p.plate = $2 AND u.out_at <= $3 AND (u.in_at IS NULL OR u.in_at > $3)`,
			scope.Role.SeesCustomerPersonalData(), plate, at))
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		out = &u
		return nil
	})
	return out, err
}

// DealerLicences lists the licences, the newest first, so a plate can be put
// under one: a renewal is another row, and the page offers them all. For
// whoever runs the shop, in a shop that runs the car sales.
func DealerLicences(ctx context.Context, pool *pgxpool.Pool, scope access.Scope) ([]DealerLicence, error) {
	if !scope.Role.RunsTheShop() {
		return nil, access.ErrForbidden
	}
	if err := scope.Require(access.Dealer); err != nil {
		return nil, err
	}
	var out []DealerLicence
	err := database.InScope(ctx, pool, scope, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT l.id::text, l.reference, l.valid_from, l.valid_to, l.insurer, l.policy,
			       l.valid_to < (clock_timestamp() AT TIME ZONE s.timezone)::date,
			       l.valid_to BETWEEN (clock_timestamp() AT TIME ZONE s.timezone)::date AND (clock_timestamp() AT TIME ZONE s.timezone)::date + 30
			FROM dealer_licences l, shops s ORDER BY l.valid_to DESC, l.created_at DESC`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var l DealerLicence
			if err := rows.Scan(&l.ID, &l.Reference, &l.ValidFrom, &l.ValidTo, &l.Insurer, &l.Policy, &l.Expired, &l.EndsSoon); err != nil {
				return err
			}
			out = append(out, l)
		}
		return rows.Err()
	})
	return out, err
}

// DealerPlate is a plate with its licence and where it is.
type DealerPlate struct {
	ID, Plate, State string
	LicenceID        string
	LicenceRef       string
	LicenceEnds      time.Time
	Out              bool
}

// DealerPlates lists the shop's plates and their licences' end dates.
func DealerPlates(ctx context.Context, pool *pgxpool.Pool, scope access.Scope) ([]DealerPlate, error) {
	if !scope.Role.SellsVehicles() {
		return nil, access.ErrForbidden
	}
	if err := scope.Require(access.Dealer); err != nil {
		return nil, err
	}
	var out []DealerPlate
	err := database.InScope(ctx, pool, scope, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT p.id::text, p.plate, l.id::text, l.reference, l.valid_to,
			       coalesce((SELECT CASE WHEN e.kind = 'found' THEN 'usable' ELSE e.kind END FROM dealer_plate_events e WHERE e.plate_id = p.id ORDER BY e.seq DESC LIMIT 1), 'usable'),
			       EXISTS (SELECT 1 FROM dealer_plate_uses u WHERE u.plate_id = p.id AND u.in_at IS NULL)
			FROM dealer_plates p JOIN dealer_licences l ON l.id = p.licence_id ORDER BY p.plate`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var p DealerPlate
			if err := rows.Scan(&p.ID, &p.Plate, &p.LicenceID, &p.LicenceRef, &p.LicenceEnds, &p.State, &p.Out); err != nil {
				return err
			}
			out = append(out, p)
		}
		return rows.Err()
	})
	return out, err
}

// platesWaiting is the queue's part (#158): a plate not back by its time, and a
// licence that ends within thirty days or has ended. For the sales roles.
func platesWaiting(ctx context.Context, pool *pgxpool.Pool, scope access.Scope) ([]ActionItem, error) {
	if !scope.Role.SellsVehicles() {
		return nil, nil
	}
	var out []ActionItem
	err := database.InScope(ctx, pool, scope, func(ctx context.Context, tx pgx.Tx) error {
		var late int
		var firstLate string
		var ends, ended int
		err := tx.QueryRow(ctx, `
			SELECT (SELECT count(*) FROM dealer_plate_uses WHERE in_at IS NULL AND expected_back < clock_timestamp()),
			       coalesce((SELECT p.plate FROM dealer_plate_uses u JOIN dealer_plates p ON p.id = u.plate_id
			                  WHERE u.in_at IS NULL AND u.expected_back < clock_timestamp() ORDER BY u.expected_back LIMIT 1), ''),
			       (SELECT count(*) FROM dealer_licences l WHERE l.valid_to >= current_date AND l.valid_to < current_date + 30
			           AND NOT EXISTS (SELECT 1 FROM dealer_licences n WHERE n.valid_to > l.valid_to)),
			       (SELECT count(*) FROM dealer_licences l WHERE l.valid_to < current_date
			           AND NOT EXISTS (SELECT 1 FROM dealer_licences n WHERE n.valid_to > l.valid_to))`).Scan(&late, &firstLate, &ends, &ended)
		if err != nil {
			return err
		}
		if late > 0 {
			out = append(out, ActionItem{Kind: "plate_overdue", Module: access.Dealer, SubjectKind: "dealer_plates", Text: firstLate, Urgency: UrgencyNow})
		}
		if ended > 0 {
			out = append(out, ActionItem{Kind: "plate_licence_ended", Module: access.Dealer, SubjectKind: "dealer_plates", Urgency: UrgencyNow})
		} else if ends > 0 {
			out = append(out, ActionItem{Kind: "plate_licence_ends", Module: access.Dealer, SubjectKind: "dealer_plates", Urgency: UrgencySoon})
		}
		return nil
	})
	return out, err
}

func isExclusionViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23P01"
}

// Returned reports whether the plate has come back.
func (u PlateUse) Returned() bool { return u.In != nil }

// BackAt is when it came back, or the zero time while it has not.
func (u PlateUse) BackAt() time.Time {
	if u.In == nil {
		return time.Time{}
	}
	return *u.In
}
