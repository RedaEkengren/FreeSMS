package workshop

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/RedaEkengren/FreeSMS/internal/access"
	"github.com/RedaEkengren/FreeSMS/internal/database"
)

// One vehicle, one story (#206): what happened to it in the workshop, in
// the dealer's stock and in the rental fleet, in the order it happened,
// with the plates it has carried, the days it changed hands and what its
// odometer was read at in between.
// Nothing is copied into a table of its own: each module's rows are read
// when the page is, in one statement, and an entry is a moment, what
// happened and where to go -- never a customer, a renter, a buyer or a
// price. Who may see which module's entries is that module's own rule: the
// same role that may open a stock unit, a rental booking or a damage case
// is the one that is told it happened, so an entry a role may not see is
// not asked for and leaves no trace.

// StoryEntry is one thing that happened to a vehicle.
type StoryEntry struct {
	At     time.Time
	Module access.Module
	// What happened, as a catalogue key; with %s it takes Text.
	Says string
	Text string
	// Where it is read in full, or "" when the module is switched off:
	// its history stays, its pages are not there.
	Link string
}

// The story's kinds and what each says.
var storySays = map[string]string{
	"job":               "Workshop job %s",
	"stock_purchase":    "Bought into stock",
	"stock_trade_in":    "Taken in trade into stock",
	"stock_consignment": "Taken into stock on consignment",
	"stock_repurchase":  "Bought back into stock",
	"stock_defleet":     "Moved from the rental fleet into stock",
	"stock_import":      "Imported into stock",
	"stock_for_sale":    "Put up for sale",
	"stock_delivered":   "Delivered to its buyer",
	"stock_closed":      "Left stock without a sale",
	"stock_written_off": "Written off",
	"test_drive":        "Out on a test drive",
	"fleet_joined":      "Put in the rental fleet as %s",
	"fleet_left":        "Taken out of the rental fleet",
	"rental_out":        "Rented out",
	"rental_back":       "Back from a rental",
	"damage":            "Damage found",
	"registered":        "Registered as %s",
	"owner_changed":     "A new owner",
	"odometer":          "Odometer read: %s km",
	"odometer_lower":    "Odometer read: %s km, lower than the reading before",
}

// StorySentences is every sentence the story can say, for the catalogue's
// completeness test.
func StorySentences() []string {
	out := make([]string, 0, len(storySays))
	for _, s := range storySays {
		out = append(out, s)
	}
	return out
}

var storyLinks = map[string]string{
	"job": "/jobs/", "stock": "/cars/stock/", "test_drive": "/cars/test-drives/",
	"unit": "/rental/units/", "booking": "/rental/bookings/", "damage": "/rental/damage/",
}

// The story's sources: kind, moment, module, text, where it links, and the
// row linked to. $1 is the vehicle; a vehicle merged into it brings its
// story with it.
const (
	storyVehicles = `(SELECT id FROM vehicles WHERE id = $1 OR merged_into = $1)`
	// Core's own rows about the vehicle: the plates it has carried, the days
	// it changed hands -- the day, never the owner -- and what its odometer
	// has been read at, a reading lower than the one before said so. They
	// belong to no module and link nowhere: the page they are on is theirs.
	storyCore = `
		SELECT 'registered', g.valid_from, '', g.registration, '', ''
		FROM vehicle_registrations g WHERE g.vehicle_id IN ` + storyVehicles + `
		UNION ALL
		SELECT 'owner_changed', o.owned_from, '', '', '', ''
		FROM vehicle_ownership o WHERE o.vehicle_id IN ` + storyVehicles + `
		UNION ALL
		SELECT CASE WHEN k.decreasing THEN 'odometer_lower' ELSE 'odometer' END, k.read_at, '',
		       replace(to_char(k.km, 'FM999,999,999'), ',', chr(160)), '', ''
		FROM odometer_readings k WHERE k.vehicle_id IN ` + storyVehicles + `
		UNION ALL`
	storyJobs = `
		SELECT 'job', w.opened_at, 'workshop', '#' || w.number, 'job', w.id::text
		FROM work_orders w WHERE w.vehicle_id IN ` + storyVehicles
	storyStock = `
		SELECT 'stock_' || u.reason, u.opened_at, 'dealer', '', 'stock', u.id::text
		FROM stock_units u WHERE u.vehicle_id IN ` + storyVehicles + `
		UNION ALL
		SELECT 'stock_for_sale', u.first_for_sale_at, 'dealer', '', 'stock', u.id::text
		FROM stock_units u WHERE u.first_for_sale_at IS NOT NULL AND u.vehicle_id IN ` + storyVehicles + `
		UNION ALL
		SELECT 'stock_' || u.status, u.closed_at, 'dealer', '', 'stock', u.id::text
		FROM stock_units u WHERE u.closed_at IS NOT NULL AND u.status IN ('delivered', 'closed', 'written_off')
		  AND u.vehicle_id IN ` + storyVehicles
	storyTestDrives = `
		SELECT 'test_drive', e.at, 'dealer', '', 'test_drive', d.id::text
		FROM test_drive_events e JOIN test_drives d ON d.id = e.test_drive_id JOIN stock_units u ON u.id = d.stock_unit_id
		WHERE e.kind = 'started' AND u.vehicle_id IN ` + storyVehicles
	storyRental = `
		SELECT 'fleet_joined', m.joined_at, 'rental', ru.fleet_number, 'unit', ru.id::text
		FROM fleet_memberships m JOIN rental_units ru ON ru.id = m.unit_id WHERE m.vehicle_id IN ` + storyVehicles + `
		UNION ALL
		SELECT 'fleet_left', m.left_at, 'rental', '', 'unit', m.unit_id::text
		FROM fleet_memberships m WHERE m.left_at IS NOT NULL AND m.vehicle_id IN ` + storyVehicles + `
		UNION ALL
		SELECT CASE h.kind WHEN 'check_out' THEN 'rental_out' ELSE 'rental_back' END, h.at, 'rental', '', 'booking', b.id::text
		FROM rental_handovers h JOIN rental_bookings b ON b.id = h.booking_id
		JOIN rental_units ru ON ru.id = b.unit_id JOIN resources r ON r.id = ru.resource_id
		WHERE r.vehicle_id IN ` + storyVehicles + `
		UNION ALL
		SELECT 'damage', c.observed_at, 'rental', '', 'damage', c.id::text
		FROM damage_cases c WHERE c.vehicle_id IN ` + storyVehicles
)

// VehicleStory reads what has happened to a vehicle across the modules, the
// newest first. Every role may ask; each module's entries are read only for
// a role that module lets read them, and the workshop's jobs for everybody
// who may open the vehicle. With a module switched off its entries stay and
// their links go.
func VehicleStory(ctx context.Context, pool *pgxpool.Pool, scope access.Scope, vehicleID string) ([]StoryEntry, error) {
	page, err := readStory(ctx, pool, scope, vehicleID, time.Time{}, 0)
	return page.Entries, err
}

// StoryPageSize is how many entries of a vehicle's story a page holds. A
// page is never cut between two things that happened at the same moment,
// so one may hold a few more.
const StoryPageSize = 50

// StoryPage is a part of a vehicle's story, the newest first.
type StoryPage struct {
	Entries []StoryEntry
	// The moment to ask for what came before this page, or zero when
	// nothing did.
	Earlier time.Time
	// Whether the whole story, not this page alone, has anything from
	// outside the workshop (StoryAcrossModules).
	AcrossModules bool
}

// VehicleStoryPage is VehicleStory a page at a time (#206): the newest
// entries, or with before set the ones before that moment. A rental car
// some years old has hundreds, and its page is opened on a phone in the
// yard. Under VehicleStory's rules, in one statement however long the story.
func VehicleStoryPage(ctx context.Context, pool *pgxpool.Pool, scope access.Scope, vehicleID string, before time.Time) (StoryPage, error) {
	return readStory(ctx, pool, scope, vehicleID, before, StoryPageSize)
}

func readStory(ctx context.Context, pool *pgxpool.Pool, scope access.Scope, vehicleID string, before time.Time, size int) (StoryPage, error) {
	var page StoryPage
	if !looksLikeUUID(vehicleID) {
		return page, ErrNotFound
	}
	sources := []string{storyCore + storyJobs}
	if scope.Role.BuysVehicles() || scope.Role.SellsVehicles() {
		sources = append(sources, storyStock)
	}
	if scope.Role.SellsVehicles() {
		sources = append(sources, storyTestDrives)
	}
	if scope.Role.HandsOverRentals() {
		sources = append(sources, storyRental)
	}
	var from *time.Time
	if !before.IsZero() {
		from = &before
	}
	// The page ends at the moment of its last entry, taken whole: asking
	// for what came before that moment then misses nothing and repeats
	// nothing. Size 0 is the whole story.
	err := database.InScope(ctx, pool, scope, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			WITH s (kind, at, module, text, link, id) AS (`+strings.Join(sources, " UNION ALL ")+`),
			     asked AS (SELECT * FROM s WHERE $2::timestamptz IS NULL OR at < $2),
			     last AS (SELECT at FROM asked WHERE $3 > 0 ORDER BY at DESC OFFSET greatest($3 - 1, 0) LIMIT 1)
			SELECT a.kind, a.at, a.module, a.text, a.link, a.id,
			       EXISTS (SELECT 1 FROM asked e WHERE e.at < (SELECT at FROM last)),
			       EXISTS (SELECT 1 FROM s WHERE s.module NOT IN ('', 'workshop'))
			FROM asked a WHERE a.at >= coalesce((SELECT at FROM last), '-infinity')
			ORDER BY 2 DESC, 1, 4, 6`, vehicleID, from, size)
		if err != nil {
			return fmt.Errorf("read the vehicle's story: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var kind, module, link, id string
			var more bool
			var e StoryEntry
			if err := rows.Scan(&kind, &e.At, &module, &e.Text, &link, &id, &more, &page.AcrossModules); err != nil {
				return err
			}
			if more {
				page.Earlier = e.At
			}
			e.Module = access.Module(module)
			e.Says = storySays[kind]
			if e.Says == "" {
				continue
			}
			if link != "" && scope.Uses(e.Module) {
				e.Link = storyLinks[link] + id
			}
			page.Entries = append(page.Entries, e)
		}
		return rows.Err()
	})
	return page, err
}

// StoryAcrossModules reports whether the story has anything from outside the
// workshop: a vehicle that has only ever been in for jobs has its history
// below already, and needs no second list of the same jobs. Core's own
// entries -- a plate, an owner, an odometer reading -- are on every
// vehicle's page already and do not make a story by themselves.
func StoryAcrossModules(story []StoryEntry) bool {
	for _, e := range story {
		if e.Module != access.Workshop && e.Module != "" {
			return true
		}
	}
	return false
}

// Where a vehicle stands now (#206), one dimension at a time and never as
// one status: a car can be a customer's, in on a job and held for it, all at
// once, and a single word for that would be wrong about two of the three.
// Each dimension is read under the rule of the story's entries above -- the
// owner's day and the workshop's job for everybody who may open the
// vehicle, the stock for a role that may open a stock unit, the fleet and
// its rentals for a role that hands rentals over -- and only what is so is
// said. A dimension with nothing in it, or one the role may not read, has no
// row, so that a row missing tells nobody anything. Money is not here yet.

// Standing is one thing that is so about a vehicle now.
type Standing struct {
	// Which dimension, as a catalogue key: "Owner", "Workshop", ...
	Dimension string
	Module    access.Module
	// What is so, as a catalogue key; with %s it takes Text.
	Says string
	Text string
	// A state to show beside it, as a catalogue key, or "".
	State string
	// Since when, and until when: either may be zero. Open is a hold with
	// no end set, such as a job's.
	Since, Until time.Time
	Open         bool
	// Since is still to come: a rental booked, not begun.
	Ahead bool
	// Where it is read in full, or "" when there is nowhere or the module
	// is switched off.
	Link string
}

// The kinds of standing, what dimension each belongs to and what it says.
var standingSays = map[string][2]string{
	"owned":           {"Owner", "A customer owns it"},
	"job":             {"Workshop", "In on job %s"},
	"stock":           {"Car sales", "In the sales stock"},
	"fleet":           {"Rental", "In the rental fleet as %s"},
	"rented":          {"Rental", "Out on a rental"},
	"booked":          {"Rental", "Booked for a rental next"},
	"held_workshop":   {"Availability", "Held now for a workshop job"},
	"held_rental":     {"Availability", "Held now for a rental"},
	"held_service":    {"Availability", "Held now for a service"},
	"held_test_drive": {"Availability", "Held now for a test drive"},
	"held_delivery":   {"Availability", "Held now for a delivery"},
}

// StandingSentences is every sentence and dimension a standing can say, for
// the catalogue's completeness test.
func StandingSentences() []string {
	out := []string{"Where it stands now", "since %s", "from %s", "until %s", "no end set"}
	for _, s := range standingSays {
		out = append(out, s[0], s[1])
	}
	return out
}

// The standing's sources: order, kind, since, until, text, state, where it
// links, the row linked to. $1 is the vehicle, and one merged into it
// counts as it. $2 is the kinds of hold the role may be told of.
const (
	// A job has the vehicle for as long as the database holds it for the
	// job (0073): until the job is closed, cancelled or declined, which is
	// later than the work being done -- a car invoiced and not yet
	// collected is still in. A correction of an old job never had it.
	jobHoldsVehicle = `w.state NOT IN ('closed', 'cancelled', 'declined') AND w.corrects_work_order_id IS NULL`
	standingCore    = `
		SELECT 1, 'owned', o.owned_from, NULL::timestamptz, '', '', '', ''
		FROM vehicle_ownership o WHERE o.owned_to IS NULL AND o.vehicle_id IN ` + storyVehicles + `
		UNION ALL
		SELECT 2, 'job', w.opened_at, NULL, '#' || w.number, w.state, 'job', w.id::text
		FROM work_orders w WHERE ` + jobHoldsVehicle + ` AND w.vehicle_id IN ` + storyVehicles + `
		UNION ALL
		SELECT 5, 'held_' || k.kind, lower(k.period), CASE WHEN upper_inf(k.period) THEN NULL ELSE upper(k.period) END, '', '', '', ''
		FROM resource_blocks k JOIN resources r ON r.id = k.resource_id
		WHERE r.vehicle_id IN ` + storyVehicles + ` AND k.kind = ANY($2) AND k.period @> clock_timestamp()
		  AND (k.status = 'confirmed' OR (k.status = 'held' AND k.expires_at > clock_timestamp()))`
	standingStock = `
		SELECT 3, 'stock', u.opened_at, NULL, '', u.status, 'stock', u.id::text
		FROM stock_units u WHERE u.closed_at IS NULL AND u.vehicle_id IN ` + storyVehicles
	standingRental = `
		SELECT 4, 'fleet', m.joined_at, NULL, ru.fleet_number, '', 'unit', ru.id::text
		FROM fleet_memberships m JOIN rental_units ru ON ru.id = m.unit_id
		WHERE m.left_at IS NULL AND m.vehicle_id IN ` + storyVehicles + `
		UNION ALL
		SELECT 4, 'rented', NULL, b.ends_at, '', '', 'booking', b.id::text
		FROM rental_bookings b JOIN resource_blocks k ON k.id = b.block_id
		JOIN rental_units ru ON ru.id = b.unit_id JOIN resources r ON r.id = ru.resource_id
		WHERE r.vehicle_id IN ` + storyVehicles + ` AND ` + rentalState + ` = 'checked_out'
		UNION ALL
		(SELECT 4, 'booked', b.starts_at, b.ends_at, '', '', 'booking', b.id::text
		 FROM rental_bookings b JOIN resource_blocks k ON k.id = b.block_id
		 JOIN rental_units ru ON ru.id = b.unit_id JOIN resources r ON r.id = ru.resource_id
		 WHERE r.vehicle_id IN ` + storyVehicles + ` AND b.starts_at > clock_timestamp() AND ` + rentalState + ` = 'confirmed'
		 ORDER BY b.starts_at LIMIT 1)`
)

// VehicleStanding reads where a vehicle stands now, a dimension at a time.
// Every role may ask; what each is told is the story's rule, dimension by
// dimension, and with a module switched off what is so stays and its link
// goes.
func VehicleStanding(ctx context.Context, pool *pgxpool.Pool, scope access.Scope, vehicleID string) ([]Standing, error) {
	if !looksLikeUUID(vehicleID) {
		return nil, ErrNotFound
	}
	sources := []string{standingCore}
	holds := []string{"workshop"}
	if scope.Role.BuysVehicles() || scope.Role.SellsVehicles() {
		sources = append(sources, standingStock)
	}
	if scope.Role.SellsVehicles() {
		holds = append(holds, "test_drive", "delivery")
	}
	if scope.Role.HandsOverRentals() {
		sources = append(sources, standingRental)
		holds = append(holds, "rental", "service")
	}
	var out []Standing
	err := database.InScope(ctx, pool, scope, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, strings.Join(sources, " UNION ALL ")+` ORDER BY 1, 3 NULLS LAST, 2`, vehicleID, holds)
		if err != nil {
			return fmt.Errorf("read where the vehicle stands: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var order int
			var kind, state, link, id string
			var since, until *time.Time
			var s Standing
			if err := rows.Scan(&order, &kind, &since, &until, &s.Text, &state, &link, &id); err != nil {
				return err
			}
			says, ok := standingSays[kind]
			if !ok {
				continue
			}
			s.Dimension, s.Says = says[0], says[1]
			switch kind {
			case "job":
				s.Module, s.State = access.Workshop, State(state).Label()
			case "stock":
				s.Module, s.State = access.Dealer, StockStatus(state).Label()
			case "fleet", "rented", "booked":
				s.Module = access.Rental
			}
			if since != nil {
				s.Since = *since
			}
			if until != nil {
				s.Until = *until
			}
			s.Open = strings.HasPrefix(kind, "held_") && until == nil
			if kind == "booked" {
				s.Ahead, s.Until = true, time.Time{}
			}
			if link != "" && scope.Uses(s.Module) {
				s.Link = storyLinks[link] + id
			}
			out = append(out, s)
		}
		return rows.Err()
	})
	return out, err
}
