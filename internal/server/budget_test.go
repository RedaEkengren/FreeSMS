package server

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/RedaEkengren/FreeSMS/internal/access"
	"github.com/RedaEkengren/FreeSMS/internal/testsupport"
	"github.com/RedaEkengren/FreeSMS/internal/workshop"
)

// "Slow" is the commonest complaint about every system FreeSMS is meant to
// replace, and speed does not go in one commit: it goes a query at a time,
// usually as a page built from a loop over rows, and nobody notices until a
// shop with four years of history opens it. This counts what each page asks
// of the database -- round trips, not milliseconds, which on a CI runner are
// noise -- and holds it to two things: the count must not grow with the
// shop's history, and it must stay within the page's budget below.
//
// A budget raised whenever it fails is a comment. Raising one is a decision,
// made in the commit that does it, with the reason in the message.
var queryBudgets = map[string]int{
	// The technician's screens, on the worst connection: these matter most.
	// 11 to 19 (#157): the home page's cards and the top of the one queue,
	// each read under the reader's scope, above the job list. 19 to 18: the
	// workshop's job counts in one statement.
	// +1 on every list of what waits (#238): the mentions of the reader, one
	// statement, the same for any role.
	"tech GET /": 19,
	// 23 to 24: the work list is one more read (two once a job has steps,
	// which the budget's jobs do not). 24 to 25: whether the job is a return
	// visit or has been come back to (#119), one read. 25 to 26: the cars lent
	// for the job (#209), one read, which is all a technician is given of them.
	"tech GET /jobs/{id}":                26,
	"tech GET /time":                     11,
	"tech GET /inspections/{inspection}": 12,
	"tech GET /mine":                     13,
	"tech GET /mine/count":               14,
	// The job page reads in one transaction (database.Reading). It was 57
	// and 100 when every read began and ended its own.
	//
	// The counter.
	// 21: the open jobs that need a decision about who or when (#113),
	// one read in its own scope.
	// The home page (#157), every module on: the board, with the cards and
	// the top of the one queue above it, read in a transaction of their own.
	// The owner's queue is the counter's, the parts desk's and Core's --
	// payment flows, documents, the outbox -- and two money cards besides.
	// 35 to 20 and 43 to 28: the board, what is owed and the backlog read
	// once, in the page's transaction, for the queue and the board alike.
	// 20 to 17 and 28 to 24: the workshop's job counts in one statement.
	// 24 to 26: Rental's cards, counted in one statement beside the
	// workshop's, and the rental desk's part of the queue in one more
	// (#192). 26 to 27: car sales' part of the queue -- leads due, new
	// and whose car has gone -- in one statement (#172). 27 to 28: the
	// fleet's paperwork (#202) -- reports, insurances, the permit ending
	// and what every booking ahead lacks, in one statement
	// (seedRentalsAhead books five, so a loop over them would show).
	// 28 to 29: rental damage cases nobody has assessed (#197), one
	// statement, a provider of its own so a failure there does not take
	// the day's handovers with it.
	// 29 to 32 (#157, #158): the dealer's cards, the sold cars to deliver,
	// the reservations running out and the cars to make ready counted in
	// one statement, and the stock at purchase price in one; and payments
	// with no line on the bank's statement, one more in the money
	// provider's transaction (#152).
	// 17 to 18, 35 to 36 and 16 to 17 (#230, #232): the tyre hotel's two counts on the
	// queue -- customers written to who have not booked, sets nobody came for -- are
	// one statement, the same however much history there is.
	"desk GET /": 19,
	// The one search (#159): every provider of a module the shop runs
	// asks once, as the role it is asked as; 16 with all three modules on,
	// the same with years of history. 16 to 21: parties found by name for
	// the roles that deal with them, a provider of its own (one
	// transaction, five statements).
	"desk GET /search?q=customer":  21,
	"owner GET /search?q=customer": 21,
	// 32 to 33: the rental invoiced this month, one statement for the
	// owner's card (#157); the other rental cards are counted together.
	// 33 to 34: the cars in stock past the shop's oldest ageing line (#168),
	// one statement in the dealer's own read -- not a provider of its own,
	// which would have cost two more. 34 to 35: the cars' average days in
	// stock (#157), one statement for the owner's card.
	// 36 to 37 (#205): the fleet services that fall due, one statement in a shop with
	// no plan and four -- plans, readings, blocks set aside -- with any, however many
	// units.
	// 37 to 38 (#171): the dealer plates not back and the licence that ends, one
	// statement for whoever sells cars.
	// 39 to 40 (#157): what the cars sold this month earned, one statement
	// for the owner's card -- the results page's own query, bounded by the
	// shop's month, not a second way of working a margin out.
	// 40 to 41 (#157): the rental units standing still now, for the workshop
	// or a service, one statement for the owner's card. It counts units and
	// not bookings, so it cannot be a column of the rental cards' one count.
	"owner GET /":     41,
	"desk GET /board": 21,
	// 35: the quote the customer was shown and what they answered to it
	// (two statements), which the counter reads on every live refresh.
	// 39: the work list, as for the technician. 40: whether the job is a
	// return visit or has been come back to (#119), as for the technician.
	// 41: the shop's payment flows, for a job paid as it is invoiced (#156).
	// 42: the cars lent for the job (#209).
	"desk GET /jobs/{id}": 42,
	// 17: the documents the customer is not known to have, one read in its own
	// scope, and the worklist reads the shop's zone to date what is late.
	"desk GET /receivables": 17,
	"desk GET /parts":       11,
	"desk GET /stock":       26,
	"desk GET /calendar":    39, // #113: open jobs drawn from their plans, one read in its own scope; #128 (34 to 39): what is away at a supplier, which the page reads in its own scope and the header count reads again for the queue
	// 15: the bookings whose message did not reach the customer, one read in its
	// own scope, for the counter and the owner. 16: work due back from a
	// supplier and supplier invoices nobody handed on (#128), one read in its
	// own scope; its events are read together, not one job at a time.
	"desk GET /mine":       18,
	"desk GET /mine/count": 19,
	// #113: who is on the job and its plan (two statements, plus the clashes
	// of the plan once there is one) on every job page, and the technicians
	// to choose from on the desk's. "For me" and the header count read the
	// open jobs nobody is on, one more.
	// The desk's job page lists what was sent to the customer (#101): one.
	// The calendar reads the rota for its lanes (#100): six more, once,
	// whatever the history. "For me" asks whether the schedule changed: one.
	//
	// An htmx swap is the fast path: one block must not cost a page.
	"desk GET /jobs/{id}/parts (htmx)": 13,
}

// queryCounter counts every query any connection sends while it is on.
type queryCounter struct {
	on    atomic.Bool
	count atomic.Int64
}

func (c *queryCounter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	if c.on.Load() {
		c.count.Add(1)
	}
	return ctx
}

func (c *queryCounter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func TestPagesStayWithinTheirQueryBudgetWhateverTheHistory(t *testing.T) {
	counter := &queryCounter{}
	ts, pool := testServerOn(t, testsupport.FreshPoolWith(t, counter))
	// Every module on (#157): the home page asks each module's cards and
	// queue, and stays within its budget with all three.
	seedShop(t, pool, shopA, []string{`INSERT INTO shop_module_changes (shop_id, module, enabled) VALUES
		('` + shopA + `','workshop',true), ('` + shopA + `','dealer',true), ('` + shopA + `','rental',true)`})
	tech := signIn(t, ts, techEmail)
	desk := signIn(t, ts, advisorEmail)
	owner := signIn(t, ts, ownerEmail)

	measure := func() map[string]int {
		t.Helper()
		out := map[string]int{}
		for key := range queryBudgets {
			who, rest, _ := strings.Cut(key, " ")
			method, path, _ := strings.Cut(rest, " ")
			htmx := strings.HasSuffix(path, " (htmx)")
			path = strings.TrimSuffix(path, " (htmx)")
			client := map[string]*http.Client{"tech": tech, "desk": desk, "owner": owner}[who]
			path = strings.ReplaceAll(strings.ReplaceAll(path, "{id}", jobA), "{inspection}", budgetInspection)
			req, _ := http.NewRequest(method, ts.URL+path, nil)
			if htmx {
				req.Header.Set("HX-Request", "true")
			}
			counter.count.Store(0)
			counter.on.Store(true)
			resp, err := client.Do(req)
			counter.on.Store(false)
			if err != nil {
				t.Fatalf("%s: %v", key, err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("%s answered %d", key, resp.StatusCode)
			}
			out[key] = int(counter.count.Load())
		}
		return out
	}

	seedInspection(t, pool)
	small := measure()
	seedHistory(t, pool)
	large := measure()

	keys := make([]string, 0, len(queryBudgets))
	for k := range queryBudgets {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		t.Logf("%-38s %3d queries with a small shop, %3d with years of history (budget %d)", k, small[k], large[k], queryBudgets[k])
		if large[k] != small[k] {
			t.Errorf("%s: %d queries with a small shop and %d with history -- it grows with the data, which is a loop over rows",
				k, small[k], large[k])
		}
		if large[k] > queryBudgets[k] {
			t.Errorf("%s: %d queries, over its budget of %d", k, large[k], queryBudgets[k])
		}
	}
}

const budgetInspection = "eeeeeeee-0000-0000-0000-000000000001"

// seedInspection gives shop A's job one inspection with one item, so the
// inspection page has something to show before history piles onto it.
func seedInspection(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	seedShop(t, pool, shopA, []string{
		`INSERT INTO inspections (id, shop_id, work_order_id, template_name, performed_by)
		 VALUES ('` + budgetInspection + `', '` + shopA + `', '` + jobA + `', 'Vårservice', 'aaaaaaaa-0000-0000-0000-000000000002')`,
		`INSERT INTO inspection_items (shop_id, inspection_id, position, label, status)
		 VALUES ('` + shopA + `', '` + budgetInspection + `', 1, 'Punkt 1', 'pass')`,
	})
}

// seedHistory gives shop A years of work: three hundred jobs with lines,
// clocked time, findings, part requests and where the car was, and shop A's
// own job a long history of its own. Enough that a query looping over rows
// shows up as a different count.
func seedHistory(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	const tech = "aaaaaaaa-0000-0000-0000-000000000002"
	seedShop(t, pool, shopA, []string{
		// Three hundred cars and their jobs, open in the three states a
		// board shows.
		`INSERT INTO vehicles (id, shop_id, make, model)
		 SELECT ('cccccccc-0000-0000-0000-' || lpad(g::text, 12, '0'))::uuid, '` + shopA + `', 'Volvo', 'V' || g
		 FROM generate_series(1, 300) g`,
		`INSERT INTO work_orders (id, shop_id, number, vehicle_id, customer_id, complaint, state)
		 SELECT ('dddddddd-0000-0000-0000-' || lpad(g::text, 12, '0'))::uuid, '` + shopA + `', 100 + g,
		        ('cccccccc-0000-0000-0000-' || lpad(g::text, 12, '0'))::uuid,
		        'aaaaaaaa-0000-0000-0000-000000000004', 'Service',
		        (ARRAY['in_progress', 'awaiting_parts', 'approved'])[1 + g % 3]
		 FROM generate_series(1, 300) g`,
		// Five lines each, and shop A's own job forty.
		`INSERT INTO work_order_lines (shop_id, work_order_id, position, kind, description, quantity, unit_price_minor, vat_rate_bp)
		 SELECT '` + shopA + `', w.id, n, 'labour', 'Arbete ' || n, 1, 89500, 2500
		 FROM work_orders w CROSS JOIN generate_series(1, 5) n WHERE w.number > 100`,
		`INSERT INTO work_order_lines (shop_id, work_order_id, position, kind, description, quantity, unit_price_minor, vat_rate_bp)
		 SELECT '` + shopA + `', '` + jobA + `', 100 + n, 'labour', 'Arbete ' || n, 1, 89500, 2500
		 FROM generate_series(1, 40) n`,
		// Clocked time, two entries a job and twenty on shop A's.
		`INSERT INTO time_entries (shop_id, work_order_id, user_id, started_at, ended_at)
		 SELECT '` + shopA + `', w.id, '` + tech + `', now() - interval '3 hours' * n, now() - interval '3 hours' * n + interval '1 hour'
		 FROM work_orders w CROSS JOIN generate_series(1, 2) n`,
		`INSERT INTO time_entries (shop_id, work_order_id, user_id, started_at, ended_at)
		 SELECT '` + shopA + `', '` + jobA + `', '` + tech + `', now() - interval '1 day' * n, now() - interval '1 day' * n + interval '2 hours'
		 FROM generate_series(1, 20) n`,
		// Findings, part requests with deliveries, and where the car was.
		`INSERT INTO findings (shop_id, work_order_id, note, reported_by)
		 SELECT '` + shopA + `', w.id, 'Något mer ' || n, '` + tech + `'
		 FROM work_orders w CROSS JOIN generate_series(1, 3) n`,
		`INSERT INTO part_requests (shop_id, work_order_id, description, requested_by, quantity)
		 SELECT '` + shopA + `', w.id, 'Del ' || n, '` + tech + `', 4
		 FROM work_orders w CROSS JOIN generate_series(1, 3) n`,
		`INSERT INTO part_request_receipts (shop_id, request_id, quantity, source, received_by)
		 SELECT '` + shopA + `', pr.id, 1, 'delivery', '` + tech + `' FROM part_requests pr`,
		`INSERT INTO vehicle_presence (shop_id, work_order_id, event)
		 SELECT '` + shopA + `', w.id, e
		 FROM work_orders w CROSS JOIN unnest(ARRAY['left', 'collected', 'returned']) e`,
		// Inspections with photographs: thirty items on the measured one,
		// and four more on the job with ten each.
		`INSERT INTO inspection_items (shop_id, inspection_id, position, label, status, note)
		 SELECT '` + shopA + `', '` + budgetInspection + `', 1 + n, 'Punkt ' || n, 'fail', 'Slitet'
		 FROM generate_series(1, 30) n`,
		`INSERT INTO inspections (shop_id, work_order_id, template_name, performed_by, completed_at)
		 SELECT '` + shopA + `', '` + jobA + `', 'Kontroll ' || n, '` + tech + `', now()
		 FROM generate_series(1, 4) n`,
		`INSERT INTO inspection_items (shop_id, inspection_id, position, label, status)
		 SELECT '` + shopA + `', i.id, n, 'Punkt ' || n, 'attention'
		 FROM inspections i CROSS JOIN generate_series(1, 10) n
		 WHERE i.work_order_id = '` + jobA + `' AND i.id <> '` + budgetInspection + `'`,
		`INSERT INTO attachments (shop_id, work_order_id, inspection_item_id, storage_key, content_type, byte_size, uploaded_by)
		 SELECT '` + shopA + `', '` + jobA + `', it.id, 'budget-' || it.id, 'image/jpeg', 100, '` + tech + `'
		 FROM inspection_items it JOIN inspections i ON i.id = it.inspection_id
		 WHERE i.work_order_id = '` + jobA + `'`,
		// A catalogue with a history: fifty parts, each received and used.
		`INSERT INTO parts (shop_id, number, name, unit, price_minor)
		 SELECT '` + shopA + `', 'P-' || n, 'Del ' || n, 'each', 10000 FROM generate_series(1, 50) n`,
		`INSERT INTO stock_movements (shop_id, part_id, kind, quantity)
		 SELECT '` + shopA + `', p.id, k, q
		 FROM parts p CROSS JOIN (VALUES ('received', 10), ('consumed', -2), ('counted', 1)) AS m(k, q)`,
		// This week on the planner: sixty bookings, the technician away on
		// the Monday and the shop shut on the Friday.
		`INSERT INTO bookings (shop_id, starts_at, ends_at, technician_id, registration, what, created_by)
		 SELECT '` + shopA + `', date_trunc('week', now()) + interval '1 day' * (n % 5) + interval '8 hours' + interval '30 minutes' * (n % 12),
		        date_trunc('week', now()) + interval '1 day' * (n % 5) + interval '9 hours' + interval '30 minutes' * (n % 12),
		        CASE WHEN n % 2 = 0 THEN '` + tech + `'::uuid END, 'ABC ' || (100 + n), 'Service', '` + tech + `'
		 FROM generate_series(1, 60) n`,
		`INSERT INTO staff_absences (shop_id, user_id, day, reason, created_by)
		 VALUES ('` + shopA + `', '` + tech + `', date_trunc('week', now())::date, 'sick', '` + tech + `')`,
		`INSERT INTO shop_closures (shop_id, day, reason, created_by)
		 VALUES ('` + shopA + `', date_trunc('week', now())::date + 4, 'Inventering', '` + tech + `')`,
		// Fifty messages to the customer on shop A's job, each sent and
		// delivered.
		`INSERT INTO outbound_messages (shop_id, work_order_id, about, channel, recipient, body, not_before, created_by)
		 SELECT '` + shopA + `', '` + jobA + `', 'ready', 'sms', '+46701234567', 'Klar ' || n, now(), '` + tech + `'
		 FROM generate_series(1, 50) n`,
		`INSERT INTO message_events (shop_id, message_id, event)
		 SELECT '` + shopA + `', m.id, e FROM outbound_messages m CROSS JOIN unnest(ARRAY['queued', 'sent', 'delivered']) e`,
		// Two years of rotas, a new one every month, and a change most days.
		`INSERT INTO rotas (shop_id, user_id, valid_from, weeks, created_by)
		 SELECT '` + shopA + `', '` + tech + `', current_date - interval '1 month' * n, 2, '` + tech + `'
		 FROM generate_series(0, 24) n`,
		`INSERT INTO rota_hours (shop_id, rota_id, week, weekday, starts, ends)
		 SELECT '` + shopA + `', r.id, w, d, '07:00', '16:00'
		 FROM rotas r CROSS JOIN generate_series(0, 1) w CROSS JOIN generate_series(1, 5) d`,
		`INSERT INTO shift_changes (shop_id, user_id, day, starts, ends, created_by)
		 SELECT '` + shopA + `', '` + tech + `', current_date - n, '10:00', '18:00', '` + tech + `'
		 FROM generate_series(-14, 700) n`,
	})
	seedRentalsAhead(t, pool)
}

// seedRentalsAhead books a van five times in the next weeks, each lacking
// what a handover needs, so the rental desk's queue has bookings ahead to
// ask about (#202) -- in one statement, whatever their number.
func seedRentalsAhead(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	owner := access.Scope{ShopID: shopA, UserID: "aaaaaaaa-0000-0000-0000-000000000011", Role: access.Of(access.RoleOwner), Modules: access.Modules}
	profiles, err := workshop.RentalProfiles(ctx, pool, owner)
	if err != nil {
		t.Fatal(err)
	}
	unit, err := workshop.AddRentalUnit(ctx, pool, owner, workshop.NewRentalUnit{Registration: "RNT 001", FleetNumber: "R1", Category: "Bil", ProfileID: profiles[0].ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := workshop.StartFleetMembership(ctx, pool, owner, unit, time.Now().AddDate(-1, 0, 0), "bought", ""); err != nil {
		t.Fatal(err)
	}
	plan, err := workshop.CreateRatePlan(ctx, pool, owner, workshop.NewRatePlan{Name: "Bil", Category: "Bil", VATRateBp: 2500, SeasonRule: "at_start"})
	if err != nil {
		t.Fatal(err)
	}
	price := int64(40000)
	if _, err := workshop.AddRateSeason(ctx, pool, owner, plan, workshop.RateSeason{ValidFrom: time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC), Day: &price}); err != nil {
		t.Fatal(err)
	}
	renter, err := workshop.CreateParty(ctx, pool, owner, workshop.NewParty{Kind: "private", Name: "Rita", Role: workshop.PartyRenter})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		from := time.Now().AddDate(0, 0, 2+3*i)
		if _, err := workshop.BookRental(ctx, pool, owner, workshop.NewRentalBooking{UnitID: unit, RenterID: renter, From: from, To: from.Add(24 * time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
}
