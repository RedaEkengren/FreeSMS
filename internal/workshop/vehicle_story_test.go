package workshop_test

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/RedaEkengren/FreeSMS/internal/access"
	"github.com/RedaEkengren/FreeSMS/internal/workshop"
)

func storyOf(t *testing.T, pool *pgxpool.Pool, s access.Scope, vehicle string) (says []string, links []string) {
	t.Helper()
	story, err := workshop.VehicleStory(context.Background(), pool, s, vehicle)
	if err != nil {
		t.Fatalf("%s: %v", s.Role, err)
	}
	for _, e := range story {
		says = append(says, e.Says)
		links = append(links, e.Link)
	}
	return says, links
}

// One vehicle's story across the modules (#206): a car bought into stock
// and put up for sale, with a workshop job on it, read as each role. The
// dealer's entries are for a role that may open a stock unit; a technician
// is told of the job and nothing else, and nothing says there was more.
// An entry carries a moment, what happened and a link -- no person and no
// price -- and with Dealer switched off the entries stay and their links go.
func TestAVehiclesStoryIsEachModulesOwnAndARoleSeesOnlyWhatItMayOpen(t *testing.T) {
	pool := setup(t)
	ctx := context.Background()
	p := boughtCar(t, pool)
	moveStock(t, pool, p.StockUnitID, workshop.StockForSale)
	if _, err := pool.Exec(ctx, `INSERT INTO work_orders (shop_id, number, vehicle_id, customer_id, complaint)
		VALUES ($1, 41, $2, '44444444-4444-4444-4444-444444444444', 'Rekond inför försäljning')`, shopID, p.VehicleID); err != nil {
		t.Fatal(err)
	}

	says, links := storyOf(t, pool, everything(owner()), p.VehicleID)
	joined := strings.Join(says, " | ")
	for _, want := range []string{"Bought into stock", "Put up for sale", "Workshop job %s"} {
		if !strings.Contains(joined, want) {
			t.Errorf("the owner's story lacks %q: %s", want, joined)
		}
	}
	for i, l := range links {
		if l == "" {
			t.Errorf("the owner's %q has no link", says[i])
		}
	}
	if !workshop.StoryAcrossModules(mustStory(t, pool, everything(owner()), p.VehicleID)) {
		t.Error("a car in stock is not a story across modules")
	}

	// A salesperson and a buyer are told of the stock; a technician and the
	// rental desk only of the job.
	for _, s := range []access.Scope{sales(), buyerScope()} {
		if says, _ := storyOf(t, pool, s, p.VehicleID); !strings.Contains(strings.Join(says, "|"), "Bought into stock") {
			t.Errorf("%s is not told the car was bought: %v", s.Role, says)
		}
	}
	for _, s := range []access.Scope{everything(technician()), rentalDesk()} {
		says, _ := storyOf(t, pool, s, p.VehicleID)
		if len(says) != 1 || says[0] != "Workshop job %s" {
			t.Errorf("%s is told %v, want the job alone", s.Role, says)
		}
		if workshop.StoryAcrossModules(mustStory(t, pool, s, p.VehicleID)) {
			t.Errorf("%s sees a story across modules", s.Role)
		}
	}

	// Dealer switched off: what happened stays, where it led is not there.
	off := owner()
	off.Modules = []access.Module{access.Workshop}
	story := mustStory(t, pool, off, p.VehicleID)
	if len(story) != 3 {
		t.Fatalf("with Dealer off the story is %+v", story)
	}
	for _, e := range story {
		if (e.Module == access.Dealer) != (e.Link == "") {
			t.Errorf("with Dealer off, %q links to %q", e.Says, e.Link)
		}
	}
}

func mustStory(t *testing.T, pool *pgxpool.Pool, s access.Scope, vehicle string) []workshop.StoryEntry {
	t.Helper()
	story, err := workshop.VehicleStory(context.Background(), pool, s, vehicle)
	if err != nil {
		t.Fatal(err)
	}
	return story
}

// A van in the rental fleet, rented out: the rental desk is told it joined
// the fleet and went out, with links to the unit and the booking; a
// salesperson and a technician are told nothing of it.
func TestARentalsPartOfTheStoryIsForWhoeverHandsRentalsOver(t *testing.T) {
	pool := setup(t)
	ctx := context.Background()
	v, booking, _ := checkedOut(t, pool)
	var vehicle string
	if err := pool.QueryRow(ctx, `SELECT r.vehicle_id::text FROM rental_units u JOIN resources r ON r.id = u.resource_id WHERE u.id = $1`, v.unit).Scan(&vehicle); err != nil {
		t.Fatal(err)
	}
	story := mustStory(t, pool, rentalDesk(), vehicle)
	var out, joined bool
	for _, e := range story {
		switch e.Says {
		case "Rented out":
			out = e.Link == "/rental/bookings/"+booking
		case "Put in the rental fleet as %s":
			joined = e.Link == "/rental/units/"+v.unit && e.Text != ""
		}
	}
	if !out || !joined {
		t.Errorf("the rental desk's story: %+v", story)
	}
	for _, s := range []access.Scope{sales(), everything(technician())} {
		for _, e := range mustStory(t, pool, s, vehicle) {
			if e.Module == access.Rental {
				t.Errorf("%s is told %q", s.Role, e.Says)
			}
		}
	}
}

// The plates a vehicle has carried, the days it changed hands and what its
// odometer was read at are part of its story (#206), for every role that
// may open the vehicle: Core's own rows, with no link and no owner's name.
// A reading lower than the one before says so. By themselves they do not
// make a story across modules.
func TestAVehiclesStoryHasItsPlatesItsOwnersDaysAndItsOdometer(t *testing.T) {
	pool := setup(t)
	ctx := context.Background()
	var vehicle string
	if err := pool.QueryRow(ctx, `INSERT INTO vehicles (shop_id, make, model, vin)
		VALUES ($1, 'Volvo', 'V70', 'YV1' || upper(substr(md5(random()::text), 1, 14))) RETURNING id`, shopID).Scan(&vehicle); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO vehicle_registrations (shop_id, vehicle_id, registration, normalised, valid_from, valid_to)
		 VALUES ($1, $2, 'OLD 111', 'OLD111', now() - interval '400 days', now() - interval '200 days')`,
		`INSERT INTO vehicle_registrations (shop_id, vehicle_id, registration, normalised, valid_from)
		 VALUES ($1, $2, 'NEW 222', 'NEW222', now() - interval '200 days')`,
		`INSERT INTO vehicle_ownership (shop_id, vehicle_id, customer_id, owned_from)
		 VALUES ($1, $2, '44444444-4444-4444-4444-444444444444', now() - interval '300 days')`,
		`INSERT INTO odometer_readings (shop_id, vehicle_id, km, read_at, source) VALUES ($1, $2, 123456, now() - interval '100 days', 'manual')`,
		`INSERT INTO odometer_readings (shop_id, vehicle_id, km, read_at, source, decreasing) VALUES ($1, $2, 98000, now() - interval '50 days', 'manual', true)`,
	} {
		if _, err := pool.Exec(ctx, q, shopID, vehicle); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{
		"Odometer read: %s km, lower than the reading before|98 000",
		"Odometer read: %s km|123 456",
		"Registered as %s|NEW 222",
		"A new owner|",
		"Registered as %s|OLD 111",
	}
	for _, s := range []access.Scope{everything(owner()), everything(technician()), sales(), rentalDesk()} {
		story := mustStory(t, pool, s, vehicle)
		var got []string
		for _, e := range story {
			got = append(got, e.Says+"|"+e.Text)
			if e.Link != "" || e.Module != "" {
				t.Errorf("%s: Core's %q has link %q and module %q", s.Role, e.Says, e.Link, e.Module)
			}
		}
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("%s is told\n%s\nwant\n%s", s.Role, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
		if workshop.StoryAcrossModules(story) {
			t.Errorf("%s: plates, owners and readings alone are a story across modules", s.Role)
		}
	}
}

func standingOf(t *testing.T, pool *pgxpool.Pool, s access.Scope, vehicle string) []workshop.Standing {
	t.Helper()
	got, err := workshop.VehicleStanding(context.Background(), pool, s, vehicle)
	if err != nil {
		t.Fatalf("%s: %v", s.Role, err)
	}
	return got
}

func says(standing []workshop.Standing) string {
	var out []string
	for _, s := range standing {
		out = append(out, s.Dimension+": "+s.Says)
	}
	return strings.Join(out, " | ")
}

// Where a vehicle stands now is said a dimension at a time (#206): a car in
// stock with an open job on it is both, and held for the job besides. The
// stock is for a role that may open a stock unit; a technician and the
// rental desk are told of the job and the hold for it, and nothing says
// there was more. With Dealer switched off the stock row stays and its link
// goes. A finished job is no longer where the car stands.
func TestWhereAVehicleStandsIsSaidADimensionAtATimeToWhoeverMayReadEach(t *testing.T) {
	pool := setup(t)
	ctx := context.Background()
	p := boughtCar(t, pool)
	moveStock(t, pool, p.StockUnitID, workshop.StockForSale)
	var job string
	if err := pool.QueryRow(ctx, `INSERT INTO work_orders (shop_id, number, vehicle_id, customer_id, complaint, state)
		VALUES ($1, 42, $2, '44444444-4444-4444-4444-444444444444', 'Rekond', 'in_progress') RETURNING id`, shopID, p.VehicleID).Scan(&job); err != nil {
		t.Fatal(err)
	}
	// The job holds the car from when it was opened, with no end: the
	// database made that hold when the job was (0073).

	all := standingOf(t, pool, everything(owner()), p.VehicleID)
	want := "Workshop: In on job %s | Car sales: In the sales stock | Availability: Held now for a workshop job"
	if says(all) != want {
		t.Fatalf("the owner is told\n%s\nwant\n%s", says(all), want)
	}
	for _, s := range all {
		switch s.Dimension {
		case "Workshop":
			if s.Text != "#42" || s.State != workshop.State("in_progress").Label() || s.Link != "/jobs/"+job || s.Since.IsZero() {
				t.Errorf("the job's row: %+v", s)
			}
		case "Car sales":
			if s.State != workshop.StockForSale.Label() || s.Link != "/cars/stock/"+p.StockUnitID {
				t.Errorf("the stock's row: %+v", s)
			}
		case "Availability":
			if !s.Open || !s.Until.IsZero() || s.Link != "" {
				t.Errorf("the hold's row: %+v", s)
			}
		}
	}
	for _, s := range []access.Scope{sales(), buyerScope()} {
		if got := says(standingOf(t, pool, s, p.VehicleID)); !strings.Contains(got, "In the sales stock") {
			t.Errorf("%s is not told the car is in stock: %s", s.Role, got)
		}
	}
	for _, s := range []access.Scope{everything(technician()), rentalDesk()} {
		got := says(standingOf(t, pool, s, p.VehicleID))
		if got != "Workshop: In on job %s | Availability: Held now for a workshop job" {
			t.Errorf("%s is told %q", s.Role, got)
		}
	}

	off := owner()
	off.Modules = []access.Module{access.Workshop}
	for _, s := range standingOf(t, pool, off, p.VehicleID) {
		if (s.Module == access.Dealer) != (s.Link == "" && s.Dimension != "Availability") {
			t.Errorf("with Dealer off, %q links to %q", s.Says, s.Link)
		}
	}

	// Invoiced and not yet collected, the car is still in and still held.
	if _, err := pool.Exec(ctx, `UPDATE work_orders SET state = 'invoiced' WHERE id = $1`, job); err != nil {
		t.Fatal(err)
	}
	if got := says(standingOf(t, pool, everything(technician()), p.VehicleID)); got != "Workshop: In on job %s | Availability: Held now for a workshop job" {
		t.Errorf("with the job invoiced a technician is told %q", got)
	}
	// Closed, which releases its hold: neither is where it stands.
	if _, err := pool.Exec(ctx, `UPDATE work_orders SET state = 'closed' WHERE id = $1`, job); err != nil {
		t.Fatal(err)
	}
	if got := says(standingOf(t, pool, everything(owner()), p.VehicleID)); got != "Car sales: In the sales stock" {
		t.Errorf("after the job the owner is told %q", got)
	}
	if got := standingOf(t, pool, everything(technician()), p.VehicleID); len(got) != 0 {
		t.Errorf("after the job a technician is told %+v", got)
	}
}

// A van out on a rental: the rental desk is told it is in the fleet, out,
// when it is due back and that it is held for the rental. A salesperson and
// a technician are told none of it -- not the fleet, not the rental, and not
// that anything holds the van.
func TestARentedVansStandingIsForWhoeverHandsRentalsOver(t *testing.T) {
	pool := setup(t)
	ctx := context.Background()
	v, booking, _ := checkedOut(t, pool)
	var vehicle string
	if err := pool.QueryRow(ctx, `SELECT r.vehicle_id::text FROM rental_units u JOIN resources r ON r.id = u.resource_id WHERE u.id = $1`, v.unit).Scan(&vehicle); err != nil {
		t.Fatal(err)
	}
	// The fixture's van has an owner on record like any seeded vehicle;
	// that row is Core's and every role's, and is not what is asked here.
	rental := func(s access.Scope) []workshop.Standing {
		var out []workshop.Standing
		for _, row := range standingOf(t, pool, s, vehicle) {
			if row.Dimension != "Owner" {
				out = append(out, row)
			}
		}
		return out
	}
	got := rental(rentalDesk())
	if want := "Rental: In the rental fleet as %s | Rental: Out on a rental | Availability: Held now for a rental"; says(got) != want {
		t.Fatalf("the rental desk is told\n%s\nwant\n%s", says(got), want)
	}
	for _, s := range got {
		switch s.Says {
		case "In the rental fleet as %s":
			if s.Text == "" || s.Link != "/rental/units/"+v.unit {
				t.Errorf("the fleet's row: %+v", s)
			}
		case "Out on a rental":
			if s.Until.IsZero() || s.Link != "/rental/bookings/"+booking {
				t.Errorf("the rental's row: %+v", s)
			}
		case "Held now for a rental":
			if s.Until.IsZero() || s.Open {
				t.Errorf("the hold's row: %+v", s)
			}
		}
	}
	for _, s := range []access.Scope{sales(), everything(technician())} {
		if got := rental(s); len(got) != 0 {
			t.Errorf("%s is told %s", s.Role, says(got))
		}
	}
}

// A customer's car with nothing open on it stands in one dimension: it has
// an owner, and since when. Never who: the name is the vehicle's own field,
// for a role that may see it.
func TestACustomersCarStandsWithItsOwnerAndTheRowNamesNobody(t *testing.T) {
	pool := setup(t)
	ctx := context.Background()
	var vehicle string
	if err := pool.QueryRow(ctx, `INSERT INTO vehicles (shop_id, make, model) VALUES ($1, 'Saab', '9-5') RETURNING id`, shopID).Scan(&vehicle); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO vehicle_ownership (shop_id, vehicle_id, customer_id, owned_from)
		VALUES ($1, $2, '44444444-4444-4444-4444-444444444444', now() - interval '30 days')`, shopID, vehicle); err != nil {
		t.Fatal(err)
	}
	for _, s := range []access.Scope{everything(owner()), everything(technician()), sales(), rentalDesk()} {
		got := standingOf(t, pool, s, vehicle)
		if len(got) != 1 || got[0].Says != "A customer owns it" || got[0].Since.IsZero() || got[0].Text != "" || got[0].Link != "" {
			t.Errorf("%s is told %+v", s.Role, got)
		}
	}
}
