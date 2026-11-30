// Package server wires up HTTP handling.
//
// Pages are rendered on the server. The single most common complaint about
// every commercial system in this category is that it is slow, and a page that
// arrives as HTML is fast in a way that a page assembled in the browser has to
// work to match -- especially on a phone, on workshop wifi, which is the
// primary target here.
package server

import (
	"context"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/RedaEkengren/FreeSMS/internal/access"
	"github.com/RedaEkengren/FreeSMS/internal/auth"
	"github.com/RedaEkengren/FreeSMS/internal/config"
	"github.com/RedaEkengren/FreeSMS/internal/i18n"
	"github.com/RedaEkengren/FreeSMS/internal/identity"
	"github.com/RedaEkengren/FreeSMS/internal/live"
	"github.com/RedaEkengren/FreeSMS/internal/notify"
	"github.com/RedaEkengren/FreeSMS/internal/storage"
	"github.com/RedaEkengren/FreeSMS/internal/vehicledata"
	"github.com/RedaEkengren/FreeSMS/internal/web"
	"github.com/RedaEkengren/FreeSMS/internal/workshop"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Server holds everything a handler may need.
type Server struct {
	pool           *pgxpool.Pool
	log            *slog.Logger
	release        string
	opsToken       string
	attachmentsDir string
	locale         string
	exportDir      string
	secureCookies  bool
	templates      map[string]*template.Template
	photos         *storage.Store
	baseURL        string
	vehicleLookup  vehicledata.Lookup
	lookupProvider string
	// The keys identity values are sealed with; nil or empty, none can be
	// recorded or read (#153).
	identityKeys *identity.Keyring
	// The services calls to the outside world go through, by kind; none
	// ships, so each becomes a task for a person (#154, #235).
	outboxAdapters map[string]workshop.OutboxAdapter
	catalogues     *i18n.Catalogues

	// Open screens, told when something they show has changed.
	live          *live.Hub
	liveHeartbeat time.Duration

	// Providers for telling customers, nil when there is none.
	email, sms notify.Sender
	smsSecret  string
	sendingMu  sync.Mutex
	sendHours  workshop.SendHours

	// Pinned by SHOP_ID when an installation serves a named shop.
	configuredShopID string

	// What the shop runs, for requests with nobody signed in (moduleCache).
	modules moduleCache

	// How often the public stock feed may be read, all callers together
	// (#183).
	feedLimit *bucket

	// Resolved once there is a shop. It starts empty on a fresh installation
	// and is filled in by setup, while the process is running -- hence the
	// mutex rather than a plain field read at boot.
	mu       sync.RWMutex
	resolved string

	// The shop's currency, read when the shop resolves. A workshop does not
	// change currency while the process is running, so this is not re-read
	// per page: that would be a query on every render for a value that only
	// setup can change.
	resolvedCurrency string

	// The shop's timezone, read with the currency and for the same reason.
	// Every time a person reads or types is a wall clock in this zone; every
	// time stored is an instant. Nil until a shop resolves, which is UTC.
	resolvedZone *time.Location

	// Every route registered, with the module it belongs to; empty for Core.
	// Read by the tests that hold each route to its module.
	routeTable []registeredRoute

	// Signalled when the shop is set after start-up, for whatever runs in the
	// background and needs to know -- the retention sweep. Buffered by one
	// and never blocked on: a signal nobody has read yet already says it.
	shopSet chan struct{}
}

// newLookup returns whatever the configuration asks for, or nothing.
//
// Nothing is the default and is not a degraded mode: a shop without an
// arrangement types the make and model, which is what it does today on paper.
//
// A provider is asked no faster than the shop's agreement allows, and backs
// off when it says it is rate limiting (#155).
func newLookup(cfg *config.Config) vehicledata.Lookup {
	if cfg.VehicleLookupURL == "" {
		return vehicledata.None{}
	}
	return vehicledata.NewLimited(vehicledata.HTTPLookup{
		URL:    cfg.VehicleLookupURL,
		Token:  cfg.VehicleLookupToken,
		Fields: vehicledata.DefaultFields(),
	}, cfg.VehicleLookupPerMinute)
}

// localeFor resolves the language for a request: the person's, then the
// shop's, then the fallback.
func (s *Server) localeFor(r *http.Request, session auth.Session) string {
	if session.Locale != "" {
		return session.Locale
	}
	// The shop's language, not DEFAULT_LOCALE. A user who has never opened a
	// setting -- which is most of them -- and a page with nobody signed in
	// both belong to the shop, and a Swedish workshop running with the shipped
	// default was reading English at the door.
	//
	// The query only happens on this path, so a user who has chosen a language
	// costs nothing, and a user who has not costs one row by primary key.
	return s.shopLocale(r)
}

// shopLocale is the language for a page with nobody signed in.
//
// The customer's page is the case. They have no account, no setting and no way
// to ask for another language, so the shop's is the only honest signal.
// Accept-Language from the browser is tempting and wrong: a workshop writes to
// its customers in the language it does business in, and a Swedish shop should
// not address somebody in German because their phone is set that way.
func (s *Server) shopLocale(r *http.Request) string {
	locale, err := workshop.ShopLocale(r.Context(), s.pool, s.shop())
	if err != nil {
		s.log.Warn("read shop locale", "error", err)
		return s.locale
	}
	if locale == "" {
		return s.locale
	}
	return locale
}

func (s *Server) shop() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.resolved
}

func (s *Server) currency() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.resolvedCurrency
}

// Shop is the shop this process serves, or empty before setup. The one
// source of it: background work asks here rather than keeping a copy.
func (s *Server) Shop() string { return s.shop() }

// ShopSet fires when setup has made the shop.
func (s *Server) ShopSet() <-chan struct{} { return s.shopSet }

func (s *Server) setShop(id string) {
	s.mu.Lock()
	s.resolved = id
	s.mu.Unlock()
	select {
	case s.shopSet <- struct{}{}:
	default:
	}

	// Best effort, and on its own connection: a shop that cannot be read is
	// already failing louder elsewhere, and a page with no currency symbol is
	// better than no page.
	if id == "" {
		return
	}
	zone := time.UTC
	if name, err := workshop.ShopTimezone(context.Background(), s.pool, id); err != nil {
		s.log.Warn("read shop timezone", "error", err)
	} else if loc, err := time.LoadLocation(name); err != nil {
		s.log.Warn("unknown timezone", "timezone", name, "error", err)
	} else {
		zone = loc
	}
	s.mu.Lock()
	s.resolvedZone = zone
	s.mu.Unlock()

	currency, err := workshop.ShopCurrency(context.Background(), s.pool, id)
	if err != nil {
		s.log.Warn("read shop currency", "error", err)
		return
	}
	s.mu.Lock()
	s.resolvedCurrency = currency
	s.mu.Unlock()
}

// zone is the shop's timezone, or UTC before there is a shop or when it
// cannot be read: a wrong offset is better than a page that will not load.
func (s *Server) zone() *time.Location {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.resolvedZone == nil {
		return time.UTC
	}
	return s.resolvedZone
}

// New returns a Server. It does not listen; that is Run's job.
func New(pool *pgxpool.Pool, log *slog.Logger, cfg *config.Config, shopID string) (*Server, error) {
	templates, err := parseTemplates()
	if err != nil {
		return nil, err
	}
	photos, err := storage.New(cfg.AttachmentsDir)
	if err != nil {
		return nil, err
	}
	// Strict outside production: a string nobody has translated should be
	// obvious to whoever is looking at the screen and invisible to a workshop.
	catalogues, err := i18n.Load("en", cfg.Release == "dev")
	if err != nil {
		return nil, err
	}
	// Setup creates the workshop in this language, and refuses one that did
	// not ship. A typo in DEFAULT_LOCALE should not leave nobody able to set
	// up: it is said once, here, and English is used.
	locale := cfg.DefaultLocale
	if !catalogues.Has(locale) {
		log.Warn("DEFAULT_LOCALE has no catalogue; using English", "locale", locale)
		locale = "en"
	}
	srv := &Server{
		pool:             pool,
		log:              log,
		feedLimit:        newBucket(feedRatePerSecond, feedBurst, time.Now),
		live:             live.New(pool, log, liveStreams),
		liveHeartbeat:    25 * time.Second,
		release:          cfg.Release,
		opsToken:         cfg.OpsToken,
		attachmentsDir:   cfg.AttachmentsDir,
		configuredShopID: cfg.ShopID,
		locale:           locale,
		photos:           photos,
		exportDir:        cfg.ExportDir,
		vehicleLookup:    newLookup(cfg),
		lookupProvider:   cfg.VehicleLookupProvider,
		identityKeys:     cfg.IdentityKeys,
		catalogues:       catalogues,
		baseURL:          strings.TrimRight(cfg.BaseURL, "/"),
		templates:        templates,
		// A Secure cookie is not sent over plain HTTP, so setting it
		// unconditionally would break every local and reverse-proxied
		// installation that terminates TLS elsewhere. BASE_URL is what the
		// operator says the service is reached as, so it is the honest source.
		secureCookies: strings.HasPrefix(cfg.BaseURL, "https://"),
		shopSet:       make(chan struct{}, 1),
	}

	// Through setShop, not by assigning the field: the currency is read at the
	// same moment, and a second way to resolve a shop is a second way to
	// forget something that goes with it.
	srv.setShop(shopID)
	// The shop known at start-up is not news: the sweep runs once when it
	// starts anyway. Only a shop set later, by setup, should wake it.
	select {
	case <-srv.shopSet:
	default:
	}

	srv.sendHours = workshop.DefaultSendHours
	if cfg.SendUntil > 0 {
		srv.sendHours = workshop.SendHours{From: cfg.SendFrom, Until: cfg.SendUntil}
	}
	switch cfg.EmailProvider {
	case "smtp":
		smtpSender, err := notify.ParseSMTP(cfg.SMTPURL, cfg.EmailFrom)
		if err != nil {
			return nil, err
		}
		srv.email = smtpSender
	case "lettermint":
		srv.email = notify.Lettermint{URL: cfg.LettermintURL, Token: cfg.LettermintToken, From: cfg.EmailFrom}
	}
	if cfg.SMSProvider == "46elks" {
		elks := notify.Elks{URL: cfg.ElksURL, Username: cfg.ElksUsername, Password: cfg.ElksPassword, From: cfg.SMSFrom}
		if cfg.SMSCallbackSecret != "" {
			elks.Callback = strings.TrimRight(cfg.BaseURL, "/") + "/hooks/46elks/" + cfg.SMSCallbackSecret
			srv.smsSecret = cfg.SMSCallbackSecret
		}
		srv.sms = elks
	}
	srv.outboxAdapters = map[string]workshop.OutboxAdapter{
		"stock_webhook": workshop.NewStockWebhookAdapter(pool),
	}
	if srv.canLookUp() {
		srv.outboxAdapters["vehicle_lookup"] = workshop.VehicleLookupAdapter{Pool: pool, Lookup: srv.vehicleLookup, Provider: srv.lookupProvider}
	}
	return srv, nil
}

// canLookUp reports whether a registration lookup provider is configured.
//
// Asked of the value rather than of the configuration, so there is one answer:
// newLookup is the only place that decides, and a second reading of the
// environment is a second thing to keep in step with it.
func (s *Server) canLookUp() bool {
	_, none := s.vehicleLookup.(vehicledata.None)
	return !none
}

func (s *Server) routes() (http.Handler, error) {
	// Every route is registered as Core or as a module's (#143). A module's
	// answers exactly as a path that does not exist when the shop does not
	// run it -- not a refusal, which would say there is something to refuse.
	mux := routeMux{ServeMux: http.NewServeMux(), s: s, table: &s.routeTable}
	workshopMux := mux.in(access.Workshop)
	dealerMux := mux.in(access.Dealer)
	rentalMux := mux.in(access.Rental)

	// Health is outside the session middleware on purpose: a health check must
	// not depend on authentication working.
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /ops/status", s.handleOpsStatus)

	staticFS, err := fs.Sub(web.Static, "static")
	if err != nil {
		return nil, fmt.Errorf("static files: %w", err)
	}
	mux.Handle("GET /static/", http.StripPrefix("/static/",
		versioned(http.FileServer(http.FS(staticFS)))))

	mux.HandleFunc("GET /setup", s.handleSetupForm)
	mux.HandleFunc("POST /setup", s.handleSetup)

	mux.HandleFunc("GET /login", s.handleLoginForm)
	mux.HandleFunc("POST /login", s.handleLogin)
	mux.HandleFunc("POST /logout", s.handleLogout)

	mux.HandleFunc("GET /{$}", s.requireSession(s.handleHome))
	workshopMux.HandleFunc("GET /board", s.requireSession(s.handleBoard))
	workshopMux.HandleFunc("GET /jobs/new", s.requireSession(s.handleNewJobForm))
	workshopMux.HandleFunc("POST /jobs/new", s.requireSession(s.handleNewJob))
	workshopMux.HandleFunc("GET /jobs/new/lookup", s.requireSession(s.handleVehicleLookup))
	workshopMux.HandleFunc("GET /jobs/new/customers", s.requireSession(s.handleIntakeCustomers))
	workshopMux.HandleFunc("GET /jobs/{id}", s.requireSession(s.handleJob))
	workshopMux.HandleFunc("POST /jobs/{id}/state", s.requireSession(s.handleSetState))
	workshopMux.HandleFunc("POST /jobs/{id}/quote", s.requireSession(s.handlePresentQuote))
	workshopMux.HandleFunc("POST /jobs/{id}/quote/{quoteID}/answer", s.requireSession(s.handleQuoteAnswer))
	workshopMux.HandleFunc("POST /jobs/{id}/lines/{position}/performed", s.requireSession(s.handleMarkPerformed))
	workshopMux.HandleFunc("POST /jobs/{id}/lines", s.requireSession(s.handleAddLine))
	workshopMux.HandleFunc("GET /jobs/{id}/lines/{position}/edit", s.requireSession(s.handleLineEditPage))
	workshopMux.HandleFunc("POST /jobs/{id}/lines/{position}/edit", s.requireSession(s.handleLineEdit))
	workshopMux.HandleFunc("POST /jobs/{id}/lines/{position}/withdraw", s.requireSession(s.handleLineWithdraw))
	workshopMux.HandleFunc("POST /jobs/{id}/invoice", s.requireSession(s.handleInvoice))
	workshopMux.HandleFunc("POST /jobs/{id}/credit", s.requireSession(s.handleCreditNote))
	mux.HandleFunc("GET /invoices/{id}", s.requireSession(s.handleInvoiceDocument))
	mux.HandleFunc("GET /invoices/{id}/einvoice.xml", s.requireSession(s.handleEInvoice))
	mux.HandleFunc("POST /invoices/{id}/payments", s.requireSession(s.handleRecordPayment))
	mux.HandleFunc("POST /payments/{id}/reverse", s.requireSession(s.handleReversePayment))
	mux.HandleFunc("POST /payments/by-reference", s.requireSession(s.handleRecordPaymentByReference))
	mux.HandleFunc("GET /receivables", s.requireSession(s.handleReceivables))

	workshopMux.HandleFunc("POST /jobs/{id}/inspect", s.requireSession(s.handleStartInspection))
	workshopMux.HandleFunc("POST /jobs/{id}/promise", s.requireSession(s.handlePromise))
	workshopMux.HandleFunc("POST /jobs/{id}/staff", s.requireSession(s.handleStaffJob))
	workshopMux.HandleFunc("POST /jobs/{id}/plan", s.requireSession(s.handlePlan))
	workshopMux.HandleFunc("POST /jobs/{id}/plan/carry", s.requireSession(s.handleCarryOver))
	workshopMux.HandleFunc("POST /jobs/{id}/answers/{itemID}", s.requireSession(s.handlePriceAnswer))
	workshopMux.HandleFunc("POST /jobs/{id}/car", s.requireSession(s.handleCar))
	workshopMux.HandleFunc("POST /jobs/{id}/takeout", s.requireSession(s.handleTakeOut))
	workshopMux.HandleFunc("POST /jobs/{id}/told", s.requireSession(s.handleTold))
	workshopMux.HandleFunc("POST /jobs/{id}/link", s.requireSession(s.handleJobLink))
	mux.HandleFunc("GET /events", s.requireSession(s.handleEvents))
	workshopMux.HandleFunc("POST /jobs/{id}/message", s.requireSession(s.handleSendMessage))
	// A provider reporting delivery: no session, a secret in the address.
	mux.HandleFunc("POST /hooks/46elks/{secret}", s.handleElksDelivered)
	workshopMux.HandleFunc("GET /calendar", s.requireSession(s.handleCalendar))
	workshopMux.HandleFunc("POST /calendar", s.requireSession(s.handleCreateBooking))
	workshopMux.HandleFunc("POST /calendar/capacity", s.requireSession(s.handleCapacity))
	workshopMux.HandleFunc("GET /jobs/{id}/tyres", s.requireSession(s.handleJobTyres))
	workshopMux.HandleFunc("POST /jobs/{id}/tyres/{what}", s.requireSession(s.handleJobTyreMove))
	workshopMux.HandleFunc("GET /storage", s.requireSession(s.handleStorage))
	workshopMux.HandleFunc("POST /storage", s.requireSession(s.handleCreateStorage))
	workshopMux.HandleFunc("GET /storage/labels", s.requireSession(s.handleStorageLabels))
	workshopMux.HandleFunc("GET /storage/scan", s.requireSession(s.handleStorageScan))
	workshopMux.HandleFunc("POST /storage/scan", s.requireSession(s.handleStorageScanPost))
	workshopMux.HandleFunc("POST /storage/{id}/use", s.requireSession(s.handleStorageUse))
	workshopMux.HandleFunc("POST /tyres/{id}/place", s.requireSession(s.handlePlaceTyreSet))
	workshopMux.HandleFunc("POST /tyres/{id}/tread", s.requireSession(s.handleTreadDepth))
	workshopMux.HandleFunc("POST /tyres/{id}/tread/correct", s.requireSession(s.handleCorrectTreadDepth))
	workshopMux.HandleFunc("POST /tyres/limit", s.requireSession(s.handleTreadLimit))
	workshopMux.HandleFunc("GET /tyres/abandoned", s.requireSession(s.handleAbandoned))
	workshopMux.HandleFunc("GET /vehicles/{id}/tyres", s.requireSession(s.handleVehicleTyres))
	workshopMux.HandleFunc("POST /vehicles/{id}/tyres", s.requireSession(s.handleCreateVehicleTyres))
	workshopMux.HandleFunc("POST /tyres/{id}/collect", s.requireSession(s.handleCollectTyreSet))
	workshopMux.HandleFunc("POST /tyres/{id}/agreement", s.requireSession(s.handleSetAgreementAsk))
	workshopMux.HandleFunc("POST /tyres/{id}/transfer", s.requireSession(s.handleTransferTyreSet))
	workshopMux.HandleFunc("POST /tyres/{id}/dispose", s.requireSession(s.handleDisposeTyreSet))
	workshopMux.HandleFunc("GET /tyres/storage-fees", s.requireSession(s.handleStorageFees))
	workshopMux.HandleFunc("POST /tyres/storage-fees/invoice", s.requireSession(s.handleInvoiceStorage))
	workshopMux.HandleFunc("POST /tyres/storage-fees/billing", s.requireSession(s.handleStorageBilling))
	workshopMux.HandleFunc("POST /jobs/{id}/tyres/storage-fee", s.requireSession(s.handleJobStorageFee))
	workshopMux.HandleFunc("GET /tyres/changes", s.requireSession(s.handleTyreChanges))
	workshopMux.HandleFunc("POST /tyres/changes/settings", s.requireSession(s.handleTyreChangeSettings))
	workshopMux.HandleFunc("POST /tyres/{id}/book", s.requireSession(s.handleBookTyreChange))
	workshopMux.HandleFunc("GET /tyres/campaigns", s.requireSession(s.handleCampaigns))
	workshopMux.HandleFunc("POST /tyres/campaigns", s.requireSession(s.handleCreateCampaign))
	workshopMux.HandleFunc("GET /tyres/campaigns/{id}", s.requireSession(s.handleCampaign))
	workshopMux.HandleFunc("POST /tyres/campaigns/{id}/run", s.requireSession(s.handleRunCampaign))
	workshopMux.HandleFunc("POST /customers/{id}/message-choice", s.requireSession(s.handleMessageChoice))
	workshopMux.HandleFunc("GET /tyres/extras", s.requireSession(s.handleTyreExtras))
	workshopMux.HandleFunc("POST /tyres/extras", s.requireSession(s.handleCreateTyreExtra))
	workshopMux.HandleFunc("POST /tyres/extras/{id}/price", s.requireSession(s.handlePriceTyreExtra))
	workshopMux.HandleFunc("POST /tyres/extras/{id}/use", s.requireSession(s.handleTyreExtraUse))
	workshopMux.HandleFunc("POST /jobs/{id}/tyres/extra", s.requireSession(s.handleJobTyreExtra))
	workshopMux.HandleFunc("GET /tyres", s.requireSession(s.handleTyres))
	workshopMux.HandleFunc("GET /tyres/{id}", s.requireSession(s.handleTyreSet))
	workshopMux.HandleFunc("POST /tyres/{id}/move", s.requireSession(s.handleTyreSetMove))
	workshopMux.HandleFunc("POST /tyres/{id}/replace", s.requireSession(s.handleTyreReplace))
	workshopMux.HandleFunc("GET /customers/{id}/tyres", s.requireSession(s.handleCustomerTyres))
	workshopMux.HandleFunc("POST /customers/{id}/tyres", s.requireSession(s.handleCreateTyreSet))
	workshopMux.HandleFunc("GET /enquiries", s.requireSession(s.handleEnquiries))
	workshopMux.HandleFunc("POST /enquiries", s.requireSession(s.handleCreateEnquiry))
	workshopMux.HandleFunc("GET /enquiries/{id}", s.requireSession(s.handleEnquiry))
	workshopMux.HandleFunc("POST /enquiries/{id}/lines", s.requireSession(s.handleEnquiryLine))
	workshopMux.HandleFunc("POST /enquiries/{id}/lines/{position}/remove", s.requireSession(s.handleEnquiryRemoveLine))
	workshopMux.HandleFunc("POST /enquiries/{id}/quote", s.requireSession(s.handleEnquiryPresent))
	workshopMux.HandleFunc("POST /enquiries/{id}/quote/{quoteID}/answer", s.requireSession(s.handleEnquiryAnswer))
	workshopMux.HandleFunc("POST /enquiries/{id}/link", s.requireSession(s.handleEnquiryLink))
	workshopMux.HandleFunc("POST /enquiries/{id}/book", s.requireSession(s.handleEnquiryBook))
	workshopMux.HandleFunc("GET /enquiries/{id}/quote/{version}/print", s.requireSession(s.handleProposalPrint))
	links := workshopMux.customerLinks(s.handleServiceGone)
	links.HandleFunc("GET /o/{token}", s.handleOffer)
	links.HandleFunc("GET /a/{token}", s.handleSetAgreementPage)
	links.HandleFunc("POST /a/{token}/answer", s.handleSetAgreementAnswer)
	links.HandleFunc("POST /o/{token}/quote/{quoteID}", s.handleOfferAnswer)
	workshopMux.HandleFunc("GET /bookings/{id}", s.requireSession(s.handleBooking))
	workshopMux.HandleFunc("POST /bookings/{id}", s.requireSession(s.handleBookingAction))
	workshopMux.HandleFunc("POST /bookings/{id}/message", s.requireSession(s.handleBookingMessage))
	workshopMux.HandleFunc("POST /bookings/{id}/contact", s.requireSession(s.handleBookingContact))
	workshopMux.HandleFunc("POST /shop/final-check", s.requireSession(s.handleSaveFinalCheck))
	mux.HandleFunc("GET /staff", s.requireSession(s.handleStaff))
	mux.HandleFunc("POST /staff", s.requireSession(s.handleAddStaff))
	mux.HandleFunc("POST /staff/{id}/active", s.requireSession(s.handleStaffActive))
	mux.HandleFunc("POST /staff/{id}/password", s.requireSession(s.handleStaffPassword))
	mux.HandleFunc("POST /staff/{id}/roles", s.requireSession(s.handleStaffRoles))
	mux.HandleFunc("GET /account", s.requireSession(s.handleAccount))
	mux.HandleFunc("POST /account/alert", s.requireSession(s.handleAlertSound))
	mux.HandleFunc("GET /mine", s.requireSession(s.handleMine))
	mux.HandleFunc("GET /rota", s.requireSession(s.handleRota))
	mux.HandleFunc("POST /rota", s.requireSession(s.handleRotaChange))
	mux.HandleFunc("GET /schedule", s.requireSession(s.handleSchedule))
	mux.HandleFunc("POST /staff/{id}/planner", s.requireSession(s.handleStaffPlanner))
	mux.HandleFunc("GET /mine/count", s.requireSession(s.handleMineCount))
	mux.HandleFunc("POST /account/password", s.requireSession(s.handleChangePassword))
	mux.HandleFunc("POST /account/language", s.requireSession(s.handleMyLanguage))
	mux.HandleFunc("POST /account/theme", s.requireSession(s.handleMyTheme))
	// Checklists are Core (owner decision on #143, #147): a job's check, a
	// purchase appraisal and a rental's check-out are made from the same.
	s.rentalRoutes(rentalMux)
	s.rentalCoreRoutes(mux)
	mux.HandleFunc("GET /checklists", s.requireSession(s.handleChecklists))
	mux.HandleFunc("POST /checklists", s.requireSession(s.handleSaveChecklist))
	mux.HandleFunc("GET /checklists/{id}", s.requireSession(s.handleChecklists))
	mux.HandleFunc("POST /checklists/{id}", s.requireSession(s.handleSaveChecklist))
	mux.HandleFunc("POST /checklists/{id}/active", s.requireSession(s.handleChecklistActive))
	mux.HandleFunc("POST /checklists/{id}/subjects", s.requireSession(s.handleChecklistSubjects))
	workshopMux.HandleFunc("GET /inspections/{id}", s.requireSession(s.handleInspection))
	workshopMux.HandleFunc("POST /inspections/{id}/items/{itemID}", s.requireSession(s.handleSetInspectionItem))
	workshopMux.HandleFunc("POST /inspections/{id}/items/{itemID}/photo", s.requireSession(s.handleUploadPhoto))
	workshopMux.HandleFunc("POST /inspections/{id}/complete", s.requireSession(s.handleCompleteInspection))
	workshopMux.HandleFunc("POST /inspections/{id}/share", s.requireSession(s.handleShareInspection))
	workshopMux.HandleFunc("POST /inspections/{id}/revoke", s.requireSession(s.handleRevokeShare))
	workshopMux.HandleFunc("GET /photos/{key}", s.requireSession(s.handlePhoto))

	// The customer's link. No session; the token is the whole of the
	// authorisation, and it authorises exactly one inspection.
	links.HandleFunc("GET /i/{token}", s.handleSharedInspection)
	links.HandleFunc("GET /k/{token}", s.handleCustomerStatus)
	links.HandleFunc("POST /k/{token}/quote/{quoteID}", s.handleCustomerQuote)
	links.HandleFunc("POST /i/{token}/items/{itemID}", s.handleSharedDecision)
	links.HandleFunc("GET /i/{token}/photos/{key}", s.handleSharedPhoto)

	mux.HandleFunc("GET /figures", s.requireSession(s.handleDashboard))
	mux.HandleFunc("GET /accounting", s.requireSession(s.handleAccounting))
	mux.HandleFunc("POST /accounting/export", s.requireSession(s.handleAccountingExport))
	mux.HandleFunc("GET /shop", s.requireSession(s.handleShop))
	mux.HandleFunc("POST /shop", s.requireSession(s.handleSaveShop))
	mux.HandleFunc("POST /shop/modules", s.requireSession(s.handleSwitchModule))
	mux.HandleFunc("POST /shop/retention", s.requireSession(s.handleSaveRetention))
	workshopMux.HandleFunc("POST /shop/charges", s.requireSession(s.handleSaveSurcharges))
	mux.HandleFunc("GET /privacy", s.requireSession(s.handlePrivacy))
	// Reconciliation with the bank (#152).
	mux.HandleFunc("GET /reconcile", s.requireSession(s.handleReconcile))
	mux.HandleFunc("POST /reconcile/lines", s.requireSession(s.handleReconcileLine))
	mux.HandleFunc("POST /reconcile/import", s.requireSession(s.handleReconcileImport))
	mux.HandleFunc("POST /reconcile/match", s.requireSession(s.handleReconcileMatch))
	mux.HandleFunc("GET /parties/{id}/identity", s.requireSession(s.handleIdentity))
	mux.HandleFunc("POST /parties/{id}/identity", s.requireSession(s.handleRecordIdentity))
	mux.HandleFunc("POST /parties/{id}/identity/{record}/show", s.requireSession(s.handleShowIdentity))
	mux.HandleFunc("POST /parties/{id}/identity/{record}/end", s.requireSession(s.handleEndIdentity))
	mux.HandleFunc("GET /payment-flows", s.requireSession(s.handlePaymentFlows))
	mux.HandleFunc("POST /payment-flows", s.requireSession(s.handlePaymentFlowAction("add")))
	mux.HandleFunc("POST /payment-flows/threshold", s.requireSession(s.handlePaymentFlowAction("threshold")))
	mux.HandleFunc("POST /payment-flows/{id}/check", s.requireSession(s.handlePaymentFlowAction("check")))
	mux.HandleFunc("POST /payment-flows/{id}/withdraw", s.requireSession(s.handlePaymentFlowAction("withdraw")))
	mux.HandleFunc("GET /outbox", s.requireSession(s.handleOutbox))
	mux.HandleFunc("POST /outbox/{id}/retry", s.requireSession(s.handleOutboxAction("retry")))
	mux.HandleFunc("POST /outbox/{id}/done", s.requireSession(s.handleOutboxAction("done")))
	mux.HandleFunc("POST /outbox/{id}/cancel", s.requireSession(s.handleOutboxAction("cancel")))
	mux.HandleFunc("GET /people/{id}/export", s.requireSession(s.handleExportPerson))
	mux.HandleFunc("POST /privacy/export", s.requireSession(s.handleShopExport))
	mux.HandleFunc("GET /exports/{id}", s.requireSession(s.handleShopExportFile))
	mux.HandleFunc("POST /people/{id}/erase", s.requireSession(s.handleErasePerson))

	workshopMux.HandleFunc("GET /technicians", s.requireSession(s.handleTechnicianView))
	workshopMux.HandleFunc("POST /technicians/fields", s.requireSession(s.handleTechnicianViewAction("field")))
	workshopMux.HandleFunc("POST /technicians/exceptions", s.requireSession(s.handleTechnicianViewAction("grant")))
	workshopMux.HandleFunc("POST /technicians/exceptions/end", s.requireSession(s.handleTechnicianViewAction("end")))
	workshopMux.HandleFunc("GET /labour", s.requireSession(s.handleLabour))
	workshopMux.HandleFunc("POST /labour", s.requireSession(s.handleSaveLabour))
	workshopMux.HandleFunc("POST /labour/rate", s.requireSession(s.handleSetLabourRate))

	workshopMux.HandleFunc("GET /time", s.requireSession(s.handleTime))
	workshopMux.HandleFunc("POST /time/correct", s.requireSession(s.handleCorrectTime))

	mux.HandleFunc("POST /drafts", s.requireSession(s.handleSaveDraft))
	mux.HandleFunc("GET /drafts", s.requireSession(s.handleLoadDraft))
	mux.HandleFunc("DELETE /drafts", s.requireSession(s.handleDiscardDraft))

	mux.HandleFunc("GET /search", s.requireSession(s.handleSearch))
	mux.HandleFunc("GET /vehicles/{id}", s.requireSession(s.handleVehicle))
	s.threadRoutes(mux, "/vehicles", workshop.ThreadVehicle)
	mux.HandleFunc("POST /threads/edit", s.requireSession(s.handleThreadEdit))
	s.threadRoutes(workshopMux, "/jobs", workshop.ThreadJob)
	s.threadRoutes(dealerMux, "/cars/stock", workshop.ThreadStockUnit)
	s.threadRoutes(rentalMux, "/rental/bookings", workshop.ThreadRentalBooking)
	mux.HandleFunc("GET /customers", s.requireSession(s.handleCustomers))
	mux.HandleFunc("GET /customers/{id}", s.requireSession(s.handleCustomerCard))
	mux.HandleFunc("POST /customers/{id}/edit", s.requireSession(s.handleEditCustomer))
	mux.HandleFunc("POST /customers/{id}/people", s.requireSession(s.handleAddCustomerPerson))
	mux.HandleFunc("POST /customers/{id}/people/{row}/remove", s.requireSession(s.handleRemoveCustomerPerson))
	mux.HandleFunc("POST /vehicles/{id}/edit", s.requireSession(s.handleEditVehicle))
	mux.HandleFunc("POST /vehicles/{id}/registration", s.requireSession(s.handleVehicleRegistration))
	mux.HandleFunc("GET /customers/{id}/merge", s.requireSession(s.handleCustomerMergeForm))
	mux.HandleFunc("POST /customers/{id}/merge", s.requireSession(s.handleCustomerMerge))
	mux.HandleFunc("GET /vehicles/{id}/merge", s.requireSession(s.handleVehicleMergeForm))
	mux.HandleFunc("POST /vehicles/{id}/merge", s.requireSession(s.handleVehicleMerge))
	mux.HandleFunc("GET /vehicles/{id}/sell", s.requireSession(s.handleSellForm))
	mux.HandleFunc("POST /vehicles/{id}/sell", s.requireSession(s.handleSellVehicle))

	workshopMux.HandleFunc("GET /scan", s.requireSession(s.handleScan))
	workshopMux.HandleFunc("GET /labels", s.requireSession(s.handleLabels))
	workshopMux.HandleFunc("GET /stock", s.requireSession(s.handleStock))
	workshopMux.HandleFunc("POST /stock/move", s.requireSession(s.handleStockMove))
	workshopMux.HandleFunc("POST /stock/count", s.requireSession(s.handleStocktake))
	workshopMux.HandleFunc("GET /stock/parts/new", s.requireSession(s.handlePartForm))
	workshopMux.HandleFunc("POST /stock/parts", s.requireSession(s.handleSavePart))
	workshopMux.HandleFunc("GET /stock/parts/{id}", s.requireSession(s.handlePartForm))
	workshopMux.HandleFunc("POST /stock/parts/{id}", s.requireSession(s.handleSavePart))
	workshopMux.HandleFunc("POST /stock/parts/{id}/active", s.requireSession(s.handlePartActive))
	workshopMux.HandleFunc("POST /stock/bands", s.requireSession(s.handleSavePriceBand))

	workshopMux.HandleFunc("GET /parts", s.requireSession(s.handleParts))
	workshopMux.HandleFunc("POST /parts/arrived", s.requireSession(s.handlePartArrived))
	workshopMux.HandleFunc("GET /jobs/{id}/customer", s.requireSession(s.handleCustomerForm))
	workshopMux.HandleFunc("POST /jobs/{id}/customer", s.requireSession(s.handleSaveCustomer))
	workshopMux.HandleFunc("GET /jobs/{id}/parts", s.requireSession(s.handleJobParts))
	workshopMux.HandleFunc("POST /jobs/{id}/parts", s.requireSession(s.handleRequestPart))
	workshopMux.HandleFunc("POST /jobs/{id}/findings", s.requireSession(s.handleReportFinding))
	workshopMux.HandleFunc("POST /jobs/{id}/contact-request", s.requireSession(s.handleContactRequest))
	workshopMux.HandleFunc("POST /jobs/{id}/findings/handled", s.requireSession(s.handleHandleFinding))
	workshopMux.HandleFunc("GET /supply", s.requireSession(s.handleSupply))
	workshopMux.HandleFunc("POST /supply/orders", s.requireSession(s.handleRecordOrder))
	workshopMux.HandleFunc("GET /supply/orders/{id}", s.requireSession(s.handleOrder))
	workshopMux.HandleFunc("POST /supply/orders/{id}/cancel", s.requireSession(s.handleCancelOrder))
	workshopMux.HandleFunc("POST /supply/lines/{line}/eta", s.requireSession(s.handleLineETA))
	workshopMux.HandleFunc("POST /supply/lines/{line}/receive", s.requireSession(s.handleReceiveDelivery))
	workshopMux.HandleFunc("POST /supply/receipts/{receipt}/accept", s.requireSession(s.handleSubstitute(true)))
	workshopMux.HandleFunc("POST /supply/receipts/{receipt}/reject", s.requireSession(s.handleSubstitute(false)))
	workshopMux.HandleFunc("POST /supply/receipts/{receipt}/return", s.requireSession(s.handlePlanReturn))
	workshopMux.HandleFunc("POST /supply/returns/{ret}/returned", s.requireSession(s.handleReturned))
	workshopMux.HandleFunc("POST /supply/returns/{ret}/credit", s.requireSession(s.handleCredit))
	workshopMux.HandleFunc("GET /jobs/{id}/summary", s.requireSession(s.handleSummaryPage))
	workshopMux.HandleFunc("POST /jobs/{id}/summary", s.requireSession(s.handleIssueSummary))
	workshopMux.HandleFunc("GET /jobs/{id}/summary/{version}", s.requireSession(s.handleSummaryVersion))
	workshopMux.HandleFunc("POST /jobs/{id}/recommendations", s.requireSession(s.handleAddRecommendation))
	workshopMux.HandleFunc("POST /jobs/{id}/recommendations/{rec}/withdraw", s.requireSession(s.handleWithdrawRecommendation))
	workshopMux.HandleFunc("POST /jobs/{id}/recommendations/{rec}/enquiry", s.requireSession(s.handleRecommendationEnquiry))
	links.HandleFunc("GET /k/{token}/summary", s.handleCustomerSummary)
	mux.HandleFunc("GET /d/{token}", s.handleCustomerDocument)
	// Contracts (#150): Core's, whichever module made them, so a module
	// switched off keeps them readable; who may read which is the kind's.
	mux.HandleFunc("GET /contracts/{id}", s.requireSession(s.handleContract))
	mux.HandleFunc("POST /contracts/{id}/link", s.requireSession(s.handleContractLink))
	mux.HandleFunc("GET /c/{token}", s.handleCustomerContract)
	mux.HandleFunc("GET /day", s.requireSession(s.handleDay))
	mux.HandleFunc("POST /day/settlement", s.requireSession(s.handleDaySettlement))
	mux.HandleFunc("POST /day/review", s.requireSession(s.handleDayReview))
	workshopMux.HandleFunc("GET /jobs/{id}/comeback", s.requireSession(s.handleComebackPage))
	workshopMux.HandleFunc("POST /jobs/{id}/comeback", s.requireSession(s.handleComeback))
	workshopMux.HandleFunc("GET /jobs/{id}/outsourced", s.requireSession(s.handleOutsourcedPage))
	workshopMux.HandleFunc("POST /jobs/{id}/outsourced", s.requireSession(s.handleOutsourced))
	workshopMux.HandleFunc("GET /outsourced", s.requireSession(s.handleOutsourcedList))
	mux.HandleFunc("GET /start", s.requireSession(s.handleStart))
	mux.HandleFunc("POST /start/step/{step}", s.requireSession(s.handleStartStep))
	mux.HandleFunc("GET /start/invoice", s.requireSession(s.handleStartInvoice))
	mux.HandleFunc("POST /start/test-message", s.requireSession(s.handleStartTestMessage))
	mux.HandleFunc("GET /help", s.requireSession(s.handleHelp))
	mux.HandleFunc("GET /help/{role}", s.requireSession(s.handleHelp))
	mux.HandleFunc("GET /import", s.requireSession(s.handleImportPage))
	mux.HandleFunc("POST /import", s.requireSession(s.handleImportUpload))
	mux.HandleFunc("GET /import/template/{kind}", s.requireSession(s.handleImportTemplate))
	mux.HandleFunc("GET /import/{id}", s.requireSession(s.handleImportBatch))
	mux.HandleFunc("POST /import/{id}", s.requireSession(s.handleImportAct))
	mux.HandleFunc("GET /invoices/{id}/followup", s.requireSession(s.handleFollowUpPage))
	mux.HandleFunc("POST /invoices/{id}/followup", s.requireSession(s.handleFollowUp))
	mux.HandleFunc("POST /invoices/{id}/reminder", s.requireSession(s.handleReminder))
	mux.HandleFunc("GET /invoices/{id}/credit", s.requireSession(s.handleCreditForm))
	mux.HandleFunc("POST /invoices/{id}/credit", s.requireSession(s.handleIssueCredit))
	mux.HandleFunc("GET /invoices/{id}/rebill", s.requireSession(s.handleRebillForm))
	mux.HandleFunc("POST /invoices/{id}/rebill", s.requireSession(s.handleRebill))
	mux.HandleFunc("POST /invoices/{id}/send", s.requireSession(s.handleSendDocument))
	mux.HandleFunc("POST /invoices/{id}/handover", s.requireSession(s.handleHandDocumentOver))
	mux.HandleFunc("POST /invoices/{id}/revoke", s.requireSession(s.handleRevokeDocumentLinks))
	workshopMux.HandleFunc("GET /jobs/{id}/timeline", s.requireSession(s.handleTimeline))
	workshopMux.HandleFunc("POST /jobs/{id}/notes", s.requireSession(s.handleAddNote))
	workshopMux.HandleFunc("POST /jobs/{id}/notes/{note}/correct", s.requireSession(s.handleCorrectNote))
	workshopMux.HandleFunc("POST /jobs/{id}/tasks", s.requireSession(s.handleAddTask))
	workshopMux.HandleFunc("POST /jobs/{id}/tasks/from-lines", s.requireSession(s.handleTasksFromLines))
	workshopMux.HandleFunc("POST /jobs/{id}/tasks/{task}/move", s.requireSession(s.handleMoveTask))
	workshopMux.HandleFunc("POST /jobs/{id}/tasks/{task}/decision", s.requireSession(s.handleTaskDecision))
	workshopMux.HandleFunc("POST /jobs/{id}/clock-in", s.requireSession(s.handleClock(true)))
	workshopMux.HandleFunc("POST /jobs/{id}/clock-out", s.requireSession(s.handleClock(false)))

	// Dealer
	s.leadRoutes(dealerMux)
	s.testDriveRoutes(dealerMux)
	s.dealRoutes(dealerMux)
	s.plateRoutes(dealerMux)
	dealerMux.HandleFunc("GET /cars/stock", s.requireSession(s.handleCarStock))
	dealerMux.HandleFunc("GET /cars/stock.csv", s.requireSession(s.handleCarStockCSV))
	dealerMux.HandleFunc("GET /cars/pipeline", s.requireSession(s.handleCarPipeline))
	// The supplier's link: no session, the token is the whole of the
	// authorisation, for one step.
	supplierLinks := dealerMux.customerLinks(s.handleServiceGone)
	supplierLinks.HandleFunc("GET /s/{token}", s.handleSupplierStep)
	supplierLinks.HandleFunc("POST /s/{token}/done", s.handleSupplierDone)
	dealerMux.HandleFunc("POST /cars/pipeline/stall", s.requireSession(s.handleReconStall))
	dealerMux.HandleFunc("POST /cars/stock/ageing", s.requireSession(s.handleStockAgeing))
	dealerMux.HandleFunc("GET /cars/results", s.requireSession(s.handleCarResults))
	dealerMux.HandleFunc("GET /cars/stock/new", s.requireSession(s.handleBuyCarForm))
	dealerMux.HandleFunc("GET /cars/stock/new/lookup", s.requireSession(s.handlePurchaseLookup))
	dealerMux.HandleFunc("POST /cars/stock", s.requireSession(s.handleBuyCar))
	dealerMux.HandleFunc("GET /cars/consign", s.requireSession(s.handleConsignForm))
	dealerMux.HandleFunc("POST /cars/consign", s.requireSession(s.handleConsign))
	s.carUnitRoutes(dealerMux)
	s.listingRoutes(dealerMux)
	dealerMux.HandleFunc("POST /cars/trade-ins/{sale}/receive", s.requireSession(s.handleReceiveTradeIn))
	dealerMux.HandleFunc("POST /cars/trade-ins/{sale}/credit", s.requireSession(s.handleCreditTradeIn))
	dealerMux.HandleFunc("GET /cars/calculations/new", s.requireSession(s.handleCalculationForm))
	dealerMux.HandleFunc("POST /cars/calculations", s.requireSession(s.handleSaveCalculation))
	dealerMux.HandleFunc("GET /cars/calculations/{id}", s.requireSession(s.handleCalculation))
	dealerMux.HandleFunc("POST /cars/calculations/{id}/accept", s.requireSession(s.handleAcceptCalculation))

	return s.securityHeaders(s.checkOrigin(s.requireSetup(s.withSession(s.refuseNUL(s.idempotent(mux)))))), nil
}

// versioned sets how long a static file may be kept.
//
// Asked for with the version the page names, the bytes behind that URL never
// change, so it is kept for a year without asking again. Asked for without
// one, or with a version that is no longer current -- a page loaded before an
// update -- it is revalidated every time, which with the ETag is a 304 and no
// body when nothing changed. The file served is always the current one.
func versioned(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		current := web.Version(r.URL.Path)
		if current != "" {
			w.Header().Set("ETag", `"`+current+`"`)
		}
		if current != "" && r.URL.Query().Get("v") == current {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		next.ServeHTTP(w, r)
	})
}

// Run listens until ctx is cancelled, then shuts down gracefully.
func (s *Server) Run(ctx context.Context, addr string) error {
	handler, err := s.routes()
	if err != nil {
		return err
	}

	srv := &http.Server{
		Addr:    addr,
		Handler: handler,

		// A server without these keeps a slow or dead client's connection
		// forever, and enough of them exhaust the process without anything
		// appearing to be wrong.
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	// The hub ends with ctx, and closes every stream as it does -- before
	// the shutdown below, which would otherwise wait the full twenty seconds
	// for streams that never finish on their own.
	listening := make(chan struct{})
	go func() {
		s.live.Run(ctx)
		close(listening)
	}()
	sending := make(chan struct{})
	go func() {
		s.sendLoop(ctx)
		close(sending)
	}()

	errs := make(chan error, 1)
	go func() {
		s.log.Info("listening", "addr", addr, "release", s.release)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errs <- err
		}
	}()

	select {
	case err := <-errs:
		return err
	case <-ctx.Done():
	}

	// Finish in-flight requests rather than cutting them off. A technician
	// mid-save during a deploy should not lose the save; see the autosave
	// issue for the other half of that promise.
	s.log.Info("shutting down")
	<-listening
	<-sending
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}
