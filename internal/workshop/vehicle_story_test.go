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
