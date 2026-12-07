package server

import (
	"context"
	"encoding/xml"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/RedaEkengren/FreeSMS/internal/access"
	"github.com/RedaEkengren/FreeSMS/internal/auth"
	"github.com/RedaEkengren/FreeSMS/internal/workshop"
	"html"
)

// Car sales through the pages (M7).

const vehicleA = "aaaaaaaa-0000-0000-0000-000000000005"

// dealerShop makes shop A run car sales as well as the workshop, with a
// salesperson (salesEmail) and a buyer (buyerEmail), and gives its car a
// chassis number so it can come into stock. It returns the owner's scope,
// for making what a test needs without its pages.
func dealerShop(t *testing.T, pool *pgxpool.Pool) access.Scope {
	t.Helper()
	hash, err := auth.HashPassword(techPass)
	if err != nil {
		t.Fatal(err)
	}
	seedShop(t, pool, shopA, []string{
		`INSERT INTO shop_module_changes (shop_id, module, enabled) VALUES
		 ('` + shopA + `','workshop',true), ('` + shopA + `','dealer',true)`,
		`INSERT INTO people (id, shop_id, display_name, email) VALUES
		 ('aaaaaaaa-0000-0000-0000-0000000000a1','` + shopA + `','A Salesperson','` + salesEmail + `'),
		 ('aaaaaaaa-0000-0000-0000-0000000000a3','` + shopA + `','A Buyer','` + buyerEmail + `')`,
		`INSERT INTO users (id, shop_id, person_id, role, password_hash) VALUES
		 ('aaaaaaaa-0000-0000-0000-0000000000a2','` + shopA + `','aaaaaaaa-0000-0000-0000-0000000000a1','sales','` + hash + `'),
		 ('aaaaaaaa-0000-0000-0000-0000000000a4','` + shopA + `','aaaaaaaa-0000-0000-0000-0000000000a3','buyer','` + hash + `')`,
		`UPDATE vehicles SET vin = 'YV1SW61R021234567' WHERE id = '` + vehicleA + `'`,
	})
	return access.Scope{ShopID: shopA, UserID: "aaaaaaaa-0000-0000-0000-000000000011",
		Role: access.Of(access.RoleOwner), Modules: access.Modules}
}

const buyerEmail = "buyer@shop-a.test"

// The vehicle page shows a car's cycles through stock -- both, for a car
// bought twice -- to whoever buys or sells cars, and not to the workshop.
func TestTheVehiclePageShowsEveryCycleThroughStock(t *testing.T) {
	ts, pool := testServer(t)
	owner := dealerShop(t, pool)
	ctx := context.Background()
	first, err := workshop.TakeIntoStock(ctx, pool, owner, vehicleA, workshop.StockFromDefleet, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := workshop.MoveStockUnit(ctx, pool, owner, first.ID, workshop.StockWrittenOff, "Fel bil"); err != nil {
		t.Fatal(err)
	}
	if _, err := workshop.TakeIntoStock(ctx, pool, owner, vehicleA, workshop.StockFromDefleet, ""); err != nil {
		t.Fatal(err)
	}
	page := get(t, signIn(t, ts, salesEmail), ts.URL+"/vehicles/"+vehicleA, http.StatusOK)
	if strings.Count(page, "From the rental fleet") != 2 || !strings.Contains(page, "Written off (scrapped or lost)") ||
		!strings.Contains(page, "In preparation") {
		t.Errorf("the salesperson's vehicle page does not show both cycles:\n%s", visibleText(page))
	}
	if page := get(t, signIn(t, ts, techEmail), ts.URL+"/vehicles/"+vehicleA, http.StatusOK); strings.Contains(page, "From the rental fleet") {
		t.Error("a technician was shown the car's cycles through stock")
	}
}

// A buyer works out a bid on a phone at a viewing: the car by its plate,
// what it should sell for and cost; the page shows the most to pay under
// each way of taxing the sale. Saved again, it is the next version; the bid
// is recorded on the version it was made on.
func TestABuyerWorksOutABidOnThePage(t *testing.T) {
	ts, pool := testServer(t)
	dealerShop(t, pool)
	buyer := signIn(t, ts, buyerEmail)
	form := url.Values{"registration": {"KLM 456"}, "sale": {"125 000"}, "seller_type": {workshop.SellerPrivate},
		"cost_reconditioning": {"6000"}, "cost_transport": {"4000"}, "days": {"30"}, "per_day": {"100"}, "margin": {"15000"}}
	resp := postResponse(t, buyer, ts.URL+"/cars/calculations", form)
	if resp.StatusCode != http.StatusSeeOther {
		_, b := getBody(t, buyer, ts.URL+"/cars/calculations/new")
		t.Fatalf("saving the calculation answered %d; the form: %s", resp.StatusCode, visibleText(b))
	}
	where := resp.Header.Get("Location")
	page := get(t, buyer, ts.URL+where, http.StatusOK)
	// Amounts are grouped with a non-breaking space.
	text := strings.ReplaceAll(visibleText(page), "\u00a0", " ")
	for _, want := range []string{"KLM 456", "Version 1 of 1", "SEK 72,000.00", "SEK 90,000.00", "SEK 7,000.00"} {
		if !strings.Contains(text, want) {
			t.Errorf("the calculation's page does not show %q:\n%s", want, text)
		}
	}
	id := strings.TrimPrefix(where, "/cars/calculations/")
	c, err := workshop.CalculationByID(context.Background(), pool, dealerShopOwner(), id)
	if err != nil {
		t.Fatal(err)
	}
	form = url.Values{"calculation": {c.CalculationID}, "version": {"1"}, "vehicle": {c.VehicleID}, "from": {id},
		"sale": {"125000"}, "seller_type": {workshop.SellerPrivate}, "margin": {"12 %"}}
	resp = postResponse(t, buyer, ts.URL+"/cars/calculations", form)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("the next version answered %d", resp.StatusCode)
	}
	second := resp.Header.Get("Location")
	if page := visibleText(get(t, buyer, ts.URL+second, http.StatusOK)); !strings.Contains(page, "Version 2 of 2") {
		t.Errorf("the second version's page:\n%s", page)
	}
	if body := post(t, buyer, ts.URL+"/cars/calculations", form); !strings.Contains(visibleText(body), "a later version of this calculation was saved meanwhile") {
		t.Errorf("an edit from an old version was not refused:\n%s", visibleText(body))
	}
	if status := postStatus(t, buyer, ts.URL+second+"/accept", url.Values{"bid": {"85000"}}); status != http.StatusSeeOther {
		t.Errorf("recording the bid answered %d", status)
	}
	if page := strings.ReplaceAll(visibleText(get(t, buyer, ts.URL+second, http.StatusOK)), "\u00a0", " "); !strings.Contains(page, "Bid SEK 85,000.00 on this version") {
		t.Errorf("the bid is not on the version:\n%s", page)
	}

	// A salesperson is refused, a page and the save alike; so is the
	// workshop's front desk.
	for _, email := range []string{salesEmail, advisorEmail} {
		c := signIn(t, ts, email)
		if status := getStatus(t, c, ts.URL+second); status != http.StatusForbidden {
			t.Errorf("%s reading a calculation: %d, want 403", email, status)
		}
		if status := postStatus(t, c, ts.URL+"/cars/calculations", url.Values{"registration": {"KLM 456"}}); status != http.StatusForbidden {
			t.Errorf("%s saving a calculation: %d, want 403", email, status)
		}
	}
}

// shopToday is now on the shop's own calendar. A purchase is recorded on a
// day, and the days in stock are counted in the shop's zone: bought on the
// test machine's day it was bought yesterday for an hour each night, when the
// machine is on UTC and the shop in Stockholm is past midnight.
func shopToday() time.Time {
	loc, err := time.LoadLocation("Europe/Stockholm")
	if err != nil {
		panic(err)
	}
	return time.Now().In(loc)
}

// dealerShopOwner is the owner's scope in a shop that runs car sales.
func dealerShopOwner() access.Scope {
	return access.Scope{ShopID: shopA, UserID: "aaaaaaaa-0000-0000-0000-000000000011", Role: access.Of(access.RoleOwner), Modules: access.Modules}
}

// In a shop that sells cars, another shop's calculation is not found by
// any of this shop's roles, and is never shown.
func TestNoCarSalesRouteServesAnotherShopsRow(t *testing.T) {
	ts, pool := testServer(t)
	dealerShop(t, pool)
	const calcB, leadB = "bbbbbbbb-0000-0000-0000-0000000000ca", "bbbbbbbb-0000-0000-0000-0000000000cb"
	const unitB = "bbbbbbbb-0000-0000-0000-0000000000cf"
	seedShop(t, pool, shopB, []string{
		`INSERT INTO purchase_calculations (id, shop_id, calculation_id, version, vehicle_id, note)
		 VALUES ('` + calcB + `','` + shopB + `','` + calcB + `',1,'` + vehicleB + `','` + secretB + `')`,
		`INSERT INTO leads (id, shop_id, contact_name, contact_email, wishes, channel)
		 VALUES ('` + leadB + `','` + shopB + `','` + secretB + `','b@example.test','` + secretB + `','phone')`,
		`INSERT INTO lead_events (shop_id, lead_id, kind, status) VALUES ('` + shopB + `','` + leadB + `','status','new')`,
		`INSERT INTO resources (id, shop_id, kind, vehicle_id) VALUES ('bbbbbbbb-0000-0000-0000-0000000000d1','` + shopB + `','vehicle','` + vehicleB + `')`,
		`INSERT INTO stock_units (id, shop_id, vehicle_id, resource_id, reason)
		 VALUES ('` + unitB + `','` + shopB + `','` + vehicleB + `','bbbbbbbb-0000-0000-0000-0000000000d1','defleet')`,
	})
	for _, email := range []string{ownerEmail, buyerEmail, salesEmail, techEmail} {
		c := signIn(t, ts, email)
		for _, try := range []struct{ method, path string }{
			{http.MethodGet, "/cars/calculations/" + calcB},
			{http.MethodPost, "/cars/calculations/" + calcB + "/accept"},
			{http.MethodGet, "/cars/leads/" + leadB},
			{http.MethodPost, "/cars/leads/" + leadB + "/contacts"},
			{http.MethodPost, "/cars/leads/" + leadB + "/status"},
			{http.MethodPost, "/cars/leads/" + leadB + "/assign"},
			{http.MethodPost, "/cars/leads/" + leadB + "/next"},
			{http.MethodGet, "/cars/stock/" + unitB},
			{http.MethodPost, "/cars/stock/" + unitB + "/move"},
			{http.MethodPost, "/cars/stock/" + unitB + "/checks"},
			{http.MethodPost, "/cars/stock/" + unitB + "/costs"},
		} {
			var status int
			var body string
			if try.method == http.MethodGet {
				status, body = getBody(t, c, ts.URL+try.path)
			} else {
				resp := postResponse(t, c, ts.URL+try.path, url.Values{"bid": {"1"}})
				status = resp.StatusCode
			}
			if status == http.StatusOK || (status >= 300 && status < 400) || strings.Contains(body, secretB) {
				t.Errorf("%s %s as %s: %d", try.method, try.path, email, status)
			}
		}
	}
}

// With car sales switched off, its pages are not there at all.
func TestCarSalesPagesAreNotThereWhenTheShopDoesNotSellCars(t *testing.T) {
	ts, _ := testServer(t)
	owner := signIn(t, ts, ownerEmail)
	if status := getStatus(t, owner, ts.URL+"/cars/calculations/new"); status != http.StatusNotFound {
		t.Errorf("the calculation form in a workshop-only shop: %d, want 404", status)
	}
	if page := get(t, owner, ts.URL+"/", http.StatusOK); strings.Contains(page, "/cars/calculations/new") {
		t.Error("the menu offers car sales in a shop that does not sell cars")
	}
}

// postResponse posts form and hands back the response itself, not
// following a redirect: where a save sends the browser is what is checked.
func postResponse(t *testing.T, c *http.Client, target string, form url.Values) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, target, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "http://"+req.URL.Host)
	client := *c
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

// getStatus is a GET's status and body, whatever the status.
func getStatus(t *testing.T, c *http.Client, target string) int {
	status, _ := getBody(t, c, target)
	return status
}

func getBody(t *testing.T, c *http.Client, target string) (int, string) {
	t.Helper()
	client := *c
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Get(target)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// A version edited with something that does not read as a number comes
// back as the same version, still an edit of that calculation, with what
// was typed: not as a new calculation asking for the car again.
func TestAnEditWithAMistakeStaysAnEditOfTheCalculation(t *testing.T) {
	ts, pool := testServer(t)
	dealerShop(t, pool)
	buyer := signIn(t, ts, buyerEmail)
	resp := postResponse(t, buyer, ts.URL+"/cars/calculations", url.Values{"registration": {"KLM 456"}, "sale": {"125000"}})
	where := resp.Header.Get("Location")
	id := strings.TrimPrefix(where, "/cars/calculations/")
	c, err := workshop.CalculationByID(context.Background(), pool, dealerShopOwner(), id)
	if err != nil {
		t.Fatal(err)
	}
	body := post(t, buyer, ts.URL+"/cars/calculations", url.Values{"calculation": {c.CalculationID}, "version": {"1"},
		"vehicle": {c.VehicleID}, "from": {id}, "sale": {"abc"}})
	if !strings.Contains(body, `name="calculation" value="`+c.CalculationID+`"`) || strings.Contains(body, `name="registration"`) ||
		!strings.Contains(body, `value="abc"`) {
		t.Errorf("the edit came back as a new calculation, or lost what was typed:\n%s", visibleText(body))
	}
}

// The stock list (#168) shows the car to whoever buys or sells cars, and
// what it was bought for only to whoever may see it: the salesperson's
// response holds no purchase price, not just a page that hides one.
func TestTheStockListShowsThePurchasePriceOnlyToTheBuyer(t *testing.T) {
	ts, pool := testServer(t)
	owner := dealerShop(t, pool)
	ctx := context.Background()
	seller, err := workshop.CreateParty(ctx, pool, owner, workshop.NewParty{Kind: "private", Name: "Sam Säljare", Role: workshop.PartySeller})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := workshop.RecordPurchase(ctx, pool, owner, workshop.NewPurchase{VehicleID: vehicleA, Reason: workshop.StockFromPurchase,
		SellerPartyID: seller, PurchasedOn: shopToday(), PriceMinor: 8_543_210, SellerType: workshop.SellerPrivate}); err != nil {
		t.Fatal(err)
	}
	price := "85,432.10"
	buyer := strings.ReplaceAll(visibleText(get(t, signIn(t, ts, buyerEmail), ts.URL+"/cars/stock", http.StatusOK)), " ", " ")
	if !strings.Contains(buyer, "0 days in stock") || !strings.Contains(buyer, price) || !strings.Contains(buyer, "Stock value") {
		t.Errorf("the buyer's stock list:\n%s", buyer)
	}
	sales := get(t, signIn(t, ts, salesEmail), ts.URL+"/cars/stock", http.StatusOK)
	if !strings.Contains(sales, "0 days in stock") || strings.Contains(sales, "85,432") || strings.Contains(sales, "Bought for") ||
		strings.Contains(sales, "Stock value") {
		t.Errorf("the salesperson's stock list:\n%s", visibleText(sales))
	}
	if status, _ := getBody(t, signIn(t, ts, techEmail), ts.URL+"/cars/stock"); status != http.StatusForbidden {
		t.Errorf("a technician's stock list answered %d, want 403", status)
	}
}

// A buyer records a car bought on the page: the car by its plate, the
// seller typed with it, what was paid. It is in stock at once. Refused --
// no seller named -- the form comes back as typed and nobody is kept. A
// salesperson is not given the form.
func TestABuyerRecordsACarBoughtOnThePage(t *testing.T) {
	ts, pool := testServer(t)
	dealerShop(t, pool)
	buyer := signIn(t, ts, buyerEmail)
	form := url.Values{"registration": {"KLM 456"}, "make": {"Volvo"}, "model": {"V70"}, "reason": {workshop.StockFromPurchase},
		"seller_kind": {"private"}, "seller_name": {""}, "seller_phone": {"070-111 22 33"}, "seller_type": {workshop.SellerPrivate},
		"purchased_on": {time.Now().Format(time.DateOnly)}, "odometer": {"154 000"}, "price": {"72 500"}, "key": {"buy-page-1"}}
	refused := post(t, buyer, ts.URL+"/cars/stock", form)
	if !strings.Contains(refused, "a party needs a name") || !strings.Contains(refused, "070-111 22 33") {
		t.Errorf("a purchase with no seller named:\n%s", visibleText(refused))
	}
	var people int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM people WHERE phone = '070-111 22 33'`).Scan(&people); err != nil {
		t.Fatal(err)
	}
	if people != 0 {
		t.Errorf("a refused purchase kept %d people", people)
	}
	form.Set("seller_name", "Sam Säljare")
	if resp := postResponse(t, buyer, ts.URL+"/cars/stock", form); resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/cars/stock" {
		t.Fatalf("recording the purchase answered %d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	list := strings.ReplaceAll(visibleText(get(t, buyer, ts.URL+"/cars/stock", http.StatusOK)), " ", " ")
	if !strings.Contains(list, "KLM 456") || !strings.Contains(list, "Volvo V70") || !strings.Contains(list, "72,500.00") ||
		!strings.Contains(list, "154000 km") {
		t.Errorf("the stock list after the purchase:\n%s", list)
	}
	if status, _ := getBody(t, signIn(t, ts, salesEmail), ts.URL+"/cars/stock/new"); status != http.StatusForbidden {
		t.Errorf("a salesperson was given the purchase form: %d", status)
	}
}

// One car in stock, worked on its page: the buyer sees what it was bought
// for, records a check and a cost and offers it for sale; the salesperson
// sees the same car with no figure and may reserve it, not take it back
// into preparation.
func TestACarInStockIsWorkedOnItsPage(t *testing.T) {
	ts, pool := testServer(t)
	owner := dealerShop(t, pool)
	ctx := context.Background()
	p, err := workshop.RecordPurchase(ctx, pool, owner, workshop.NewPurchase{VehicleID: vehicleA, Reason: workshop.StockFromPurchase,
		NewSeller: &workshop.NewParty{Kind: "private", Name: "Sam Säljare"}, PurchasedOn: time.Now(), PriceMinor: 8_543_210,
		SellerType: workshop.SellerPrivate})
	if err != nil {
		t.Fatal(err)
	}
	page := ts.URL + "/cars/stock/" + p.StockUnitID
	buyer := signIn(t, ts, buyerEmail)
	text := strings.ReplaceAll(visibleText(get(t, buyer, page, http.StatusOK)), "\u00a0", " ")
	for _, want := range []string{"85,432.10", "Checks before money leaves", "Costs", "For sale"} {
		if !strings.Contains(text, want) {
			t.Errorf("the buyer's page does not show %q:\n%s", want, text)
		}
	}
	if status := postStatus(t, buyer, page+"/checks", url.Values{"kind": {workshop.CheckDrivingBan}, "result": {"pass"}}); status != http.StatusSeeOther {
		t.Errorf("recording a check answered %d", status)
	}
	if status := postStatus(t, buyer, page+"/costs", url.Values{"cost_kind": {workshop.CostTransport}, "net": {"1 234,50"}, "rate": {"25"},
		"incurred_on": {time.Now().Format(time.DateOnly)}}); status != http.StatusSeeOther {
		t.Errorf("recording a cost answered %d", status)
	}
	// The card (#167): a damage, a key out, a service entry.
	for what, form := range map[string]url.Values{
		"damage":  {"zone": {"left"}, "description": {"Buckla i bakdörren"}, "severity": {"minor"}},
		"key":     {"kind": {"remote"}, "label": {"Huvudnyckel"}},
		"service": {"on": {"2025-05-01"}, "km": {"98000"}, "done_by": {"Märkesverkstad"}, "what_done": {"Stor service"}},
	} {
		if status := postStatus(t, buyer, page+"/card/"+what, form); status != http.StatusSeeOther {
			t.Errorf("recording the %s answered %d", what, status)
		}
	}
	if status := postStatus(t, buyer, page+"/move", url.Values{"to": {string(workshop.StockForSale)}}); status != http.StatusSeeOther {
		t.Errorf("offering it for sale answered %d", status)
	}
	text = strings.ReplaceAll(visibleText(get(t, buyer, page, http.StatusOK)), "\u00a0", " ")
	if !strings.Contains(text, "1,234.50") || !strings.Contains(text, "No driving ban") || !strings.Contains(text, "Buckla i bakdörren") ||
		!strings.Contains(text, "Huvudnyckel") || !strings.Contains(text, "Stor service") {
		t.Errorf("the buyer's page after the check and the cost:\n%s", text)
	}
	sales := get(t, signIn(t, ts, salesEmail), page, http.StatusOK)
	if strings.Contains(sales, "85,432") || strings.Contains(sales, "1,234") || strings.Contains(sales, "Checks before money leaves") ||
		!strings.Contains(sales, `value="reserved"`) || strings.Contains(sales, `value="in_preparation"`) {
		t.Errorf("the salesperson's page:\n%s", visibleText(sales))
	}
}

// A salesperson reserves a car on its page for a customer typed there,
// takes a deposit, extends the reservation and cancels it with the deposit
// to be refunded; the car is for sale again (#174).
func TestASalespersonReservesACarOnItsPage(t *testing.T) {
	ts, pool := testServer(t)
	owner := dealerShop(t, pool)
	ctx := context.Background()
	p, err := workshop.RecordPurchase(ctx, pool, owner, workshop.NewPurchase{VehicleID: vehicleA, Reason: workshop.StockFromPurchase,
		NewSeller: &workshop.NewParty{Kind: "private", Name: "Sam Säljare"}, PurchasedOn: time.Now(), PriceMinor: 8_500_000,
		SellerType: workshop.SellerPrivate})
	if err != nil {
		t.Fatal(err)
	}
	if err := workshop.MoveStockUnit(ctx, pool, owner, p.StockUnitID, workshop.StockForSale, ""); err != nil {
		t.Fatal(err)
	}
	page := ts.URL + "/cars/stock/" + p.StockUnitID
	seller := signIn(t, ts, salesEmail)
	until := time.Now().Add(72 * time.Hour).Format("2006-01-02T15:04")
	if status := postStatus(t, seller, page+"/reserve", url.Values{"holder_kind": {"private"}, "holder_name": {"Kim Köpare"},
		"holder_phone": {"070-765 43 21"}, "until": {until}, "refundable": {"yes"}, "key": {"res-page-1"}}); status != http.StatusSeeOther {
		t.Fatalf("reserving answered %d", status)
	}
	rs, err := workshop.ReservationsOfUnit(ctx, pool, owner, p.StockUnitID)
	if err != nil || len(rs) != 1 {
		t.Fatalf("the reservations: %+v, %v", rs, err)
	}
	res := page + "/reservations/" + rs[0].ID
	if status := postStatus(t, seller, res+"/deposit", url.Values{"amount": {"5 000"}, "method": {"swish"},
		"paid_on": {time.Now().Format(time.DateOnly)}, "key": {"dep-page-1"}}); status != http.StatusSeeOther {
		t.Errorf("recording the deposit answered %d", status)
	}
	text := strings.ReplaceAll(visibleText(get(t, seller, page, http.StatusOK)), " ", " ")
	if !strings.Contains(text, "Reserved for Kim Köpare") || !strings.Contains(text, "Deposit held SEK 5,000.00") {
		t.Errorf("the reserved car's page:\n%s", text)
	}
	if !strings.Contains(text, "not a cash-register receipt") {
		t.Errorf("the deposit form does not say a payment is no cash-register receipt (#156):\n%s", text)
	}
	if resp := postResponse(t, seller, res+"/terms", url.Values{}); resp.StatusCode != http.StatusSeeOther ||
		!strings.HasPrefix(resp.Header.Get("Location"), "/contracts/") {
		t.Errorf("making the terms answered %d to %q", resp.StatusCode, resp.Header.Get("Location"))
	} else if doc := visibleText(get(t, seller, ts.URL+resp.Header.Get("Location"), http.StatusOK)); !strings.Contains(doc, "Kim Köpare") {
		t.Errorf("the terms:\n%s", doc)
	}
	if status := postStatus(t, seller, res+"/extend", url.Values{"until": {time.Now().Add(120 * time.Hour).Format("2006-01-02T15:04")}}); status != http.StatusSeeOther {
		t.Errorf("extending answered %d", status)
	}
	rs, _ = workshop.ReservationsOfUnit(ctx, pool, owner, p.StockUnitID)
	if status := postStatus(t, seller, page+"/reservations/"+rs[0].ID+"/end", url.Values{"how": {"cancelled"}, "deposit": {"refund"},
		"end_reason": {"Banken sa nej"}}); status != http.StatusSeeOther {
		t.Errorf("cancelling answered %d", status)
	}
	text = visibleText(get(t, seller, page, http.StatusOK))
	if !strings.Contains(text, "Reserve the car") || !strings.Contains(text, "Banken sa nej") {
		t.Errorf("the car's page after the reservation was cancelled:\n%s", text)
	}
	if strings.Contains(get(t, signIn(t, ts, buyerEmail), page, http.StatusOK), "Reserve the car") {
		t.Error("the buyer was offered to reserve the car")
	}
}

// A buyer takes a car in on consignment on the page; the car's page says
// in whose name it is sold, and the principal taking it back ends the
// agreement and the car's cycle (#166).
func TestABuyerTakesACarInOnConsignment(t *testing.T) {
	ts, pool := testServer(t)
	owner := dealerShop(t, pool)
	ctx := context.Background()
	buyer := signIn(t, ts, buyerEmail)
	resp := postResponse(t, buyer, ts.URL+"/cars/consign", url.Values{"registration": {"KLM 456"}, "make": {"Volvo"},
		"model_name": {"V70"}, "principal_kind": {"private"}, "principal_name": {"Pia Principal"}, "seller_type": {workshop.SellerPrivate},
		"model": {"principal_name"}, "minimum": {"95 000"}, "commission_share": {"8"}, "insured_by": {"principal"},
		"starts_on": {time.Now().Format(time.DateOnly)}, "ends_on": {time.Now().AddDate(0, 2, 0).Format(time.DateOnly)},
		"key": {"consign-page-1"}})
	where := resp.Header.Get("Location")
	if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(where, "/cars/stock/") {
		t.Fatalf("taking the car in answered %d to %q", resp.StatusCode, where)
	}
	page := strings.ReplaceAll(visibleText(get(t, buyer, ts.URL+where, http.StatusOK)), " ", " ")
	if !strings.Contains(page, "On consignment for Pia Principal") || !strings.Contains(page, "Sold in the principal") ||
		!strings.Contains(page, "95,000.00") {
		t.Errorf("the consigned car's page:\n%s", page)
	}
	cs, err := workshop.ConsignmentsOfUnit(ctx, pool, owner, strings.TrimPrefix(where, "/cars/stock/"))
	if err != nil || len(cs) != 1 {
		t.Fatalf("the agreement: %+v, %v", cs, err)
	}
	if status := postStatus(t, buyer, ts.URL+where+"/consignment/"+cs[0].ID+"/end", url.Values{"how": {"withdrawn"},
		"consign_reason": {"Sålde den själv"}}); status != http.StatusSeeOther {
		t.Errorf("ending the consignment answered %d", status)
	}
	if u, _ := workshop.StockUnitByID(ctx, pool, owner, cs[0].StockUnitID); u.Status != workshop.StockClosed {
		t.Errorf("the car after the principal took it back: %s", u.Status)
	}
	if status, _ := getBody(t, signIn(t, ts, salesEmail), ts.URL+"/cars/consign"); status != http.StatusForbidden {
		t.Errorf("a salesperson was given the consignment form: %d", status)
	}
}

// What the cars sold earned is for whoever may see margins: the buyer
// reads it, the salesperson does not (#182, #145).
func TestTheResultsAreOnlyForWhoMaySeeMargins(t *testing.T) {
	ts, pool := testServer(t)
	dealerShop(t, pool)
	if page := visibleText(get(t, signIn(t, ts, buyerEmail), ts.URL+"/cars/results", http.StatusOK)); !strings.Contains(page, "Business margin") {
		t.Errorf("the buyer's results page:\n%s", page)
	}
	if status, _ := getBody(t, signIn(t, ts, salesEmail), ts.URL+"/cars/results"); status != http.StatusForbidden {
		t.Errorf("a salesperson read the results: %d", status)
	}
}

// The stock feed over HTTP (#183): a 404 until the owner publishes it,
// then the cars for sale as JSON to anyone, with an ETag a site can send
// back to be told nothing changed.
func TestTheStockFeedIsServedOnceItIsPublished(t *testing.T) {
	ts, pool := testServer(t)
	owner := dealerShop(t, pool)
	ctx := context.Background()
	p, err := workshop.RecordPurchase(ctx, pool, owner, workshop.NewPurchase{VehicleID: vehicleA, Reason: workshop.StockFromPurchase,
		NewSeller: &workshop.NewParty{Kind: "private", Name: "Sam Säljare"}, PurchasedOn: time.Now(), PriceMinor: 8_543_210,
		SellerType: workshop.SellerPrivate})
	if err != nil {
		t.Fatal(err)
	}
	if err := workshop.MoveStockUnit(ctx, pool, owner, p.StockUnitID, workshop.StockForSale, ""); err != nil {
		t.Fatal(err)
	}
	seller := signIn(t, ts, salesEmail)
	if status := postStatus(t, seller, ts.URL+"/cars/stock/"+p.StockUnitID+"/listing", url.Values{"asking_price": {"129 900"},
		"variant": {"D4"}, "equipment": {"Dragkrok\nVärmare"}}); status != http.StatusSeeOther {
		t.Fatalf("saving the listing answered %d", status)
	}
	anyone := noRedirects()
	if resp, err := anyone.Get(ts.URL + "/feed/v1/stock.json"); err != nil || resp.StatusCode != http.StatusNotFound {
		t.Fatalf("an unpublished feed: %v, %v", resp, err)
	}
	if status := postStatus(t, signIn(t, ts, ownerEmail), ts.URL+"/cars/feed", url.Values{"published": {"yes"}, "open": {"yes"}}); status != http.StatusSeeOther {
		t.Fatalf("publishing the feed answered %d", status)
	}
	resp, err := anyone.Get(ts.URL + "/feed/v1/stock.json")
	if err != nil {
		t.Fatal(err)
	}
	body := readBody(t, resp)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"price_minor_including_vat":12990000`) || !strings.Contains(body, "Dragkrok") ||
		strings.Contains(body, "8543210") || strings.Contains(body, "Sam") {
		t.Fatalf("the feed: %d\n%s", resp.StatusCode, body)
	}
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/feed/v1/stock.json", nil)
	req.Header.Set("If-None-Match", resp.Header.Get("ETag"))
	if again, err := anyone.Do(req); err != nil || again.StatusCode != http.StatusNotModified {
		t.Errorf("the same feed asked for with its ETag: %v, %v", again, err)
	}
	// The same cars as XML: the same fields, nothing the JSON leaves out.
	xmlResp, err := anyone.Get(ts.URL + "/feed/v1/stock.xml")
	if err != nil {
		t.Fatal(err)
	}
	xmlBody := readBody(t, xmlResp)
	if xmlResp.StatusCode != http.StatusOK || !strings.HasPrefix(xmlResp.Header.Get("Content-Type"), "application/xml") ||
		!strings.Contains(xmlBody, "<price_minor_including_vat>12990000</price_minor_including_vat>") ||
		!strings.Contains(xmlBody, "<item>Dragkrok</item>") || strings.Contains(xmlBody, "8543210") || strings.Contains(xmlBody, "Sam") {
		t.Fatalf("the XML feed: %d\n%s", xmlResp.StatusCode, xmlBody)
	}
	if err := xml.Unmarshal([]byte(xmlBody), new(struct{ XMLName xml.Name })); err != nil {
		t.Errorf("the XML feed is not XML: %v", err)
	}
}

// The stock list as a spreadsheet (#168) carries the columns the page shows
// to that role and no others: the salesperson's file has no purchase price
// column, empty or not, and a typed make that looks like a formula is not
// one. The ageing lines are the owner's to set; a list narrowed by bucket
// is narrowed in the file too.
func TestTheStockListAsASpreadsheetHoldsOnlyWhatTheRoleMaySee(t *testing.T) {
	ts, pool := testServer(t)
	owner := dealerShop(t, pool)
	ctx := context.Background()
	seller, err := workshop.CreateParty(ctx, pool, owner, workshop.NewParty{Kind: "private", Name: "Sam Säljare", Role: workshop.PartySeller})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := workshop.RecordPurchase(ctx, pool, owner, workshop.NewPurchase{VehicleID: vehicleA, Reason: workshop.StockFromPurchase,
		SellerPartyID: seller, PurchasedOn: shopToday(), PriceMinor: 8_543_210, SellerType: workshop.SellerPrivate}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE vehicles SET make = '=HYPERLINK("http://x")' WHERE id = $1`, vehicleA); err != nil {
		t.Fatal(err)
	}
	buyer := get(t, signIn(t, ts, buyerEmail), ts.URL+"/cars/stock.csv", http.StatusOK)
	if !strings.Contains(buyer, "purchase_price,costs,stock_value") || !strings.Contains(buyer, "8543210") {
		t.Errorf("the buyer's file:\n%s", buyer)
	}
	if strings.Contains(buyer, `"=HYPERLINK`) || !strings.Contains(buyer, `'=HYPERLINK`) {
		t.Errorf("a typed make went into the file as a formula:\n%s", buyer)
	}
	seen := get(t, signIn(t, ts, salesEmail), ts.URL+"/cars/stock.csv", http.StatusOK)
	if strings.Contains(seen, "purchase") || strings.Contains(seen, "8543210") || strings.Contains(seen, "stock_value") {
		t.Errorf("the salesperson's file holds a figure:\n%s", seen)
	}
	if status, _ := getBody(t, signIn(t, ts, techEmail), ts.URL+"/cars/stock.csv"); status != http.StatusForbidden {
		t.Errorf("a technician's file answered %d, want 403", status)
	}
	if narrowed := get(t, signIn(t, ts, buyerEmail), ts.URL+"/cars/stock.csv?bucket=31-60", http.StatusOK); strings.Count(narrowed, "\n") != 1 {
		t.Errorf("a car 0 days in stock in the 31-60 file:\n%s", narrowed)
	}

	form := url.Values{"lines": {"5, 10"}}
	if status := postStatus(t, signIn(t, ts, salesEmail), ts.URL+"/cars/stock/ageing", form); status != http.StatusForbidden {
		t.Errorf("a salesperson set the ageing lines: %d", status)
	}
	if status := postStatus(t, signIn(t, ts, buyerEmail), ts.URL+"/cars/stock/ageing", form); status != http.StatusForbidden {
		t.Errorf("a buyer set the ageing lines: %d", status)
	}
	if status := postStatus(t, signIn(t, ts, ownerEmail), ts.URL+"/cars/stock/ageing", url.Values{"lines": {"10, ten"}}); status != http.StatusBadRequest {
		t.Errorf("lines that are not numbers: %d", status)
	}
	if status := postStatus(t, signIn(t, ts, ownerEmail), ts.URL+"/cars/stock/ageing", form); status != http.StatusSeeOther {
		t.Errorf("the owner setting the lines: %d", status)
	}
	if page := get(t, signIn(t, ts, buyerEmail), ts.URL+"/cars/stock", http.StatusOK); !strings.Contains(page, `value="6-10"`) {
		t.Errorf("the page after the lines were set:\n%.600s", page)
	}
}

// A car's reconditioning plan on its page and the pipeline (#236): started
// with a button, a step moved from the car's page, the car in the pipeline
// in the step it stands in. The price agreed for a step is on the page for
// the buyer and nowhere in what the salesperson is sent.
func TestACarIsGotReadyFromItsPageAndShowsInThePipeline(t *testing.T) {
	ts, pool := testServer(t)
	owner := dealerShop(t, pool)
	ctx := context.Background()
	seller, err := workshop.CreateParty(ctx, pool, owner, workshop.NewParty{Kind: "private", Name: "Sam Säljare", Role: workshop.PartySeller})
	if err != nil {
		t.Fatal(err)
	}
	p, err := workshop.RecordPurchase(ctx, pool, owner, workshop.NewPurchase{VehicleID: vehicleA, Reason: workshop.StockFromPurchase,
		SellerPartyID: seller, PurchasedOn: time.Now(), PriceMinor: 8_000_000, SellerType: workshop.SellerPrivate})
	if err != nil {
		t.Fatal(err)
	}
	base := ts.URL + "/cars/stock/" + p.StockUnitID
	sales, buyer := signIn(t, ts, salesEmail), signIn(t, ts, buyerEmail)
	if page := get(t, sales, base, http.StatusOK); !strings.Contains(page, "Start a plan") {
		t.Fatalf("the car's page offers no plan:\n%s", visibleText(page))
	}
	if body := get(t, sales, ts.URL+"/cars/pipeline", http.StatusOK); strings.Contains(body, "Intake check") {
		t.Errorf("a car with no plan in the pipeline:\n%s", visibleText(body))
	}
	if status := postStatus(t, sales, base+"/recon/start", url.Values{}); status != http.StatusSeeOther {
		t.Fatalf("starting the plan answered %d", status)
	}
	if status := postStatus(t, sales, base+"/recon/start", url.Values{}); status != http.StatusBadRequest {
		t.Errorf("a second plan answered %d", status)
	}
	plan, _ := workshop.ReconPlanOf(ctx, pool, owner, p.StockUnitID)
	if len(plan.Steps) != 5 {
		t.Fatalf("the plan: %+v", plan.Steps)
	}
	if status := postStatus(t, sales, base+"/recon/move", url.Values{"step": {plan.Steps[0].ID}, "move": {"started"}}); status != http.StatusSeeOther {
		t.Errorf("starting a step answered %d", status)
	}
	if status := postStatus(t, sales, base+"/recon/move", url.Values{"step": {plan.Steps[0].ID}, "move": {"reopened"}}); status != http.StatusBadRequest {
		t.Errorf("a move that does not follow answered %d", status)
	}
	// A price: the buyer may state one, the salesperson may not.
	step := url.Values{"step_name": {"Lackering"}, "kind": {"outside"}, "owner": {"Lackaren AB"}, "price": {"4 500,50"}}
	if status := postStatus(t, sales, base+"/recon/add", step); status != http.StatusForbidden {
		t.Errorf("a salesperson stating a price answered %d", status)
	}
	if status := postStatus(t, buyer, base+"/recon/add", step); status != http.StatusSeeOther {
		t.Errorf("the buyer adding a step answered %d", status)
	}
	if page := visibleText(get(t, buyer, base, http.StatusOK)); !strings.Contains(page, "Lackering") || !strings.Contains(page, "Lackaren AB") || !strings.Contains(page, "4,500.50") {
		t.Errorf("the buyer's plan:\n%s", page)
	}
	seen := get(t, sales, base, http.StatusOK)
	if !strings.Contains(seen, "Lackering") || strings.Contains(seen, "4,500") || strings.Contains(seen, "Agreed") {
		t.Errorf("the salesperson's plan:\n%s", visibleText(seen))
	}
	pipe := visibleText(get(t, sales, ts.URL+"/cars/pipeline", http.StatusOK))
	if !strings.Contains(pipe, "Intake check") || !strings.Contains(pipe, "0 of 6 steps done") {
		t.Errorf("the pipeline:\n%s", pipe)
	}
	for _, path := range []string{"/cars/pipeline"} {
		if status, _ := getBody(t, signIn(t, ts, techEmail), ts.URL+path); status != http.StatusForbidden {
			t.Errorf("a technician's %s answered %d", path, status)
		}
	}
	if status := postStatus(t, signIn(t, ts, techEmail), base+"/recon/start", url.Values{}); status != http.StatusForbidden {
		t.Errorf("a technician starting a plan answered %d", status)
	}
}

// A supplier the car is with gets a link to the one step: they see the car and
// the step, nothing the shop pays or knows, and can say it is done. A link
// that is wrong, closed by a newer one or for a step done in the shop opens
// nothing, and answers the same way for each.
func TestASupplierSaysAStepIsDoneOnItsLink(t *testing.T) {
	ts, pool := testServer(t)
	owner := dealerShop(t, pool)
	ctx := context.Background()
	seller, err := workshop.CreateParty(ctx, pool, owner, workshop.NewParty{Kind: "private", Name: "Sam Säljare", Role: workshop.PartySeller})
	if err != nil {
		t.Fatal(err)
	}
	p, err := workshop.RecordPurchase(ctx, pool, owner, workshop.NewPurchase{VehicleID: vehicleA, Reason: workshop.StockFromPurchase,
		SellerPartyID: seller, PurchasedOn: time.Now(), PriceMinor: 8_000_000, SellerType: workshop.SellerPrivate})
	if err != nil {
		t.Fatal(err)
	}
	if err := workshop.StartReconPlan(ctx, pool, owner, p.StockUnitID); err != nil {
		t.Fatal(err)
	}
	price := int64(450_050)
	outside, err := workshop.AddReconStep(ctx, pool, owner, p.StockUnitID, workshop.NewReconStep{
		Name: "Lackering", Kind: workshop.ReconOutside, Owner: "Lackaren AB", AgreedPriceMinor: &price})
	if err != nil {
		t.Fatal(err)
	}
	plan, _ := workshop.ReconPlanOf(ctx, pool, owner, p.StockUnitID)
	inHouse := plan.Steps[0].ID

	base := ts.URL + "/cars/stock/" + p.StockUnitID
	buyer := signIn(t, ts, buyerEmail)
	makeLink := func(c *http.Client, step string) (int, string) {
		req, _ := http.NewRequest(http.MethodPost, base+"/recon/link", strings.NewReader(url.Values{"step": {step}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", ts.URL)
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if status, _ := makeLink(signIn(t, ts, techEmail), outside); status != http.StatusForbidden {
		t.Errorf("a technician making a link answered %d", status)
	}
	if status, _ := makeLink(buyer, inHouse); status != http.StatusBadRequest {
		t.Errorf("a link for a step done in the shop answered %d", status)
	}
	status, page := makeLink(buyer, outside)
	if status != http.StatusOK {
		t.Fatalf("making the link answered %d:\n%s", status, visibleText(page))
	}
	m := regexp.MustCompile(`/s/([A-Za-z0-9_-]{43})`).FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("the page shows no link:\n%s", page)
	}
	token := m[1]
	if again := get(t, buyer, base, http.StatusOK); strings.Contains(again, token) {
		t.Error("the link is shown again after it was made")
	}

	stranger := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	seen := visibleText(get(t, stranger, ts.URL+"/s/"+token, http.StatusOK))
	if !strings.Contains(seen, "Lackering") || !strings.Contains(seen, "The workshop has not started this step yet.") {
		t.Errorf("the supplier's page:\n%s", seen)
	}
	for _, leak := range []string{"4,500", "450050", "Sam Säljare", "80,000", "Agreed"} {
		if strings.Contains(seen, leak) {
			t.Errorf("the supplier is shown %q:\n%s", leak, seen)
		}
	}
	done := func(tok string) int { return postStatus(t, stranger, ts.URL+"/s/"+tok+"/done", url.Values{}) }
	// Not started: nothing to finish, and the shop's plan is untouched.
	done(token)
	if st := stateOf(t, pool, owner, p.StockUnitID, outside); st != workshop.ReconWaiting {
		t.Fatalf("a step not started was moved to %s", st)
	}
	if err := workshop.MoveReconStep(ctx, pool, owner, outside, workshop.ReconStart, ""); err != nil {
		t.Fatal(err)
	}
	if page := visibleText(get(t, stranger, ts.URL+"/s/"+token, http.StatusOK)); !strings.Contains(page, "It is done") {
		t.Errorf("no button while the car is with them:\n%s", page)
	}
	if got := done("not-a-token-" + token[12:]); got != http.StatusNotFound {
		t.Errorf("a wrong token answered %d", got)
	}
	if got := done(token); got != http.StatusSeeOther {
		t.Fatalf("saying it is done answered %d", got)
	}
	if st := stateOf(t, pool, owner, p.StockUnitID, outside); st != workshop.ReconDone {
		t.Errorf("the step is %s", st)
	}
	var byNobody int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM recon_step_events WHERE step_id = $1 AND kind = 'done' AND by_user IS NULL`, outside).Scan(&byNobody); err != nil || byNobody != 1 {
		t.Errorf("events by the supplier: %d, %v", byNobody, err)
	}
	// Twice: refused, not a second row.
	done(token)
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM recon_step_events WHERE step_id = $1 AND kind = 'done'`, outside).Scan(&byNobody)
	if byNobody != 1 {
		t.Errorf("%d done events after a double click", byNobody)
	}

	// A newer link closes the older.
	_ = workshop.MoveReconStep(ctx, pool, owner, outside, workshop.ReconReopen, "")
	_, page2 := makeLink(buyer, outside)
	m2 := regexp.MustCompile(`/s/([A-Za-z0-9_-]{43})`).FindStringSubmatch(page2)
	if m2 == nil || m2[1] == token {
		t.Fatal("no new link")
	}
	if status, _ := getBody(t, stranger, ts.URL+"/s/"+token); status != http.StatusNotFound {
		t.Errorf("a closed link answered %d", status)
	}
	if status, _ := getBody(t, stranger, ts.URL+"/s/"+m2[1]); status != http.StatusOK {
		t.Errorf("the new link answered %d", status)
	}
	if got := done(token); got != http.StatusNotFound {
		t.Errorf("a closed link accepted a move: %d", got)
	}
}

func stateOf(t *testing.T, pool *pgxpool.Pool, scope access.Scope, unit, step string) string {
	t.Helper()
	plan, err := workshop.ReconPlanOf(context.Background(), pool, scope, unit)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range plan.Steps {
		if s.ID == step {
			return s.State
		}
	}
	t.Fatalf("no step %s", step)
	return ""
}

// The buyer enters what a finished step cost from the car's page, and the plan
// shows it beside what was agreed; the salesperson sees neither figure.
func TestWhatAStepCostIsEnteredFromTheCarsPage(t *testing.T) {
	ts, pool := testServer(t)
	owner := dealerShop(t, pool)
	ctx := context.Background()
	seller, _ := workshop.CreateParty(ctx, pool, owner, workshop.NewParty{Kind: "private", Name: "Sam Säljare", Role: workshop.PartySeller})
	p, err := workshop.RecordPurchase(ctx, pool, owner, workshop.NewPurchase{VehicleID: vehicleA, Reason: workshop.StockFromPurchase,
		SellerPartyID: seller, PurchasedOn: time.Now(), PriceMinor: 8_000_000, SellerType: workshop.SellerPrivate})
	if err != nil {
		t.Fatal(err)
	}
	price := int64(450_050)
	step, err := workshop.AddReconStep(ctx, pool, owner, p.StockUnitID, workshop.NewReconStep{Name: "Lackering", Kind: workshop.ReconOutside, AgreedPriceMinor: &price})
	if err != nil {
		t.Fatal(err)
	}
	for _, how := range []string{workshop.ReconStart, workshop.ReconFinish} {
		if err := workshop.MoveReconStep(ctx, pool, owner, step, how, ""); err != nil {
			t.Fatal(err)
		}
	}
	base := ts.URL + "/cars/stock/" + p.StockUnitID
	buyer, sales := signIn(t, ts, buyerEmail), signIn(t, ts, salesEmail)
	form := url.Values{"step": {step}, "net": {"4 800,00"}, "rate": {"25"}, "incurred_on": {time.Now().Format(time.DateOnly)}, "ref": {"F-17"}}
	if status := postStatus(t, sales, base+"/recon/cost", form); status != http.StatusForbidden {
		t.Errorf("a salesperson entering a cost answered %d", status)
	}
	if status := postStatus(t, buyer, base+"/recon/cost", url.Values{"step": {step}, "net": {"x"}}); status != http.StatusBadRequest {
		t.Errorf("a cost that is not a number answered %d", status)
	}
	if status := postStatus(t, buyer, base+"/recon/cost", form); status != http.StatusSeeOther {
		t.Fatalf("entering the cost answered %d", status)
	}
	page := visibleText(get(t, buyer, base, http.StatusOK))
	if !strings.Contains(page, "Agreed") || !strings.Contains(page, "Cost SEK\u00a04,800.00") {
		t.Errorf("the buyer's plan:\n%s", page)
	}
	if seen := visibleText(get(t, sales, base, http.StatusOK)); strings.Contains(seen, "4,800") || strings.Contains(seen, "Cost 4") {
		t.Errorf("the salesperson sees what it cost:\n%s", seen)
	}
	stats := visibleText(get(t, buyer, ts.URL+"/cars/pipeline", http.StatusOK))
	if !strings.Contains(stats, "How long the steps take") || !strings.Contains(stats, "Lackering") || !strings.Contains(stats, "Cost SEK\u00a04,800.00") {
		t.Errorf("the buyer's statistics:\n%s", stats)
	}
	if seen := visibleText(get(t, sales, ts.URL+"/cars/pipeline", http.StatusOK)); !strings.Contains(seen, "How long the steps take") || strings.Contains(seen, "4,800") || strings.Contains(seen, "4,500") {
		t.Errorf("the salesperson's statistics:\n%s", seen)
	}
}

// The owner says how many days a car may stand in one step, from the
// pipeline's page; nobody else is offered the form or may send it.
func TestTheOwnerSetsHowLongACarMayStandInAStepFromThePipeline(t *testing.T) {
	ts, pool := testServer(t)
	dealerShop(t, pool)
	owner, sales := signIn(t, ts, ownerEmail), signIn(t, ts, salesEmail)
	if page := get(t, owner, ts.URL+"/cars/pipeline", http.StatusOK); !strings.Contains(page, "Days a car may stand in one step") || !strings.Contains(page, `value="5"`) {
		t.Errorf("the owner's pipeline has no form with the default:\n%s", visibleText(page))
	}
	if page := get(t, sales, ts.URL+"/cars/pipeline", http.StatusOK); strings.Contains(page, "Days a car may stand in one step") {
		t.Error("a salesperson is offered the form")
	}
	if status := postStatus(t, sales, ts.URL+"/cars/pipeline/stall", url.Values{"days": {"2"}}); status != http.StatusForbidden {
		t.Errorf("a salesperson setting the days answered %d", status)
	}
	for _, bad := range []string{"0", "x", "400"} {
		if status := postStatus(t, owner, ts.URL+"/cars/pipeline/stall", url.Values{"days": {bad}}); status != http.StatusBadRequest {
			t.Errorf("%q days answered %d", bad, status)
		}
	}
	if status := postStatus(t, owner, ts.URL+"/cars/pipeline/stall", url.Values{"days": {"2"}}); status != http.StatusSeeOther {
		t.Fatalf("setting the days answered %d", status)
	}
	if page := get(t, owner, ts.URL+"/cars/pipeline", http.StatusOK); !strings.Contains(page, `value="2"`) {
		t.Errorf("the form does not show the days in force:\n%s", visibleText(page))
	}
}

// A vehicle with a long story shows a page of it, and a link to what came
// before; that page shows the rest, says it is not the newest and offers the
// way back. A technician, told nothing from outside the workshop, is shown
// no story at all, and a moment that cannot be read gives the newest.
func TestALongVehicleStoryIsShownAPageAtATime(t *testing.T) {
	ts, pool := testServer(t)
	dealerShop(t, pool)
	seedShop(t, pool, shopA, []string{
		`INSERT INTO resources (id, shop_id, kind, vehicle_id) VALUES ('aaaaaaaa-0000-0000-0000-0000000005d1','` + shopA + `','vehicle','` + vehicleA + `')`,
		`INSERT INTO stock_units (shop_id, vehicle_id, resource_id, reason) VALUES ('` + shopA + `','` + vehicleA + `','aaaaaaaa-0000-0000-0000-0000000005d1','defleet')`,
		`INSERT INTO odometer_readings (shop_id, vehicle_id, km, read_at, source)
		 SELECT '` + shopA + `','` + vehicleA + `', 500000 + n, now() - make_interval(days => 400 - n), 'manual' FROM generate_series(1, 70) n`,
	})
	const reading = "Odometer read: "
	owner := signIn(t, ts, ownerEmail)
	first := get(t, owner, ts.URL+"/vehicles/"+vehicleA, http.StatusOK)
	m := regexp.MustCompile(`href="(\?before=[^"#]+)#story"`).FindStringSubmatch(first)
	if m == nil {
		t.Fatal("the first page of a long story has no link to what came before")
	}
	if strings.Contains(first, "Back to the newest") {
		t.Error("the newest page offers the way back to itself")
	}
	second := get(t, owner, ts.URL+"/vehicles/"+vehicleA+html.UnescapeString(m[1]), http.StatusOK)
	if !strings.Contains(second, "Back to the newest") || strings.Contains(second, "?before=") {
		t.Error("the last page does not say it is further back, or offers a page before it")
	}
	// 500 070 is the newest reading and 500 001 the oldest.
	if !strings.Contains(first, "500 070") || strings.Contains(first, "500 001") ||
		!strings.Contains(second, "500 001") || strings.Contains(second, "500 070") {
		t.Error("the newest reading is not on the first page alone, or the oldest not on the last alone")
	}
	if a, b := strings.Count(first, reading), strings.Count(second, reading); a < 40 || b == 0 || a+b != 70 {
		t.Errorf("the pages hold %d and %d readings of 70, each to be on one of them", a, b)
	}
	if page := get(t, owner, ts.URL+"/vehicles/"+vehicleA+"?before=yesterday", http.StatusOK); !strings.Contains(page, "500 070") {
		t.Error("a moment that cannot be read did not give the newest page")
	}
	tech := signIn(t, ts, techEmail)
	if page := get(t, tech, ts.URL+"/vehicles/"+vehicleA, http.StatusOK); strings.Contains(page, "What has happened to it") || strings.Contains(page, "?before=") {
		t.Error("a technician is shown a story across modules")
	}
}
