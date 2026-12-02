package server

import (
	"encoding/csv"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/RedaEkengren/FreeSMS/internal/access"
	"github.com/RedaEkengren/FreeSMS/internal/vehicledata"
	"github.com/RedaEkengren/FreeSMS/internal/workshop"
)

// Car sales' pages (M7). Each reads through the operation that checks the
// role and the module; the page decides nothing about who may see what.

// dealerData is what a car-sales page shows beyond the common page: one
// field on pageData, so the pages of each module keep to their own.
type dealerData struct {
	Stock workshop.StockList
	// The statuses to filter the stock list by, and the lines it is aged by.
	Statuses []workshop.StockStatus
	Lines    string
	// The cars being made ready, by the step each stands in (#236).
	Pipeline  []workshop.PipelineRow
	StepStats []workshop.StepStat
	StallDays int
	// Trade-ins waiting to be received or credited, for whoever buys cars.
	TradeIns []workshop.ExpectedTradeIn
	// What the cars sold in a period earned (#182), and the period.
	Results     workshop.Results
	Calculation workshop.Calculation
	Result      workshop.CalculationResult
	Vehicle     workshop.Vehicle
	// The dealer plates and their uses (#171).
	Sign      *workshop.PriceSign
	Plates    []workshop.DealerPlate
	PlateUses []workshop.PlateUse
	Licences  []workshop.DealerLicence
	// What was typed, given back when it was refused.
	Form map[string]string
	// The request's own key, so a form sent twice buys the car once.
	Key string
}

// PurchaseReasons are the ways a car comes into stock by being bought.
func (dealerData) PurchaseReasons() []string {
	return []string{workshop.StockFromPurchase, workshop.StockFromTradeIn, workshop.StockFromRepurchase}
}

// ReasonLabel is a way into stock in words, a catalogue key.
func (dealerData) ReasonLabel(reason string) string {
	return workshop.StockUnit{Reason: reason}.ReasonLabel()
}

// SellerTypes are the kinds of seller a form offers.
func (dealerData) SellerTypes() []string { return workshop.SellerTypes }

// SellerTypeLabel is a kind of seller in words, a catalogue key.
func (dealerData) SellerTypeLabel(t string) string { return workshop.SellerTypeLabel(t) }

// CostKinds are the kinds of cost a form offers.
func (dealerData) CostKinds() []string { return workshop.CostKinds }

// CostKindLabel is a kind of cost in words, a catalogue key.
func (dealerData) CostKindLabel(k string) string { return workshop.CostKindLabel(k) }

// Field is what the form holds for name: what was typed, or else what the
// calculation says.
func (d dealerData) Field(name string) string {
	if v, ok := d.Form[name]; ok {
		return v
	}
	in := d.Calculation.Input
	switch name {
	case "sale":
		if in.ExpectedSaleGrossMinor != nil {
			return plainAmount(*in.ExpectedSaleGrossMinor)
		}
	case "days":
		if in.ExpectedStockDays != 0 {
			return strconv.Itoa(in.ExpectedStockDays)
		}
	case "per_day":
		if in.HoldingPerDayMinor != 0 {
			return plainAmount(in.HoldingPerDayMinor)
		}
	case "margin":
		if in.TargetMarginMinor != nil {
			return plainAmount(*in.TargetMarginMinor)
		}
		if in.TargetMarginBasis != nil {
			// Basis points are a percentage with two decimals.
			return plainAmount(int64(*in.TargetMarginBasis)) + " %"
		}
	case "seller_type":
		return in.SellerType
	case "note":
		return in.Note
	default:
		if kind, ok := strings.CutPrefix(name, "cost_"); ok {
			var sum int64
			found := false
			for _, c := range in.Costs {
				if c.Kind == kind {
					sum, found = sum+c.NetMinor, true
				}
			}
			if found {
				return plainAmount(sum)
			}
		}
	}
	return ""
}

// plainAmount is an amount as a form field holds it: digits, and a decimal
// comma when there are öre.
func plainAmount(minor int64) string {
	sign := ""
	if minor < 0 {
		sign, minor = "-", -minor
	}
	s := strconv.FormatInt(minor/100, 10)
	if ore := minor % 100; ore != 0 {
		s += "," + strconv.FormatInt(100+ore, 10)[1:]
	}
	return sign + s
}

// calculationForm reads a calculation as typed: amounts in kronor, the
// margin as an amount or, ending in %, a share of the sale price.
func calculationForm(r *http.Request) (workshop.CalculationInput, map[string]string, error) {
	form := map[string]string{}
	for _, k := range []string{"sale", "days", "per_day", "margin", "seller_type", "note", "registration", "vin"} {
		form[k] = r.FormValue(k)
	}
	// A sentence the page shows, translated (Sentence); named bad so the
	// catalogue test finds it.
	bad := func(msg string) error { return errors.New(msg) }
	in := workshop.CalculationInput{SellerType: r.FormValue("seller_type"), Note: r.FormValue("note")}
	if v := strings.TrimSpace(form["sale"]); v != "" {
		n, err := parseMinorUnits(v)
		if err != nil {
			return in, form, bad("The sale price expected is not a number.")
		}
		in.ExpectedSaleGrossMinor = &n
	}
	for _, k := range workshop.CostKinds {
		v := r.FormValue("cost_" + k)
		form["cost_"+k] = v
		if strings.TrimSpace(v) == "" {
			continue
		}
		n, err := parseMinorUnits(v)
		if err != nil {
			return in, form, bad("A cost is not a number.")
		}
		in.Costs = append(in.Costs, workshop.CalculationCost{Kind: k, NetMinor: n})
	}
	if v := strings.TrimSpace(form["days"]); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return in, form, bad("The days in stock are a whole number.")
		}
		in.ExpectedStockDays = n
	}
	if v := strings.TrimSpace(form["per_day"]); v != "" {
		n, err := parseMinorUnits(v)
		if err != nil {
			return in, form, bad("The cost of a day in stock is not a number.")
		}
		in.HoldingPerDayMinor = n
	}
	if v := strings.TrimSpace(form["margin"]); v != "" {
		if share, ok := strings.CutSuffix(v, "%"); ok {
			n, err := parseMinorSigned(share)
			if err != nil {
				return in, form, bad("The margin wanted is not a number.")
			}
			basis := int(n)
			in.TargetMarginBasis = &basis
		} else {
			n, err := parseMinorSigned(v)
			if err != nil {
				return in, form, bad("The margin wanted is not a number.")
			}
			in.TargetMarginMinor = &n
		}
	}
	return in, form, nil
}

// handleCalculationForm is a new calculation: the car, by its plate or its
// chassis number, and what the buyer expects.
func (s *Server) handleCalculationForm(w http.ResponseWriter, r *http.Request) {
	session := sessionFrom(r.Context())
	if !session.Scope.Role.SeesPurchasePrice() {
		s.renderError(w, r, http.StatusForbidden, "Not for your role", "What a car may be bought for is the buyer's.")
		return
	}
	s.render(w, r, http.StatusOK, "carcalc", pageData{Title: "Before the bid", Session: session,
		Dealer: &dealerData{Form: map[string]string{"registration": r.URL.Query().Get("registration")}}})
}

// handleSaveCalculation saves a calculation: a new one for the car typed,
// or the next version of the one it was edited from.
func (s *Server) handleSaveCalculation(w http.ResponseWriter, r *http.Request) {
	session := sessionFrom(r.Context())
	in, form, err := calculationForm(r)
	data := &dealerData{Form: form}
	calculation := r.FormValue("calculation")
	// Refused, an edit comes back as the version it was made from, so it
	// stays an edit of that calculation, with what was typed in the form.
	refuse := func(msg string) {
		if calculation != "" && data.Calculation.ID == "" {
			data.Calculation, _ = workshop.CalculationByID(r.Context(), s.pool, session.Scope, r.FormValue("from"))
			data.Result = data.Calculation.Result()
		}
		s.render(w, r, http.StatusBadRequest, "carcalc", pageData{Title: "Before the bid", Session: session, Dealer: data, Error: msg})
	}
	if err != nil {
		refuse(err.Error())
		return
	}
	version, _ := strconv.Atoi(r.FormValue("version"))
	vehicleID := r.FormValue("vehicle")
	if calculation == "" {
		vehicleID, err = workshop.CarForPurchase(r.Context(), s.pool, session.Scope, workshop.CarToBuy{
			Registration: form["registration"], VIN: form["vin"]})
		if errors.Is(err, workshop.ErrInvalid) {
			refuse(trimInvalid(err))
			return
		}
		if s.handoverError(w, r, err) {
			return
		}
	}
	saved, err := workshop.SaveCalculation(r.Context(), s.pool, session.Scope, vehicleID, calculation, version, in)
	if errors.Is(err, workshop.ErrInvalid) {
		refuse(trimInvalid(err))
		return
	}
	if s.handoverError(w, r, err) {
		return
	}
	s.submitted(w, r)
	http.Redirect(w, r, "/cars/calculations/"+saved.ID, http.StatusSeeOther)
}

// handleCalculation is one version of a calculation, what it comes to, and
// the form to edit it into the next.
func (s *Server) handleCalculation(w http.ResponseWriter, r *http.Request) {
	session := sessionFrom(r.Context())
	c, err := workshop.CalculationByID(r.Context(), s.pool, session.Scope, r.PathValue("id"))
	if s.handoverError(w, r, err) {
		return
	}
	v, err := workshop.VehicleByID(r.Context(), s.pool, session.Scope, c.VehicleID)
	if err != nil {
		s.log.Error("read vehicle", "error", err)
	}
	s.render(w, r, http.StatusOK, "carcalc", pageData{Title: "Before the bid", Session: session,
		Dealer: &dealerData{Calculation: c, Result: c.Result(), Vehicle: v}})
}

// handleAcceptCalculation records the bid made on a version.
func (s *Server) handleAcceptCalculation(w http.ResponseWriter, r *http.Request) {
	session := sessionFrom(r.Context())
	bid, err := parseMinorUnits(r.FormValue("bid"))
	if err != nil || strings.TrimSpace(r.FormValue("bid")) == "" {
		s.renderError(w, r, http.StatusBadRequest, "Not recorded", "Say what was bid, as a number.")
		return
	}
	id := r.PathValue("id")
	_, err = workshop.AcceptCalculation(r.Context(), s.pool, session.Scope, id, bid)
	if errors.Is(err, workshop.ErrInvalid) {
		s.renderError(w, r, http.StatusBadRequest, "Not recorded", trimInvalid(err))
		return
	}
	if s.handoverError(w, r, err) {
		return
	}
	s.submitted(w, r)
	http.Redirect(w, r, "/cars/calculations/"+id, http.StatusSeeOther)
}

// stockFilter reads the list's filter from the query: a bucket, a status
// and an order. What is not one of those is ignored, as a link from an old
// page would be.
func stockFilter(r *http.Request, buckets []string) workshop.StockFilter {
	f := workshop.StockFilter{}
	if sp := r.URL.Query().Get("salesperson"); len(sp) == 36 {
		f.SalespersonID = sp
	}
	if b := r.URL.Query().Get("bucket"); slices.Contains(buckets, b) {
		f.Bucket = b
	}
	if st := workshop.StockStatus(r.URL.Query().Get("status")); slices.Contains(workshop.StockStatuses, st) {
		f.Status = st
	}
	if o := r.URL.Query().Get("sort"); o == "days_for_sale" || o == "registration" {
		f.SortBy = o
	}
	return f
}

// readStock reads the list for a request: the buckets first, then the list
// narrowed by what the query names.
func (s *Server) readStock(r *http.Request, scope access.Scope) (workshop.StockList, workshop.StockFilter, []int, error) {
	lines, buckets, err := workshop.StockAgeingOf(r.Context(), s.pool, scope)
	if err != nil {
		return workshop.StockList{}, workshop.StockFilter{}, nil, err
	}
	f := stockFilter(r, buckets)
	list, err := workshop.StockFiltered(r.Context(), s.pool, scope, f)
	return list, f, lines, err
}

// handleCarStock is the stock list (#168): every car in stock, longest there
// first, and for whoever may see it what each has cost. Narrowed by ageing
// bucket and status, and ordered, by the query.
func (s *Server) handleCarStock(w http.ResponseWriter, r *http.Request) {
	session := sessionFrom(r.Context())
	list, f, lines, err := s.readStock(r, session.Scope)
	if s.handoverError(w, r, err) {
		return
	}
	d := &dealerData{Stock: list, Statuses: workshop.StockStatuses,
		Form: map[string]string{"bucket": f.Bucket, "status": string(f.Status), "sort": f.SortBy, "salesperson": f.SalespersonID}}
	days := make([]string, len(lines))
	for i, l := range lines {
		days[i] = strconv.Itoa(l)
	}
	d.Lines = strings.Join(days, ", ")
	if session.Scope.Role.BuysVehicles() {
		if d.TradeIns, err = workshop.ExpectedTradeIns(r.Context(), s.pool, session.Scope); err != nil {
			s.log.Error("read expected trade-ins", "error", err)
		}
	}
	s.render(w, r, http.StatusOK, "carstock", pageData{Title: "Cars in stock", Session: session, Dealer: d})
}

// handleCarStockCSV is the list as a spreadsheet: the rows the page shows,
// narrowed the same way, and the figures only for whoever the page shows
// them to -- a role that may not see what a car cost is not handed the
// columns, not handed empty ones.
func (s *Server) handleCarStockCSV(w http.ResponseWriter, r *http.Request) {
	session := sessionFrom(r.Context())
	list, _, _, err := s.readStock(r, session.Scope)
	if s.handoverError(w, r, err) {
		return
	}
	header := []string{"registration", "vin", "make", "model", "model_year", "odometer_km", "status", "days_in_stock",
		"days_for_sale", "ageing", "consignment"}
	figures := list.TotalValueMinor != nil
	if figures {
		header = append(header, "purchase_price", "costs", "stock_value")
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="stock.csv"`)
	out := csv.NewWriter(w)
	_ = out.Write(header)
	minor := func(v *int64) string {
		if v == nil {
			return ""
		}
		return strconv.FormatInt(*v, 10)
	}
	for _, c := range list.Rows {
		year, km, forSale := "", "", ""
		if c.ModelYear != nil {
			year = strconv.Itoa(*c.ModelYear)
		}
		if c.OdometerKm != nil {
			km = strconv.FormatInt(*c.OdometerKm, 10)
		}
		if c.DaysForSale != nil {
			forSale = strconv.Itoa(*c.DaysForSale)
		}
		row := []string{c.Registration, c.VIN, c.Make, c.Model, year, km, string(c.Status), strconv.Itoa(c.DaysInStock),
			forSale, c.Ageing(), strconv.FormatBool(c.Consigned())}
		if figures {
			purchase, costs := "", ""
			if c.Figures != nil {
				purchase, costs = minor(c.Figures.PurchaseMinor), strconv.FormatInt(c.Figures.CostsMinor, 10)
			}
			row = append(row, purchase, costs, minor(c.ValueMinor()))
		}
		for i := range row {
			row[i] = workshop.SpreadsheetCell(row[i])
		}
		_ = out.Write(row)
	}
	out.Flush()
}

// handleStockAgeing sets the days at which a car moves to the next bucket.
func (s *Server) handleStockAgeing(w http.ResponseWriter, r *http.Request) {
	session := sessionFrom(r.Context())
	var lines []int
	for _, f := range strings.FieldsFunc(r.FormValue("lines"), func(c rune) bool { return c == ',' || c == ' ' || c == ';' }) {
		n, err := strconv.Atoi(f)
		if err != nil {
			s.renderError(w, r, http.StatusBadRequest, "Not saved", "The ageing lines are one to six numbers of days, each more than the one before, at most ten years.")
			return
		}
		lines = append(lines, n)
	}
	err := workshop.SetStockAgeing(r.Context(), s.pool, session.Scope, lines)
	if errors.Is(err, workshop.ErrInvalid) {
		s.renderError(w, r, http.StatusBadRequest, "Not saved", trimInvalid(err))
		return
	}
	if s.handoverError(w, r, err) {
		return
	}
	s.submitted(w, r)
	http.Redirect(w, r, "/cars/stock", http.StatusSeeOther)
}

// handleReceiveTradeIn records a trade-in handed over, and credits it if
// its checks have passed.
func (s *Server) handleReceiveTradeIn(w http.ResponseWriter, r *http.Request) {
	session := sessionFrom(r.Context())
	day, err := time.ParseInLocation(time.DateOnly, r.FormValue("received_on"), s.shopLocation(r))
	if err != nil {
		s.renderError(w, r, http.StatusBadRequest, "Not recorded", "Say the day it was handed over.")
		return
	}
	if _, err := workshop.ReceiveTradeIn(r.Context(), s.pool, session.Scope, r.PathValue("sale"), r.FormValue("key"), day); errors.Is(err, workshop.ErrInvalid) {
		s.renderError(w, r, http.StatusBadRequest, "Not recorded", trimInvalid(err))
		return
	} else if s.handoverError(w, r, err) {
		return
	}
	s.submitted(w, r)
	http.Redirect(w, r, "/cars/stock", http.StatusSeeOther)
}

// handleCreditTradeIn credits a received trade-in whose checks have passed.
func (s *Server) handleCreditTradeIn(w http.ResponseWriter, r *http.Request) {
	session := sessionFrom(r.Context())
	credited, err := workshop.CreditTradeIn(r.Context(), s.pool, session.Scope, r.PathValue("sale"), r.FormValue("key"))
	if errors.Is(err, workshop.ErrInvalid) {
		s.renderError(w, r, http.StatusBadRequest, "Not recorded", trimInvalid(err))
		return
	} else if s.handoverError(w, r, err) {
		return
	}
	if !credited {
		s.renderError(w, r, http.StatusBadRequest, "Not credited yet", "The trade-in's checks before money leaves have not all passed; record them on the car's page.")
		return
	}
	s.submitted(w, r)
	http.Redirect(w, r, "/cars/stock", http.StatusSeeOther)
}

// handleBuyCarForm is the form a buyer records a car bought on: the car,
// who sold it and what kind of seller they are, when, the odometer and
// what was paid.
func (s *Server) handleBuyCarForm(w http.ResponseWriter, r *http.Request) {
	session := sessionFrom(r.Context())
	if !session.Scope.Role.BuysVehicles() {
		s.renderError(w, r, http.StatusForbidden, "Not for your role", "Buying a car is the buyer's.")
		return
	}
	s.render(w, r, http.StatusOK, "carbuy", pageData{Title: "Record a car bought", Session: session, CanLookUp: s.canLookUp(),
		Dealer: &dealerData{Key: newFormKey(), Form: map[string]string{
			"registration": r.URL.Query().Get("registration"), "reason": workshop.StockFromPurchase,
			"seller_kind": "private", "purchased_on": time.Now().In(s.shopLocation(r)).Format(time.DateOnly)}}})
}

// handleBuyCar records the purchase and opens the car's cycle in stock, the
// seller made with it when they are new.
func (s *Server) handleBuyCar(w http.ResponseWriter, r *http.Request) {
	session := sessionFrom(r.Context())
	form := map[string]string{}
	for _, k := range []string{"registration", "vin", "make", "model", "reason", "seller_kind", "seller_name", "seller_phone",
		"seller_email", "seller_org", "seller_type", "purchased_on", "odometer", "price", "note"} {
		form[k] = strings.TrimSpace(r.FormValue(k))
	}
	key := r.FormValue("key")
	refuse := func(msg string) {
		s.render(w, r, http.StatusBadRequest, "carbuy", pageData{Title: "Record a car bought", Session: session,
			CanLookUp: s.canLookUp(), Lookup: typedVehicle(form["vin"], form["make"], form["model"]),
			Dealer: &dealerData{Form: form, Key: key}, Error: msg})
	}
	if !session.Scope.Role.BuysVehicles() {
		s.renderError(w, r, http.StatusForbidden, "Not for your role", "Buying a car is the buyer's.")
		return
	}
	price, err := parseMinorUnits(form["price"])
	if err != nil || form["price"] == "" {
		refuse("Say what was paid, as a number.")
		return
	}
	day, err := time.ParseInLocation(time.DateOnly, form["purchased_on"], s.shopLocation(r))
	if err != nil {
		refuse("Say the day it was bought.")
		return
	}
	n := workshop.NewPurchase{Reason: form["reason"], PurchasedOn: day, PriceMinor: price, SellerType: form["seller_type"],
		Note: form["note"], Key: key,
		NewSeller: &workshop.NewParty{Kind: form["seller_kind"], Name: form["seller_name"], Phone: form["seller_phone"],
			Email: form["seller_email"], OrgNumber: form["seller_org"]}}
	if v := form["odometer"]; v != "" {
		km, err := strconv.ParseInt(strings.ReplaceAll(strings.ReplaceAll(v, " ", ""), "\u00a0", ""), 10, 64)
		if err != nil {
			refuse("The odometer is a whole number of kilometres.")
			return
		}
		n.OdometerKm = &km
	}
	n.VehicleID, err = workshop.CarForPurchase(r.Context(), s.pool, session.Scope, workshop.CarToBuy{
		Registration: form["registration"], VIN: form["vin"], Make: form["make"], Model: form["model"]})
	if errors.Is(err, workshop.ErrInvalid) {
		refuse(trimInvalid(err))
		return
	}
	if s.handoverError(w, r, err) {
		return
	}
	if _, err := workshop.RecordPurchase(r.Context(), s.pool, session.Scope, n); errors.Is(err, workshop.ErrInvalid) {
		refuse(trimInvalid(err))
		return
	} else if s.handoverError(w, r, err) {
		return
	}
	s.submitted(w, r)
	http.Redirect(w, r, "/cars/stock", http.StatusSeeOther)
}

// handleConsignForm is the form a buyer takes a car in on consignment on.
func (s *Server) handleConsignForm(w http.ResponseWriter, r *http.Request) {
	session := sessionFrom(r.Context())
	if !session.Scope.Role.BuysVehicles() {
		s.renderError(w, r, http.StatusForbidden, "Not for your role", "Taking a car in is the buyer's.")
		return
	}
	today := time.Now().In(s.shopLocation(r))
	s.render(w, r, http.StatusOK, "carconsign", pageData{Title: "Take a car in on consignment", Session: session,
		Dealer: &dealerData{Key: newFormKey(), Form: map[string]string{"model": workshop.ConsignOwnName, "principal_kind": "private",
			"insured_by": "principal", "starts_on": today.Format(time.DateOnly), "ends_on": today.AddDate(0, 2, 0).Format(time.DateOnly)}}})
}

// handleConsign takes the car in under the agreement typed.
func (s *Server) handleConsign(w http.ResponseWriter, r *http.Request) {
	session := sessionFrom(r.Context())
	form := map[string]string{}
	for _, k := range []string{"registration", "vin", "make", "model_name", "model", "principal_kind", "principal_name", "principal_phone",
		"principal_email", "seller_type", "minimum", "net", "commission", "commission_share", "costs", "insured_by", "starts_on",
		"ends_on", "terms"} {
		form[k] = strings.TrimSpace(r.FormValue(k))
	}
	key := r.FormValue("key")
	refuse := func(msg string) {
		s.render(w, r, http.StatusBadRequest, "carconsign", pageData{Title: "Take a car in on consignment", Session: session,
			Dealer: &dealerData{Form: form, Key: key}, Error: msg})
	}
	if !session.Scope.Role.BuysVehicles() {
		s.renderError(w, r, http.StatusForbidden, "Not for your role", "Taking a car in is the buyer's.")
		return
	}
	t := workshop.ConsignmentTerms{Model: form["model"], PrincipalCosts: form["costs"], InsuredBy: form["insured_by"],
		SellerType: form["seller_type"], Terms: form["terms"]}
	amount := func(field string) (*int64, bool) {
		if form[field] == "" {
			return nil, true
		}
		n, err := parseMinorUnits(form[field])
		return &n, err == nil
	}
	var ok bool
	if t.MinimumPriceMinor, ok = amount("minimum"); !ok {
		refuse("Amounts are in kronor.")
		return
	}
	if t.NetPayoutMinor, ok = amount("net"); !ok {
		refuse("Amounts are in kronor.")
		return
	}
	if t.CommissionMinor, ok = amount("commission"); !ok {
		refuse("Amounts are in kronor.")
		return
	}
	if v := strings.TrimSuffix(form["commission_share"], "%"); strings.TrimSpace(v) != "" {
		n, err := parseMinorSigned(strings.TrimSpace(v))
		if err != nil {
			refuse("The commission's share is a percentage.")
			return
		}
		basis := int(n)
		t.CommissionBasis = &basis
	}
	var err error
	if t.StartsOn, err = time.ParseInLocation(time.DateOnly, form["starts_on"], s.shopLocation(r)); err != nil {
		refuse("Say when the agreement starts and ends.")
		return
	}
	if t.EndsOn, err = time.ParseInLocation(time.DateOnly, form["ends_on"], s.shopLocation(r)); err != nil {
		refuse("Say when the agreement starts and ends.")
		return
	}
	vehicle, err := workshop.CarForPurchase(r.Context(), s.pool, session.Scope, workshop.CarToBuy{
		Registration: form["registration"], VIN: form["vin"], Make: form["make"], Model: form["model_name"]})
	if errors.Is(err, workshop.ErrInvalid) {
		refuse(trimInvalid(err))
		return
	}
	if s.handoverError(w, r, err) {
		return
	}
	c, err := workshop.ConsignCar(r.Context(), s.pool, session.Scope, workshop.NewConsignment{VehicleID: vehicle,
		NewPrincipal: &workshop.NewParty{Kind: form["principal_kind"], Name: form["principal_name"], Phone: form["principal_phone"],
			Email: form["principal_email"]}, ConsignmentTerms: t, Key: key})
	if errors.Is(err, workshop.ErrInvalid) {
		refuse(trimInvalid(err))
		return
	}
	if s.handoverError(w, r, err) {
		return
	}
	s.submitted(w, r)
	http.Redirect(w, r, "/cars/stock/"+c.StockUnitID, http.StatusSeeOther)
}

// handleCarResults is what the cars sold in a month earned (#182), for
// whoever may see margins: by car, salesperson and month.
func (s *Server) handleCarResults(w http.ResponseWriter, r *http.Request) {
	session := sessionFrom(r.Context())
	loc := s.shopLocation(r)
	month := r.URL.Query().Get("month")
	start, err := time.ParseInLocation("2006-01", month, loc)
	if err != nil {
		now := time.Now().In(loc)
		start = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc)
	}
	res, err := workshop.SaleResults(r.Context(), s.pool, session.Scope, start, start.AddDate(0, 1, 0))
	if s.handoverError(w, r, err) {
		return
	}
	s.render(w, r, http.StatusOK, "carresults", pageData{Title: "What the cars sold earned", Session: session,
		Dealer: &dealerData{Results: res, Form: map[string]string{"month": start.Format("2006-01"),
			"previous": start.AddDate(0, -1, 0).Format("2006-01"), "next": start.AddDate(0, 1, 0).Format("2006-01")}}})
}

// typedVehicle is what was typed of a car, as a lookup fragment shows it.
func typedVehicle(vin, make, model string) vehicledata.Vehicle {
	v := vehicledata.Vehicle{Make: make, Model: model}
	if vin != "" {
		v.VIN = vehicledata.Of(vin)
	}
	return v
}

// handleCarPipeline is the cars being made ready, each in the step it
// stands in and for how long, the ones that have stood longest first
// (#236).
func (s *Server) handleCarPipeline(w http.ResponseWriter, r *http.Request) {
	session := sessionFrom(r.Context())
	rows, err := workshop.ReconPipeline(r.Context(), s.pool, session.Scope)
	if s.handoverError(w, r, err) {
		return
	}
	stats, err := workshop.ReconStats(r.Context(), s.pool, session.Scope)
	if s.handoverError(w, r, err) {
		return
	}
	stall, err := workshop.ReconStallDaysOf(r.Context(), s.pool, session.Scope)
	if s.handoverError(w, r, err) {
		return
	}
	s.render(w, r, http.StatusOK, "carpipeline", pageData{Title: "Cars being made ready", Session: session, Dealer: &dealerData{Pipeline: rows, StepStats: stats, StallDays: stall}})
}

// handleReconStall sets how many days a car may stand in one step.
func (s *Server) handleReconStall(w http.ResponseWriter, r *http.Request) {
	session := sessionFrom(r.Context())
	days, err := strconv.Atoi(strings.TrimSpace(r.FormValue("days")))
	if err != nil {
		s.renderError(w, r, http.StatusBadRequest, "Not saved", "The days are a whole number, from one to a year.")
		return
	}
	err = workshop.SetReconStallDays(r.Context(), s.pool, session.Scope, days)
	if errors.Is(err, workshop.ErrInvalid) {
		s.renderError(w, r, http.StatusBadRequest, "Not saved", trimInvalid(err))
		return
	}
	if s.handoverError(w, r, err) {
		return
	}
	s.submitted(w, r)
	http.Redirect(w, r, "/cars/pipeline", http.StatusSeeOther)
}
