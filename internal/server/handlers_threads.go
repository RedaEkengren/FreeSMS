package server

import (
	"errors"
	"net/http"

	"github.com/RedaEkengren/FreeSMS/internal/workshop"
)

// Conversations between colleagues on a record (#238). The record's page asks
// for its conversation after it has loaded, so the page itself costs nothing
// more to read; the fragment is read through the record's own rule.

// threadData is what the conversation fragment shows.
type threadData struct {
	Kind, ID string
	Messages []workshop.ThreadMessage
	People   []workshop.Colleague
}

// threadRoutes registers a conversation for each kind of record, on the mux of
// the module whose record it is.
func (s *Server) threadRoutes(m routeMux, prefix, kind string) {
	m.HandleFunc("GET "+prefix+"/{id}/thread", s.requireSession(s.handleThread(kind)))
	m.HandleFunc("POST "+prefix+"/{id}/thread", s.requireSession(s.handleThreadPost(kind)))
}

func (s *Server) handleThread(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.threadFragment(w, r, kind, http.StatusOK, "")
	}
}

func (s *Server) threadFragment(w http.ResponseWriter, r *http.Request, kind string, status int, msg string) {
	session := sessionFrom(r.Context())
	id := r.PathValue("id")
	msgs, err := workshop.ThreadOf(r.Context(), s.pool, session.Scope, kind, id)
	if errors.Is(err, workshop.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if s.handoverError(w, r, err) {
		return
	}
	// Reading it is seeing what one was mentioned in.
	if err := workshop.MarkMentionsRead(r.Context(), s.pool, session.Scope, kind, id); err != nil {
		s.log.Error("mark mentions read", "error", err)
	}
	people, err := workshop.Colleagues(r.Context(), s.pool, session.Scope)
	if err != nil {
		s.log.Error("read colleagues", "error", err)
	}
	w.WriteHeader(status)
	s.renderPartial(w, r, "thread", "threadbox", pageData{Session: session, Thread: &threadData{Kind: kind, ID: id, Messages: msgs, People: people}, Error: msg})
}

func (s *Server) handleThreadPost(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		session := sessionFrom(r.Context())
		_ = r.ParseForm()
		_, err := workshop.PostThreadMessage(r.Context(), s.pool, session.Scope, kind, r.PathValue("id"), r.FormValue("body"), r.Form["mention"])
		if errors.Is(err, workshop.ErrInvalid) {
			s.threadFragment(w, r, kind, http.StatusBadRequest, trimInvalid(err))
			return
		}
		if errors.Is(err, workshop.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		if s.handoverError(w, r, err) {
			return
		}
		s.submitted(w, r)
		s.threadFragment(w, r, kind, http.StatusOK, "")
	}
}

// handleThreadEdit writes a message again as its author.
func (s *Server) handleThreadEdit(w http.ResponseWriter, r *http.Request) {
	session := sessionFrom(r.Context())
	_, err := workshop.EditThreadMessage(r.Context(), s.pool, session.Scope, r.FormValue("message"), r.FormValue("body"))
	if errors.Is(err, workshop.ErrInvalid) {
		s.renderError(w, r, http.StatusBadRequest, "Could not change the message", trimInvalid(err))
		return
	}
	if errors.Is(err, workshop.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if s.handoverError(w, r, err) {
		return
	}
	s.submitted(w, r)
	http.Redirect(w, r, r.Header.Get("Referer"), http.StatusSeeOther)
}
