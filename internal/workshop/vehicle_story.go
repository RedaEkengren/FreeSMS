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
	if !looksLikeUUID(vehicleID) {
		return nil, ErrNotFound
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
	var out []StoryEntry
	err := database.InScope(ctx, pool, scope, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, strings.Join(sources, " UNION ALL ")+` ORDER BY 2 DESC, 1`, vehicleID)
		if err != nil {
			return fmt.Errorf("read the vehicle's story: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var kind, module, link, id string
			var e StoryEntry
			if err := rows.Scan(&kind, &e.At, &module, &e.Text, &link, &id); err != nil {
				return err
			}
			e.Module = access.Module(module)
			e.Says = storySays[kind]
			if e.Says == "" {
				continue
			}
			if link != "" && scope.Uses(e.Module) {
				e.Link = storyLinks[link] + id
			}
			out = append(out, e)
		}
		return rows.Err()
	})
	return out, err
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
