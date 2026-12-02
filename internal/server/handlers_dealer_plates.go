package server

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/RedaEkengren/FreeSMS/internal/workshop"
)

// Dealer plates (#171): the licence, its plates and who has them.

// PlateUsePurposes are what a plate is handed out for.
func (dealerData) PlateUsePurposes() []string { return workshop.PlateUsePurposes }

func (s *Server) plateRoutes(m routeMux) {
	m.HandleFunc("GET /cars/stock/{id}/sign", s.requireSession(s.handleCarSign))
	m.HandleFunc("GET /dealer/plates", s.requireSession(s.handlePlates))
	m.HandleFunc("POST /dealer/plates/licence", s.requireSession(s.handlePlateLicence))
	m.HandleFunc("POST /dealer/plates/plate", s.requireSession(s.handlePlateAdd))
	m.HandleFunc("POST /dealer/plates/out", s.requireSession(s.handlePlateOut))
	m.HandleFunc("POST /dealer/plates/back", s.requireSession(s.handlePlateBack))
	m.HandleFunc("POST /dealer/plates/mark", s.requireSession(s.handlePlateMark))
}

func (s *Server) handlePlates(w http.ResponseWriter, r *http.Request) {
	s.platesPage(w, r, http.StatusOK, "")
}

func (s *Server) platesPage(w http.ResponseWriter, r *http.Request, status int, msg string) {
	session := sessionFrom(r.Context())
	plates, err := workshop.DealerPlates(r.Context(), s.pool, session.Scope)
	if s.handoverError(w, r, err) {
		return
	}
	uses, err := workshop.PlateUses(r.Context(), s.pool, session.Scope, "", 100)
	if s.handoverError(w, r, err) {
		return
	}
	d := &dealerData{Plates: plates, PlateUses: uses}
	if session.Scope.Role.RunsTheShop() {
		if d.Licences, err = workshop.DealerLicences(r.Context(), s.pool, session.Scope); err != nil {
			s.log.Error("read dealer licences", "error", err)
		}
	}
	s.render(w, r, status, "dealerplates", pageData{Title: "Dealer plates", Session: session, Dealer: d, Error: msg})
}

// plateDone sends the person back to the page, or shows what was refused.
func (s *Server) plateDone(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, workshop.ErrInvalid) {
		s.platesPage(w, r, http.StatusBadRequest, trimInvalid(err))
		return
	}
	if s.handoverError(w, r, err) {
		return
	}
	s.submitted(w, r)
	http.Redirect(w, r, "/dealer/plates", http.StatusSeeOther)
}

func plateDay(s string) time.Time {
	t, _ := time.Parse("2006-01-02", strings.TrimSpace(s))
	return t
}

func (s *Server) handlePlateLicence(w http.ResponseWriter, r *http.Request) {
	session := sessionFrom(r.Context())
	_, err := workshop.AddDealerLicence(r.Context(), s.pool, session.Scope, workshop.DealerLicence{
		Reference: r.FormValue("reference"), ValidFrom: plateDay(r.FormValue("from")), ValidTo: plateDay(r.FormValue("to")),
		Insurer: r.FormValue("insurer"), Policy: r.FormValue("policy")})
	s.plateDone(w, r, err)
}

func (s *Server) handlePlateAdd(w http.ResponseWriter, r *http.Request) {
	session := sessionFrom(r.Context())
	_, err := workshop.AddDealerPlate(r.Context(), s.pool, session.Scope, r.FormValue("licence"), r.FormValue("plate"))
	s.plateDone(w, r, err)
}

func (s *Server) handlePlateOut(w http.ResponseWriter, r *http.Request) {
	session := sessionFrom(r.Context())
	h := workshop.PlateHandOut{
		PlateID: r.FormValue("plate"), Registration: r.FormValue("registration"), Purpose: r.FormValue("purpose"),
		Category: r.FormValue("category"), LicenceEnd: plateDay(r.FormValue("licence_ends")),
	}
	if loc, err := time.LoadLocation("Local"); err == nil {
		h.Expected, _ = time.ParseInLocation("2006-01-02T15:04", r.FormValue("back"), loc)
	}
	if km := strings.TrimSpace(r.FormValue("km")); km != "" {
		n, err := strconv.Atoi(km)
		if err != nil {
			s.platesPage(w, r, http.StatusBadRequest, "Give the odometer in kilometres, or leave it empty.")
			return
		}
		h.KmOut = &n
	}
	if name := strings.TrimSpace(r.FormValue("driver")); name != "" {
		id, err := workshop.CreateParty(r.Context(), s.pool, session.Scope, workshop.NewParty{Kind: "private", Name: name, Role: workshop.PartyBuyer})
		if err != nil {
			s.plateDone(w, r, err)
			return
		}
		h.DriverID = id
	}
	_, err := workshop.HandOutPlate(r.Context(), s.pool, session.Scope, h)
	s.plateDone(w, r, err)
}

func (s *Server) handlePlateBack(w http.ResponseWriter, r *http.Request) {
	session := sessionFrom(r.Context())
	var km *int
	if v := strings.TrimSpace(r.FormValue("km")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			s.platesPage(w, r, http.StatusBadRequest, "Give the odometer in kilometres, or leave it empty.")
			return
		}
		km = &n
	}
	s.plateDone(w, r, workshop.ReturnPlate(r.Context(), s.pool, session.Scope, r.FormValue("use"), km))
}

func (s *Server) handlePlateMark(w http.ResponseWriter, r *http.Request) {
	session := sessionFrom(r.Context())
	s.plateDone(w, r, workshop.MarkDealerPlate(r.Context(), s.pool, session.Scope, r.FormValue("plate"), r.FormValue("kind"), r.FormValue("reason")))
}

// PlatePurposeLabel is a purpose in words, a catalogue key.
func (dealerData) PlatePurposeLabel(p string) string {
	switch p {
	case "test_drive":
		return "Test drive"
	case "transport":
		return "Transport"
	case "inspection":
		return "Inspection"
	}
	return "Other"
}

// handleCarSign is the windscreen sign of a car: printed from the browser, with
// nothing on it the buyer is not meant to read (#188).
func (s *Server) handleCarSign(w http.ResponseWriter, r *http.Request) {
	session := sessionFrom(r.Context())
	sign, err := workshop.PriceSignOf(r.Context(), s.pool, session.Scope, r.PathValue("id"))
	if s.handoverError(w, r, err) {
		return
	}
	s.render(w, r, http.StatusOK, "carsign", pageData{Title: "Price sign", Session: session, Dealer: &dealerData{Sign: &sign}})
}
