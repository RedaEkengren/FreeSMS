package server

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/RedaEkengren/FreeSMS/internal/access"
	"github.com/RedaEkengren/FreeSMS/internal/auth"
	"github.com/RedaEkengren/FreeSMS/internal/database"
	"github.com/RedaEkengren/FreeSMS/internal/workshop"
)

func (s *Server) handleLoginForm(w http.ResponseWriter, r *http.Request) {
	if sessionFrom(r.Context()).Scope.UserID != "" {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	s.render(w, r, http.StatusOK, "login", pageData{Title: "Sign in"})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	email := r.FormValue("email")
	password := r.FormValue("password")

	token, session, err := auth.Login(r.Context(), s.pool, s.shop(), email, password, r.UserAgent())
	switch {
	case errors.Is(err, auth.ErrBusy):
		// Not judged at all, and not this person's fault: a burst elsewhere
		// has the password checks busy. 503 with a hint, and the address kept
		// in the field so trying again is one press.
		w.Header().Set("Retry-After", "3")
		s.render(w, r, http.StatusServiceUnavailable, "login", pageData{
			Title: "Sign in",
			Email: email,
			Error: "The server is busy. Try again in a moment.",
		})
		return
	case errors.Is(err, auth.ErrThrottled):
		// 429 rather than 401: the credentials were not judged at all, and a
		// client that retries on 401 would hammer a door that is already shut.
		s.render(w, r, http.StatusTooManyRequests, "login", pageData{
			Title: "Sign in",
			Email: email,
			Error: "Too many attempts. Wait a few minutes and try again.",
		})
		return
	case errors.Is(err, auth.ErrInvalidCredentials):
		// One message for a wrong password, an unknown address and a
		// deactivated account. Telling them apart tells whoever is guessing
		// which addresses are worth their time.
		s.render(w, r, http.StatusUnauthorized, "login", pageData{
			Title: "Sign in",
			Email: email,
			Error: "Those details do not match an account.",
		})
		return
	case err != nil:
		s.fault(w, r, "login", err)
		return
	}

	s.setSessionCookie(w, token, session)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(sessionCookie); err == nil && cookie.Value != "" {
		if err := auth.Logout(r.Context(), s.pool, s.shop(), cookie.Value); err != nil {
			s.log.Error("logout", "error", err)
		}
	}
	s.clearSessionCookie(w)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

// renderJobs is the list of open jobs: the home page of whoever works in
// the workshop away from the counter, with the home page's cards above it.
func (s *Server) renderJobs(w http.ResponseWriter, r *http.Request, home *workshop.Home) {
	session := sessionFrom(r.Context())
	jobs, err := workshop.OpenJobs(r.Context(), s.pool, session.Scope)
	if err != nil {
		s.fault(w, r, "list jobs", err)
		return
	}
	s.render(w, r, http.StatusOK, "jobs", pageData{
		Title:   "In the shop",
		Session: session,
		Jobs:    jobs,
		Home:    home,
	})
}

func (s *Server) handleJob(w http.ResponseWriter, r *http.Request) {
	s.renderJob(w, r, "")
}

// handleJobLink makes the customer's link to the job and shows it, once: the
// token is not stored, so there is nowhere to look it up again.
func (s *Server) handleJobLink(w http.ResponseWriter, r *http.Request) {
	session := sessionFrom(r.Context())
	token, err := workshop.CreateJobLink(r.Context(), s.pool, session.Scope, r.PathValue("id"))
	if s.handoverError(w, r, err) {
		return
	}
	s.renderJob(w, r, s.baseURL+"/k/"+token)
}

// handleCustomerStatus is the customer's page: where their car is, and once
// invoiced what is owed. No account; the link is the key.
func (s *Server) handleCustomerStatus(w http.ResponseWriter, r *http.Request) {
	st, err := workshop.JobStatus(r.Context(), s.pool, s.shop(), r.PathValue("token"))
	if errors.Is(err, workshop.ErrShareNotUsable) {
		s.render(w, r, http.StatusNotFound, "status", pageData{
			Locale: s.shopLocale(r),
			Title:  "This link is no longer open",
			Error:  "Ask the workshop for a new one.",
		})
		return
	}
	if err != nil {
		s.log.Error("customer status", "error", err)
		s.render(w, r, http.StatusInternalServerError, "status", pageData{
			Locale: s.shopLocale(r),
			Title:  "Something went wrong", Error: "Try again shortly.",
		})
		return
	}
	s.render(w, r, http.StatusOK, "status", pageData{
		Locale:       s.shopLocale(r),
		Title:        "Your car",
		Status:       st,
		QuoteChanged: r.URL.Query().Get("changed") != "",
	})
}

// handleServiceGone is what a customer's link answers when the module it
// belongs to has been switched off: the same for every link and every
// token, so it says nothing about whether this one was ever valid, and
// offers nothing to press.
func (s *Server) handleServiceGone(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, http.StatusGone, "status", pageData{
		Locale: s.shopLocale(r),
		Title:  "This service is no longer available",
		Error:  "Please contact the shop.",
	})
}

// handleCustomerQuote is the customer's own yes or no to a quote. Bound to the
// version they were shown: an answer to one that has since been replaced is
// not taken for the newer, and they are sent to look at it.
func (s *Server) handleCustomerQuote(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	err := workshop.QuoteAnswerFromLink(r.Context(), s.pool, s.shop(), token,
		r.PathValue("quoteID"), r.FormValue("decision"))
	switch {
	case err == nil:
		http.Redirect(w, r, "/k/"+token, http.StatusSeeOther)
	case errors.Is(err, workshop.ErrQuoteSuperseded):
		http.Redirect(w, r, "/k/"+token+"?changed=1", http.StatusSeeOther)
	case errors.Is(err, workshop.ErrNotAskedYet):
		s.render(w, r, http.StatusConflict, "status", pageData{
			Locale: s.shopLocale(r),
			Title:  "The workshop is still working on the quote",
			Error:  "You can answer it once the workshop has finished it.",
		})
	case errors.Is(err, workshop.ErrShareNotUsable), errors.Is(err, workshop.ErrNotFound):
		s.render(w, r, http.StatusNotFound, "status", pageData{
			Locale: s.shopLocale(r),
			Title:  "This link is no longer open",
			Error:  "Ask the workshop for a new one.",
		})
	case errors.Is(err, workshop.ErrInvalid):
		s.render(w, r, http.StatusBadRequest, "status", pageData{
			Locale: s.shopLocale(r),
			Title:  "That did not go through", Error: "Open the link again and try once more.",
		})
	default:
		s.log.Error("customer quote", "error", err)
		s.render(w, r, http.StatusInternalServerError, "status", pageData{
			Locale: s.shopLocale(r),
			Title:  "Something went wrong", Error: "Try again shortly.",
		})
	}
}

func (s *Server) renderJob(w http.ResponseWriter, r *http.Request, linkURL string) {
	session := sessionFrom(r.Context())
	// Every read in one transaction, and the page rendered after it ends: a
	// slow phone does not hold a connection open while it downloads.
	var page pageData
	var err error
	database.Reading(r.Context(), s.pool, session.Scope, func(ctx context.Context) {
		page, err = s.readJob(r.WithContext(ctx), linkURL)
	})
	if errors.Is(err, workshop.ErrNotFound) {
		// A work order belonging to another shop is not there, so this is the
		// same 404 as one that never existed. Row level security makes that
		// the natural outcome rather than something a handler has to remember.
		s.renderError(w, r, http.StatusNotFound, "Not found", "No such job.")
		return
	}
	if err != nil {
		s.fault(w, r, "read job", err)
		return
	}
	s.render(w, r, http.StatusOK, "job", page)
}

// readJob reads what the job page shows. Only the job itself failing loses
// the page; any other read that fails is logged and left off.
func (s *Server) readJob(r *http.Request, linkURL string) (pageData, error) {
	session := sessionFrom(r.Context())
	id := r.PathValue("id")

	job, lines, err := workshop.JobByID(r.Context(), s.pool, session.Scope, id)
	if err != nil {
		return pageData{}, err
	}

	progress, err := workshop.ProgressFor(r.Context(), s.pool, session.Scope, id)
	if err != nil {
		s.log.Error("read progress", "error", err)
	}

	requests, err := workshop.PartRequestsFor(r.Context(), s.pool, session.Scope, id)
	if err != nil {
		s.log.Error("read part requests", "error", err)
	}
	findings, err := workshop.FindingsFor(r.Context(), s.pool, session.Scope, id)
	if err != nil {
		s.log.Error("read findings", "error", err)
	}
	finalCheck, err := workshop.FinalCheckFor(r.Context(), s.pool, session.Scope, id)
	if err != nil {
		s.log.Error("read final check", "error", err)
	}
	tasks, err := workshop.TasksFor(r.Context(), s.pool, session.Scope, id)
	if err != nil {
		s.log.Error("read tasks", "error", err)
	}
	taskCounts := workshop.CountTasks(tasks)
	next := stateChoices(session.Scope.Role, workshop.State(job.State), job.HasWork)
	// Not offered until the final check is done, where the shop requires
	// one. SetState refuses it too; this keeps the page honest about it.
	if (finalCheck.Required && !finalCheck.Done) || taskCounts.Outstanding > 0 {
		kept := next[:0]
		for _, st := range next {
			if st != workshop.StateReady {
				kept = append(kept, st)
			}
		}
		next = kept
	}
	jobParts, err := workshop.PartsOnJob(r.Context(), s.pool, session.Scope, id)
	if err != nil {
		s.log.Error("read parts on job", "error", err)
	}
	presence, err := workshop.PresenceFor(r.Context(), s.pool, session.Scope, id)
	if err != nil {
		s.log.Error("read presence", "error", err)
	}

	jobPlan, err := workshop.PlanFor(r.Context(), s.pool, session.Scope, id)
	if err != nil {
		s.log.Error("read plan", "error", err)
	}
	var planTechs []workshop.PlannerRow
	if session.Scope.Role.SeesCustomerPersonalData() {
		if planTechs, err = workshop.PlannerRows(r.Context(), s.pool, session.Scope); err != nil {
			s.log.Error("read technicians", "error", err)
		}
	}

	// What the customer answered on their link: the front desk's to price.
	// Not fetched for a technician at all, so there is nothing to hide.
	var answers []workshop.CustomerAnswer
	var contacts []workshop.CustomerContact
	if session.Scope.Role.SeesCustomerPersonalData() {
		if answers, err = workshop.CustomerAnswers(r.Context(), s.pool, session.Scope, id); err != nil {
			s.log.Error("read customer answers", "error", err)
		}
		if contacts, err = workshop.ContactsFor(r.Context(), s.pool, session.Scope, id); err != nil {
			s.log.Error("read contacts", "error", err)
		}
	}

	inspections, err := workshop.InspectionsFor(r.Context(), s.pool, session.Scope, id)
	if err != nil {
		s.log.Error("read inspections", "error", err)
	}
	templates, err := workshop.Templates(r.Context(), s.pool, session.Scope)
	if err != nil {
		s.log.Error("read templates", "error", err)
	}

	// Stored times for this vehicle, so the counter can price a job from what
	// the shop already knows rather than from memory.
	var suggestions []workshop.Suggestion
	var labourRate int64
	if session.Scope.Role.SeesCustomerPersonalData() {
		suggestions, err = workshop.SuggestFor(r.Context(), s.pool, session.Scope, job.VehicleID)
		if err != nil {
			s.log.Error("suggest labour times", "error", err)
		}
		labourRate, err = workshop.LabourRate(r.Context(), s.pool, session.Scope)
		if err != nil {
			s.log.Error("labour rate", "error", err)
		}
	}

	// What is on the shelf, so the counter prices a part onto the job rather
	// than typing a number and leaving the stock untouched.
	// A short list, not the catalogue: the whole shelf inline is thousands of
	// lines in a workshop that stocks properly. The search box beside it is
	// how the rest is reached.
	var stocked []workshop.Part
	if session.Scope.Role.SeesCustomerPersonalData() {
		stocked, err = workshop.PartsForJob(r.Context(), s.pool, session.Scope, id, "")
		if err != nil {
			s.log.Error("read parts", "error", err)
		}
	}

	// The shop's ways of taking money in person, for a job paid as it is
	// invoiced (#156): the counter says which.
	var counterFlows []workshop.CounterFlow
	if session.Scope.Role.SeesCustomerPersonalData() {
		if counterFlows, err = workshop.CounterPaymentFlows(r.Context(), s.pool, session.Scope); err != nil {
			s.log.Error("read payment flows", "error", err)
		}
	}

	// Telling the customer from here: what there is to tell, how, and what
	// was sent. The counter's.
	var messages []workshop.OutboundMessage
	var tell []string
	if session.Scope.Role.SeesCustomerPersonalData() {
		if messages, err = workshop.MessagesFor(r.Context(), s.pool, session.Scope, id); err != nil {
			s.log.Error("read messages", "error", err)
		}
		switch job.State {
		case "ready":
			tell = append(tell, "ready")
		case "awaiting_parts":
			tell = append(tell, "waiting_part")
		}
		for _, in := range inspections {
			if in.Completed() && len(in.Findings()) > 0 {
				tell = append(tell, "answer")
				break
			}
		}
	}

	// The quote the customer was shown and what they answered: the desk's.
	var quote workshop.QuoteView
	if session.Scope.Role.SeesCustomerPersonalData() {
		if quote, err = workshop.QuoteFor(r.Context(), s.pool, session.Scope, id); err != nil {
			s.log.Error("read quote", "error", err)
		}
		// A button that is always refused is not shown: approval is recorded
		// as the customer's answer, not pressed.
		if !quote.CanApprove {
			kept := next[:0]
			for _, st := range next {
				if st != workshop.StateApproved {
					kept = append(kept, st)
				}
			}
			next = kept
		}
	}

	// Only the front desk sees documents; a technician has no use for them
	// and they carry the customer's name.
	var invoices []workshop.Invoice
	var contact workshop.Contact
	var surcharges []workshop.SurchargeLine
	// What the invoice would add, shown with the total so the figure read
	// out on the telephone is the one the invoice prints -- to whoever is
	// shown the total, a technician the prices are opened for included.
	if session.Scope.SeesOnJob(access.FieldLinePrices) {
		if surcharges, err = workshop.PreviewSurcharges(r.Context(), s.pool, session.Scope, id); err != nil {
			s.log.Error("preview surcharges", "error", err)
		}
	}
	if session.Scope.Role.SeesCustomerPersonalData() {
		invoices, err = workshop.InvoicesFor(r.Context(), s.pool, session.Scope, id)
		if err != nil {
			s.log.Error("read invoices", "error", err)
		}
		// Who to ring. The board carries the name and the job did not, so a
		// front desk reading a job had nobody to call about it.
		contact, err = workshop.ContactFor(r.Context(), s.pool, session.Scope, id)
		if err != nil {
			s.log.Error("read contact", "error", err)
		}
	}

	// What the shop has opened for a technician (#225): nothing read when
	// nothing is.
	var techJob workshop.TechnicianJob
	if session.Scope.OpenedForTechnician() {
		if techJob, err = workshop.TechnicianJobFor(r.Context(), s.pool, session.Scope, id); err != nil {
			s.log.Error("read what is opened for the technician", "error", err)
		}
	}

	// The cars lent for the job (#209): which and until when, to anybody who
	// reads the job; what it may be lent from only to the rental desk.
	var courtesy rentalData
	if session.Scope.Uses(access.Rental) {
		courtesy.Key = newFormKey()
		if courtesy.Courtesy, err = workshop.CourtesyOf(r.Context(), s.pool, session.Scope, id); err != nil {
			s.log.Error("read courtesy cars", "error", err)
		}
		if session.Scope.Role.HandsOverRentals() && !slices.Contains([]string{"invoiced", "closed", "declined", "cancelled"}, job.State) {
			if courtesy.CourtesyUnits, err = workshop.RentalUnits(r.Context(), s.pool, session.Scope); err != nil {
				s.log.Error("read rental units", "error", err)
			}
			if courtesy.CourtesyPlans, err = workshop.RatePlans(r.Context(), s.pool, session.Scope); err != nil {
				s.log.Error("read rate plans", "error", err)
			}
		}
	}

	step := workshop.NextStep(workshop.StepFacts{
		NothingDone:   !job.HasWork,
		State:         workshop.State(job.State),
		HasCustomer:   job.HasCustomer,
		HasTechnician: job.AssignedTo != "",
		HasPromise:    job.PromisedAt != nil,
		QuoteKnown:    session.Scope.Role.SeesCustomerPersonalData(),
		PendingLines:  quote.Pending,
		QuoteOut:      quote.Latest != nil && quote.Latest.Decision == nil,
		FinalRequired: finalCheck.Required,
		FinalDone:     finalCheck.Done,
		OpenRequests:  job.OpenRequests,
	})

	return pageData{
		Title:        "Job",
		Rental:       courtesy,
		CounterFlows: counterFlows,
		Session:      session,
		Step:         step,
		Job:          job,
		Progress:     progress,
		Lines:        lines,
		Next:         next,
		FinalCheck:   finalCheck,
		Totals:       workshop.TotalsWith(lines, surcharges),
		Surcharges:   surcharges,
		Invoices:     invoices,
		Contact:      contact,
		Requests:     requests,
		Findings:     findings,
		Tasks:        tasks,
		TaskCounts:   taskCounts,
		Answers:      answers,
		Quote:        quote,
		Presence:     presence,
		JobPlan:      jobPlan,
		PlanTechs:    planTechs,
		JobParts:     jobParts,
		Contacts:     contacts,
		ShareURL:     linkURL,
		Inspections:  inspections,
		Templates:    templates,
		Suggestions:  suggestions,
		Parts:        stocked,
		LabourRate:   labourRate,
		TechJob:      techJob,
		Messages:     messages,
		Tell:         tell,
		CanText:      s.sms != nil,
		CanEmail:     s.email != nil,
	}, nil
}

// handleClock starts or stops the caller's clock and returns the button.
//
// The response is the block htmx swapped from, so the page does not reload and
// a technician does not lose their place on a phone.
func (s *Server) handleClock(in bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		session := sessionFrom(r.Context())
		id := r.PathValue("id")

		var err error
		if in {
			err = workshop.ClockIn(r.Context(), s.pool, session.Scope, id)
		} else {
			err = workshop.ClockOut(r.Context(), s.pool, session.Scope, id)
		}
		if errors.Is(err, workshop.ErrNotFound) {
			http.Error(w, "no such job", http.StatusNotFound)
			return
		}
		// 409 rather than 400: the request was well formed and the answer
		// depends on the state of the order, which may have changed under a
		// page that was already open.
		if errors.Is(err, workshop.ErrFinished) {
			http.Error(w, workshop.ErrFinished.Error(), http.StatusConflict)
			return
		}
		if err != nil {
			s.log.Error("clock", "in", in, "error", err)
			http.Error(w, "could not change the clock", http.StatusInternalServerError)
			return
		}

		// Read the job back rather than assuming the new state. If something
		// else stopped the clock in between, the button must show what is
		// true, not what this request intended.
		job, _, err := workshop.JobByID(r.Context(), s.pool, session.Scope, id)
		if err != nil {
			http.Error(w, "could not read the job back", http.StatusInternalServerError)
			return
		}
		s.renderPartial(w, r, "job", "clock", pageData{Session: session, Job: job})
	}
}

// stateChoices offers each role only the moves that are theirs.
//
// A technician seeing "invoiced" would be reading somebody else's job, and a
// button they cannot press is a button that teaches them to ignore the row it
// sits in.
//
// The moves offered are those any role the person holds may make.
func stateChoices(role access.Roles, from workshop.State, hasWork bool) []workshop.State {
	var out []workshop.State
	for _, to := range workshop.AvailableStates(from, hasWork) {
		if workshop.MayTransition(role, from, to) {
			out = append(out, to)
		}
	}
	return out
}
