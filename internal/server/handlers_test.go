package server

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RedaEkengren/FreeSMS/internal/auth"
	"github.com/RedaEkengren/FreeSMS/internal/config"
	"github.com/RedaEkengren/FreeSMS/internal/database"
	"github.com/RedaEkengren/FreeSMS/internal/testsupport"
	"github.com/RedaEkengren/FreeSMS/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	shopA = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
	shopB = "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"
	jobB  = "bbbbbbbb-0000-0000-0000-00000000000f"

	// One row of each kind belonging to shop B, so the route sweep has a real
	// identifier to ask for on every pattern.
	personB     = "bbbbbbbb-0000-0000-0000-000000000001"
	customerB   = "bbbbbbbb-0000-0000-0000-000000000002"
	vehicleB    = "bbbbbbbb-0000-0000-0000-000000000003"
	inspectionB = "bbbbbbbb-0000-0000-0000-000000000004"
	invoiceB    = "bbbbbbbb-0000-0000-0000-000000000005"
	partB       = "bbbbbbbb-0000-0000-0000-000000000006"
	itemB       = "bbbbbbbb-0000-0000-0000-000000000007"
	photoB      = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	checklistB  = "bbbbbbbb-0000-0000-0000-000000000008"
	paymentB    = "bbbbbbbb-0000-0000-0000-000000000009"
	exportB     = "bbbbbbbb-0000-0000-0000-00000000000a"
	bookingB    = "bbbbbbbb-0000-0000-0000-00000000000c"
	enquiryB    = "bbbbbbbb-0000-0000-0000-00000000000d"
	taskB       = "bbbbbbbb-0000-0000-0000-00000000000e"
	noteB       = "bbbbbbbb-0000-0000-0000-00000000000f"
	recB        = "bbbbbbbb-0000-0000-0000-000000000014"
	orderB      = "bbbbbbbb-0000-0000-0000-000000000010"
	lineB       = "bbbbbbbb-0000-0000-0000-000000000011"
	receiptB    = "bbbbbbbb-0000-0000-0000-000000000012"
	returnB     = "bbbbbbbb-0000-0000-0000-000000000013"
	batchB      = "bbbbbbbb-0000-0000-0000-000000000015"
	contractB   = "bbbbbbbb-0000-0000-0000-000000000016"
	tyreSetB    = "bbbbbbbb-0000-0000-0000-000000000017"
	tyreB       = "bbbbbbbb-0000-0000-0000-000000000018"
	placeB      = "bbbbbbbb-0000-0000-0000-000000000019"
	extraB      = "bbbbbbbb-0000-0000-0000-00000000001a"
	campaignB   = "bbbbbbbb-0000-0000-0000-00000000001b"

	// A string that appears nowhere in shop A. If it reaches a response body,
	// something leaked, whatever the status code said.
	secretB = "Birgitta Hemlig"

	techEmail    = "tech@shop-a.test"
	advisorEmail = "advisor@shop-a.test"
	ownerEmail   = "owner@shop-a.test"
	techPass     = "a reasonable workshop password"
)

// Customer details that must never reach a technician's screen.
const (
	customerName    = "Margareta Wikstrom"
	customerAddress = "Kungsgatan 44"
	customerPhone   = "+46701234567"

	// html/template escapes the leading plus to &#43;, so a search for
	// customerPhone in a rendered page finds nothing whether or not the number
	// is there. The digits are what a leak test has to look for.
	customerPhoneDigits = "46701234567"
)

// testServer is a server on a database of its own, copied from a template
// migrated once for the whole test process (#139). Resetting the schema and
// applying every migration again for each test was some four seconds of each
// one's five: most of the package's twenty-five minutes in CI, against a
// ceiling of thirty.
func testServer(t *testing.T) (*httptest.Server, *pgxpool.Pool) {
	t.Helper()
	return testServerOn(t, testsupport.ClonedPool(t, func(ctx context.Context, p *pgxpool.Pool) error {
		return database.Migrate(ctx, p, migrations.FS)
	}))
}

// testExportDirs is where each test server writes whole-shop exports, for a
// test that checks the file on disk.
var testExportDirs sync.Map

// testServers is the Server behind each test server, for a test that has to
// give it something only configuration would -- a message provider.
var testServers sync.Map

func exportDirOf(t *testing.T, ts *httptest.Server) string {
	t.Helper()
	dir, ok := testExportDirs.Load(ts.URL)
	if !ok {
		t.Fatal("no export directory recorded for this server")
	}
	return dir.(string)
}

// testServerOn is testServer on a pool the caller made, for a test that
// needs one with something attached -- a tracer counting queries.
func testServerOn(t *testing.T, pool *pgxpool.Pool) (*httptest.Server, *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	exportDir := t.TempDir()
	if err := database.Migrate(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	hash, err := auth.HashPassword(techPass)
	if err != nil {
		t.Fatalf("hash: %v", err)
	}

	// Shop A: a technician, a customer with real personal details, a vehicle
	// and a job.
	seedShop(t, pool, shopA, []string{
		`INSERT INTO shops (id, name) VALUES ('` + shopA + `', 'Shop A')`,
		`INSERT INTO people (id, shop_id, display_name, email) VALUES
		 ('aaaaaaaa-0000-0000-0000-000000000001','` + shopA + `','A Technician','` + techEmail + `')`,
		`INSERT INTO users (id, shop_id, person_id, role, password_hash) VALUES
		 ('aaaaaaaa-0000-0000-0000-000000000002','` + shopA + `',
		  'aaaaaaaa-0000-0000-0000-000000000001','technician','` + hash + `')`,
		`INSERT INTO people (id, shop_id, display_name, email) VALUES
		 ('aaaaaaaa-0000-0000-0000-00000000000a','` + shopA + `','An Advisor','` + advisorEmail + `')`,
		`INSERT INTO users (id, shop_id, person_id, role, password_hash) VALUES
		 ('aaaaaaaa-0000-0000-0000-00000000000b','` + shopA + `',
		  'aaaaaaaa-0000-0000-0000-00000000000a','service_advisor','` + hash + `')`,
		// The owner, so the sweep reaches the routes only the people who run
		// the shop get past -- refused at the door, a technician and an
		// advisor never put a foreign identifier to the test there.
		`INSERT INTO people (id, shop_id, display_name, email) VALUES
		 ('aaaaaaaa-0000-0000-0000-000000000010','` + shopA + `','An Owner','` + ownerEmail + `')`,
		`INSERT INTO users (id, shop_id, person_id, role, password_hash) VALUES
		 ('aaaaaaaa-0000-0000-0000-000000000011','` + shopA + `',
		  'aaaaaaaa-0000-0000-0000-000000000010','owner','` + hash + `')`,
		`INSERT INTO people (id, shop_id, display_name, phone) VALUES
		 ('aaaaaaaa-0000-0000-0000-000000000003','` + shopA + `','` + customerName + `','` + customerPhone + `')`,
		`INSERT INTO customers (id, shop_id, kind, person_id, address_line1) VALUES
		 ('aaaaaaaa-0000-0000-0000-000000000004','` + shopA + `','private',
		  'aaaaaaaa-0000-0000-0000-000000000003','` + customerAddress + `')`,
		`INSERT INTO vehicles (id, shop_id, make, model) VALUES
		 ('aaaaaaaa-0000-0000-0000-000000000005','` + shopA + `','Volvo','V70')`,
		`INSERT INTO work_orders (id, shop_id, number, vehicle_id, customer_id, complaint) VALUES
		 ('aaaaaaaa-0000-0000-0000-00000000000f','` + shopA + `',1,
		  'aaaaaaaa-0000-0000-0000-000000000005','aaaaaaaa-0000-0000-0000-000000000004',
		  'Grinding from the front')`,
	})

	// Shop B: one of everything shop A's users must never reach. The route
	// sweep substitutes these into every pattern that takes an identifier, so
	// the fixture has to carry a real row for each kind -- a missing row would
	// make the sweep pass because the object does not exist, which is not the
	// thing being tested.
	seedShop(t, pool, shopB, []string{
		`INSERT INTO shops (id, name) VALUES ('` + shopB + `', 'Shop B')`,
		`INSERT INTO people (id, shop_id, display_name) VALUES
		 ('` + personB + `','` + shopB + `','` + secretB + `')`,
		`INSERT INTO users (id, shop_id, person_id, role, password_hash) VALUES
		 ('bbbbbbbb-0000-0000-0000-0000000000bb','` + shopB + `','` + personB + `','technician','` + hash + `')`,
		`INSERT INTO customers (id, shop_id, kind, person_id) VALUES
		 ('` + customerB + `','` + shopB + `','private','` + personB + `')`,
		`INSERT INTO vehicles (id, shop_id, make, model) VALUES
		 ('` + vehicleB + `','` + shopB + `','Toyota','Hilux')`,
		`INSERT INTO work_orders (id, shop_id, number, vehicle_id, customer_id, complaint) VALUES
		 ('` + jobB + `','` + shopB + `',1,
		  '` + vehicleB + `','` + customerB + `','Secret complaint')`,
		`INSERT INTO inspections (id, shop_id, work_order_id, template_name, performed_by) VALUES
		 ('` + inspectionB + `','` + shopB + `','` + jobB + `','Secret check',
		  'bbbbbbbb-0000-0000-0000-0000000000bb')`,
		`INSERT INTO inspection_items (id, shop_id, inspection_id, position, label) VALUES
		 ('` + itemB + `','` + shopB + `','` + inspectionB + `',1,'Secret item')`,
		`INSERT INTO attachments (shop_id, storage_key, content_type, byte_size, inspection_item_id) VALUES
		 ('` + shopB + `','` + photoB + `','image/jpeg',1,'` + itemB + `')`,
		`INSERT INTO parts (id, shop_id, number, name) VALUES
		 ('` + partB + `','` + shopB + `','SECRET-1','Secret part')`,
		`INSERT INTO tyre_sets (id, shop_id, customer_id, season, brand, rims) VALUES
		 ('` + tyreSetB + `','` + shopB + `','` + customerB + `','summer','` + secretB + `','alloy')`,
		`INSERT INTO storage_locations (id, shop_id, name, capacity) VALUES ('` + placeB + `','` + shopB + `','` + secretB + `',5)`,
		`INSERT INTO tyre_extras (id, shop_id, name, per, line_kind) VALUES ('` + extraB + `','` + shopB + `','` + secretB + `','tyre','labour')`,
		`INSERT INTO tyre_campaigns (id, shop_id, name, season, body) VALUES ('` + campaignB + `','` + shopB + `','` + secretB + `','summer','x')`,
		`INSERT INTO tyre_extra_events (shop_id, extra_id, kind, unit_price_minor, vat_rate_basis) VALUES ('` + shopB + `','` + extraB + `','priced',1000,2500)`,
		`INSERT INTO tyres (id, shop_id, tyre_set_id, position, dimension) VALUES
		 ('` + tyreB + `','` + shopB + `','` + tyreSetB + `','front_left','205/55R16')`,
		`INSERT INTO inspection_templates (id, shop_id, name) VALUES
		 ('` + checklistB + `','` + shopB + `','` + secretB + `')`,
		`INSERT INTO inspection_template_items (shop_id, template_id, position, label) VALUES
		 ('` + shopB + `','` + checklistB + `',1,'` + secretB + `')`,
		`INSERT INTO invoices
		   (id, shop_id, series, number, work_order_id, customer_name,
		    net_minor, vat_minor, gross_minor)
		 VALUES ('` + invoiceB + `','` + shopB + `','B',1,'` + jobB + `','` + secretB + `',
		         100000, 25000, 125000)`,
		`INSERT INTO invoice_payments (id, shop_id, invoice_id, series, number, amount_minor, method, paid_on, recorded_by)
		 VALUES ('` + paymentB + `','` + shopB + `','` + invoiceB + `','B',1,1000,'bank',current_date,
		         'bbbbbbbb-0000-0000-0000-0000000000bb')`,
		`INSERT INTO shop_exports (id, shop_id, requested_by, finished_at, file_name, byte_size) VALUES
		 ('` + exportB + `','` + shopB + `','bbbbbbbb-0000-0000-0000-0000000000bb', now(), 'shop-b.zip', 1)`,
		`INSERT INTO bookings (id, shop_id, starts_at, ends_at, customer_name, what, created_by) VALUES
		 ('` + bookingB + `','` + shopB + `', now(), now() + interval '1 hour', '` + secretB + `', 'Service',
		  'bbbbbbbb-0000-0000-0000-0000000000bb')`,
		`INSERT INTO enquiries (id, shop_id, subject, customer_name, created_by) VALUES
		 ('` + enquiryB + `','` + shopB + `', 'Brakes', '` + secretB + `', 'bbbbbbbb-0000-0000-0000-0000000000bb')`,
		`INSERT INTO job_tasks (id, shop_id, work_order_id, position, title, created_by) VALUES
		 ('` + taskB + `','` + shopB + `','` + jobB + `',1,'Secret step','bbbbbbbb-0000-0000-0000-0000000000bb')`,
		`INSERT INTO job_recommendations (id, shop_id, work_order_id, body, by_user) VALUES
		 ('` + recB + `','` + shopB + `','` + jobB + `','` + secretB + `','bbbbbbbb-0000-0000-0000-0000000000bb')`,
		`INSERT INTO supplier_orders (id, shop_id, supplier, placed_on, placed_by) VALUES
		 ('` + orderB + `','` + shopB + `','` + secretB + `', current_date, 'bbbbbbbb-0000-0000-0000-0000000000bb')`,
		`INSERT INTO supplier_order_lines (id, shop_id, order_id, position, description, quantity) VALUES
		 ('` + lineB + `','` + shopB + `','` + orderB + `',1,'Secret part',2)`,
		`INSERT INTO supplier_receipts (id, shop_id, line_id, quantity, route, received_by) VALUES
		 ('` + receiptB + `','` + shopB + `','` + lineB + `',1,'direct','bbbbbbbb-0000-0000-0000-0000000000bb')`,
		`INSERT INTO supplier_returns (id, shop_id, receipt_id, quantity, reason, planned_by) VALUES
		 ('` + returnB + `','` + shopB + `','` + receiptB + `',1,'damaged','bbbbbbbb-0000-0000-0000-0000000000bb')`,
		`INSERT INTO import_batches (id, shop_id, kind, file_name, file_sha256, encoding, row_count, created_by) VALUES
		 ('` + batchB + `','` + shopB + `','customers','` + secretB + `.csv','\x00','UTF-8',1,'bbbbbbbb-0000-0000-0000-0000000000bb')`,
		`INSERT INTO job_notes (id, shop_id, work_order_id, kind, body, occurred_at, author) VALUES
		 ('` + noteB + `','` + shopB + `','` + jobB + `','note','` + secretB + `', now(), 'bbbbbbbb-0000-0000-0000-0000000000bb')`,
	})
	// A contract of shop B's (#150): a template, its version, and the
	// document naming shop B's customer's party.
	seedShop(t, pool, shopB, []string{
		`INSERT INTO document_templates (id, shop_id, kind, name) VALUES
		 ('bbbbbbbb-0000-0000-0000-000000000017','` + shopB + `','sales_contract','` + secretB + `')`,
		`INSERT INTO document_template_versions (id, shop_id, template_id, version, body) VALUES
		 ('bbbbbbbb-0000-0000-0000-000000000018','` + shopB + `','bbbbbbbb-0000-0000-0000-000000000017',1,'` + secretB + `')`,
		`INSERT INTO document_records (id, shop_id, kind, subject_kind, subject_id, template_version_id, title, body, data, content_sha256, created_by) VALUES
		 ('` + contractB + `','` + shopB + `','sales_contract','sale','bbbbbbbb-0000-0000-0000-000000000019',
		  'bbbbbbbb-0000-0000-0000-000000000018','` + secretB + `','` + secretB + `','{}',decode(repeat('00', 32), 'hex'),
		  'bbbbbbbb-0000-0000-0000-0000000000bb')`,
		`INSERT INTO document_record_parties (shop_id, document_id, party_id, position, role, name) VALUES
		 ('` + shopB + `','` + contractB + `',(SELECT id FROM parties WHERE customer_id = '` + customerB + `'),1,'buyer','` + secretB + `')`,
	})

	cfg := &config.Config{
		BaseURL:       "http://localhost",
		DefaultLocale: "en",
		Release:       "test",
		// Photographs go to a directory that disappears with the test.
		AttachmentsDir: t.TempDir(),
		ExportDir:      exportDir,
	}
	srv, err := New(pool, slog.New(slog.NewTextHandler(io.Discard, nil)), cfg, shopA)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	handler, err := srv.routes()
	if err != nil {
		t.Fatalf("routes: %v", err)
	}
	// Listening, as Run does, with a heartbeat short enough that a test sees
	// a session end within it.
	srv.liveHeartbeat = 100 * time.Millisecond
	liveCtx, stopLive := context.WithCancel(context.Background())
	listening := make(chan struct{})
	go func() {
		srv.live.Run(liveCtx)
		close(listening)
	}()
	ts := httptest.NewServer(handler)
	testExportDirs.Store(ts.URL, exportDir)
	testServers.Store(ts.URL, srv)
	t.Cleanup(func() {
		stopLive()
		<-listening
		ts.Close()
	})
	return ts, pool
}

func seedShop(t *testing.T, pool *pgxpool.Pool, shop string, stmts []string) {
	t.Helper()
	ctx := context.Background()
	err := database.InShop(ctx, pool, shop, func(ctx context.Context, tx pgx.Tx) error {
		for _, s := range stmts {
			if _, err := tx.Exec(ctx, s); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("seed %s: %v", shop, err)
	}
}

// signIn returns a client carrying a session for shop A's technician.
func signIn(t *testing.T, ts *httptest.Server, email string) *http.Client {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{
		Jar: jar,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	form := url.Values{"email": {email}, "password": {techPass}}
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", ts.URL)

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("sign in: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("sign in returned %d, want 303\n%s", resp.StatusCode, body)
	}
	return client
}

// The acceptance criterion from the permissions issue, as a test.
func TestTechnicianGets404ForAnotherShopsJob(t *testing.T) {
	ts, _ := testServer(t)
	client := signIn(t, ts, techEmail)

	resp, err := client.Get(ts.URL + "/jobs/" + jobB)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("status = %d, want 404", resp.StatusCode)
	}
	if strings.Contains(string(body), "Secret complaint") {
		t.Error("another shop's work order leaked into the response body")
	}
}

// The other half of the criterion: a technician's screens carry the vehicle
// and the work, and no customer personal data at all.
func TestTechnicianScreensCarryNoCustomerPersonalData(t *testing.T) {
	ts, _ := testServer(t)
	client := signIn(t, ts, techEmail)

	for _, path := range []string{"/", "/jobs/aaaaaaaa-0000-0000-0000-00000000000f"} {
		resp, err := client.Get(ts.URL + path)
		if err != nil {
			t.Fatalf("get %s: %v", path, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s returned %d, want 200", path, resp.StatusCode)
		}
		for _, secret := range []string{customerName, customerAddress, customerPhoneDigits} {
			if strings.Contains(string(body), secret) {
				t.Errorf("%s contains customer personal data: %q", path, secret)
			}
		}
	}
}

func TestUnauthenticatedRequestsGoToTheSignInPage(t *testing.T) {
	ts, _ := testServer(t)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}

	resp, err := client.Get(ts.URL + "/")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Errorf("status = %d, want 303", resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); loc != "/login" {
		t.Errorf("Location = %q, want /login", loc)
	}
}

// A form on another site must not be able to act with a workshop's session.
func TestCrossOriginWriteIsRefused(t *testing.T) {
	ts, _ := testServer(t)
	client := signIn(t, ts, techEmail)

	req, _ := http.NewRequest(http.MethodPost,
		ts.URL+"/jobs/aaaaaaaa-0000-0000-0000-00000000000f/clock-in", nil)
	req.Header.Set("Origin", "https://evil.example")

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("status = %d, want 403", resp.StatusCode)
	}
}

func TestSignOutEndsTheSession(t *testing.T) {
	ts, _ := testServer(t)
	client := signIn(t, ts, techEmail)

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/logout", nil)
	req.Header.Set("Origin", ts.URL)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("logout: %v", err)
	}
	resp.Body.Close()

	resp, err = client.Get(ts.URL + "/")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Errorf("after signing out, / returned %d, want a redirect to the sign-in page", resp.StatusCode)
	}
}

// The offline queue follows redirects, and the sign-in page answers 200. A
// 303 to /login therefore looked exactly like a successful submission, and the
// queue deleted work that had never been done. A script has to be told plainly.
func TestAnExpiredSessionIsUnmistakableToAScript(t *testing.T) {
	ts, _ := testServer(t)
	noRedirects := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}

	post := func(headers map[string]string) *http.Response {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/jobs/"+jobA+"/lines",
			strings.NewReader("kind=labour&description=x&quantity=1&unit_price=1"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", ts.URL)
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := noRedirects.Do(req)
		if err != nil {
			t.Fatalf("post: %v", err)
		}
		resp.Body.Close()
		return resp
	}

	if got := post(map[string]string{"Idempotency-Key": "0123456789abcdef0123"}); got.StatusCode != http.StatusUnauthorized {
		t.Errorf("the offline queue with no session got %d, want 401", got.StatusCode)
	}
	if got := post(map[string]string{"HX-Request": "true"}); got.StatusCode != http.StatusUnauthorized ||
		got.Header.Get("HX-Redirect") != "/login" {
		t.Errorf("htmx with no session got %d and HX-Redirect %q, want 401 and /login",
			got.StatusCode, got.Header.Get("HX-Redirect"))
	}
	// A person posting a form is still sent somewhere useful.
	if got := post(nil); got.StatusCode != http.StatusSeeOther || got.Header.Get("Location") != "/login" {
		t.Errorf("a browser form with no session got %d to %q, want 303 to /login",
			got.StatusCode, got.Header.Get("Location"))
	}
}
