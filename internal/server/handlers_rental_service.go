package server

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/RedaEkengren/FreeSMS/internal/workshop"
)

// ServiceKinds is what a plan can be for.
func (rentalData) ServiceKinds() []string { return workshop.ServiceKinds }

// handleServicePlan makes or changes a unit's plan for a kind of service.
func (s *Server) handleServicePlan(w http.ResponseWriter, r *http.Request) {
	session := sessionFrom(r.Context())
	err := workshop.SetServicePlan(r.Context(), s.pool, session.Scope, r.PathValue("id"), workshop.ServicePlan{
		Kind: r.FormValue("kind"), IntervalMonths: formInt(r, "months"), IntervalKm: formInt(r, "km"),
		DurationMinutes: formInt(r, "hours") * 60, InUse: r.FormValue("end") == ""})
	if s.handoverError(w, r, err) {
		return
	}
	s.submitted(w, r)
	http.Redirect(w, r, "/rental/units/"+r.PathValue("id"), http.StatusSeeOther)
}

// handleServiceDone records that a kind of service was done.
func (s *Server) handleServiceDone(w http.ResponseWriter, r *http.Request) {
	session := sessionFrom(r.Context())
	day, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(r.FormValue("done_on")), s.shopLocation(r))
	if err != nil {
		s.renderError(w, r, http.StatusBadRequest, "That date did not parse", "Use the picker.")
		return
	}
	var km *int64
	if v := strings.TrimSpace(r.FormValue("km")); v != "" {
		n, err := parseScaled(v, 0)
		if err != nil {
			s.renderError(w, r, http.StatusBadRequest, "That did not parse", "Write the kilometres as a whole number.")
			return
		}
		km = &n
	}
	err = workshop.RecordServiceDone(r.Context(), s.pool, session.Scope, r.PathValue("id"), r.FormValue("kind"), day, km, "")
	if s.handoverError(w, r, err) {
		return
	}
	s.submitted(w, r)
	http.Redirect(w, r, "/rental/units/"+r.PathValue("id"), http.StatusSeeOther)
}

func (s *Server) handleRentalService(w http.ResponseWriter, r *http.Request) {
	s.renderRentalService(w, r, rentalData{})
}

func (s *Server) renderRentalService(w http.ResponseWriter, r *http.Request, d rentalData) {
	session := sessionFrom(r.Context())
	horizon, err := workshop.ServiceHorizonOf(r.Context(), s.pool, session.Scope)
	if s.handoverError(w, r, err) {
		return
	}
	rows, err := workshop.ServicesDueSoon(r.Context(), s.pool, session.Scope, horizon)
	if s.handoverError(w, r, err) {
		return
	}
	d.ServiceRows, d.ServiceHorizon = rows, horizon
	s.render(w, r, http.StatusOK, "rentalservice", pageData{Title: "Fleet services", Session: session, Rental: d})
}

// handleRentalServicePlan sets time aside for the services that fall due and
// have none, and says which could not be given any.
func (s *Server) handleRentalServicePlan(w http.ResponseWriter, r *http.Request) {
	session := sessionFrom(r.Context())
	horizon, err := workshop.ServiceHorizonOf(r.Context(), s.pool, session.Scope)
	if s.handoverError(w, r, err) {
		return
	}
	n, left, err := workshop.PlanDueServices(r.Context(), s.pool, session.Scope, horizon)
	if s.handoverError(w, r, err) {
		return
	}
	s.renderRentalService(w, r, rentalData{ServicePlanned: n, ServiceLeft: left, ServiceRan: true})
}

// handleServiceJob opens a workshop job on the unit's car for a service, the job's
// own time replacing what was set aside. The complaint is the shop's own words,
// in the shop's language.
func (s *Server) handleServiceJob(w http.ResponseWriter, r *http.Request) {
	session := sessionFrom(r.Context())
	locale, _ := workshop.ShopLocale(r.Context(), s.pool, session.Scope.ShopID)
	if locale == "" {
		locale = s.locale
	}
	kind := r.FormValue("kind")
	job, err := workshop.StartServiceJob(r.Context(), s.pool, session.Scope, r.PathValue("id"), kind, s.catalogues.For(locale).T(kind))
	if s.handoverError(w, r, err) {
		return
	}
	s.submitted(w, r)
	http.Redirect(w, r, "/jobs/"+job, http.StatusSeeOther)
}

// handleServiceConfirm makes the time set aside for a service a booking.
func (s *Server) handleServiceConfirm(w http.ResponseWriter, r *http.Request) {
	session := sessionFrom(r.Context())
	if err := workshop.ConfirmServiceBlock(r.Context(), s.pool, session.Scope, r.PathValue("id")); s.handoverError(w, r, err) {
		return
	}
	s.submitted(w, r)
	http.Redirect(w, r, "/rental/service", http.StatusSeeOther)
}

// handleServiceHorizon sets how far ahead services that fall due are set aside time for.
func (s *Server) handleServiceHorizon(w http.ResponseWriter, r *http.Request) {
	session := sessionFrom(r.Context())
	if err := workshop.SetServiceHorizon(r.Context(), s.pool, session.Scope, formInt(r, "days")); s.handoverError(w, r, err) {
		return
	}
	s.submitted(w, r)
	http.Redirect(w, r, "/rental/service", http.StatusSeeOther)
}

// handleFleetTyres lists the fleet's cars against a season and a date the shop sets.
func (s *Server) handleFleetTyres(w http.ResponseWriter, r *http.Request) {
	s.renderFleetTyres(w, r, rentalData{})
}

func (s *Server) renderFleetTyres(w http.ResponseWriter, r *http.Request, d rentalData) {
	session := sessionFrom(r.Context())
	season := r.FormValue("season")
	if season == "" {
		season = "winter"
	}
	rows, err := workshop.FleetTyreChange(r.Context(), s.pool, session.Scope, season)
	if s.handoverError(w, r, err) {
		return
	}
	for _, list := range [][]workshop.FleetTyreRow{d.FleetRefused, d.FleetUnplaced} {
		for i, left := range list {
			for _, row := range rows {
				if row.UnitID == left.UnitID {
					list[i] = row
				}
			}
		}
	}
	d.FleetMinutes = fleetMinutes(r)
	d.FleetTyres, d.FleetSeason, d.FleetBy = rows, season, strings.TrimSpace(r.FormValue("by"))
	s.render(w, r, http.StatusOK, "rentaltyres", pageData{Title: "The fleet's tyres", Session: session, Rental: d})
}

// fleetMinutes is how long a car is in for its tyres, as the form says it;
// nothing said is the usual hour, and anything else is for the operation to
// refuse.
func fleetMinutes(r *http.Request) int {
	v := strings.TrimSpace(r.FormValue("minutes"))
	if v == "" {
		return workshop.FleetTyreMinutes
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0
	}
	return n
}

// fleetLeft are units carried as ids, for the page to name as its list does.
func fleetLeft(ids []string) []workshop.FleetTyreRow {
	left := make([]workshop.FleetTyreRow, len(ids))
	for i, id := range ids {
		left[i] = workshop.FleetTyreRow{UnitID: id}
	}
	return left
}

// handleFleetTyreJobs opens a job for each car picked, which holds the car for
// the time set aside for it or the minutes given. A car something holds then is
// named and the rest are opened.
func (s *Server) handleFleetTyreJobs(w http.ResponseWriter, r *http.Request) {
	session := sessionFrom(r.Context())
	locale, _ := workshop.ShopLocale(r.Context(), s.pool, session.Scope.ShopID)
	if locale == "" {
		locale = s.locale
	}
	season := r.FormValue("season")
	what := "Change to winter tyres"
	if season == "summer" {
		what = "Change to summer tyres"
	}
	opened, refused, err := workshop.OpenFleetTyreJobs(r.Context(), s.pool, session.Scope, r.Form["unit"], s.catalogues.For(locale).T(what), fleetMinutes(r))
	if s.handoverError(w, r, err) {
		return
	}
	s.submitted(w, r)
	s.renderFleetTyres(w, r, rentalData{FleetOpened: opened, FleetRefused: fleetLeft(refused), FleetRan: true})
}

// handleFleetTyreAside sets time aside for the change of each car picked,
// before the date it is to be done by. A car with no free stretch is named.
func (s *Server) handleFleetTyreAside(w http.ResponseWriter, r *http.Request) {
	session := sessionFrom(r.Context())
	// A date that cannot be read is no date, which the operation refuses.
	by, _ := time.Parse("2006-01-02", strings.TrimSpace(r.FormValue("by")))
	set, unplaced, err := workshop.SetAsideFleetTyreTime(r.Context(), s.pool, session.Scope, r.Form["unit"], r.FormValue("season"), by, fleetMinutes(r))
	if s.handoverError(w, r, err) {
		return
	}
	s.submitted(w, r)
	s.renderFleetTyres(w, r, rentalData{FleetAside: set, FleetUnplaced: fleetLeft(unplaced), FleetAsideRan: true})
}

// handleCourtesyLend lends a car from the fleet to the customer of a job.
func (s *Server) handleCourtesyLend(w http.ResponseWriter, r *http.Request) {
	session := sessionFrom(r.Context())
	job := r.FormValue("job")
	_, err := workshop.LendCourtesyCar(r.Context(), s.pool, session.Scope, job, r.FormValue("unit"), r.FormValue("plan"), r.FormValue("key"))
	if errors.Is(err, workshop.ErrInvalid) || errors.Is(err, workshop.ErrResourceTaken) {
		s.renderError(w, r, http.StatusBadRequest, "Could not lend the car", trimInvalid(err))
		return
	}
	if s.handoverError(w, r, err) {
		return
	}
	s.submitted(w, r)
	http.Redirect(w, r, "/jobs/"+job, http.StatusSeeOther)
}

// handleCourtesyExtend makes a loan last until the job's promised time.
func (s *Server) handleCourtesyExtend(w http.ResponseWriter, r *http.Request) {
	session := sessionFrom(r.Context())
	job := r.FormValue("job")
	err := workshop.ExtendCourtesyLoan(r.Context(), s.pool, session.Scope, job, r.FormValue("booking"))
	if errors.Is(err, workshop.ErrInvalid) || errors.Is(err, workshop.ErrResourceTaken) {
		s.renderError(w, r, http.StatusBadRequest, "Could not extend the loan", trimInvalid(err))
		return
	}
	if s.handoverError(w, r, err) {
		return
	}
	s.submitted(w, r)
	http.Redirect(w, r, "/jobs/"+job, http.StatusSeeOther)
}
