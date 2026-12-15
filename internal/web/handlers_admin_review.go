package web

import (
	"net/http"
	"strconv"
	"strings"

	"musiclub/internal/domain"
)

func (s *Server) handleAdminReview(w http.ResponseWriter, r *http.Request, round domain.Round) {
	s.renderReview(w, r, round, http.StatusOK, "")
}

// renderReview shows the review page. A round that isn't ready for review goes
// back to its own page.
func (s *Server) renderReview(w http.ResponseWriter, r *http.Request, round domain.Round, status int, msg string) {
	ctx := r.Context()
	club := clubFrom(ctx)
	if round.Phase != domain.PhaseReview && round.Phase != domain.PhaseClosed {
		http.Redirect(w, r, "/c/"+club.Slug+"/rounds/"+round.Month, http.StatusSeeOther)
		return
	}

	data, err := s.roundSvc.Review(ctx, club.ID, round.ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.render(w, r, status, "review", page{Title: "Review " + round.Month, Error: msg, Data: data})
}

// finishReview is finish for an edit on the review page.
func (s *Server) finishReview(w http.ResponseWriter, r *http.Request, round domain.Round, err error) {
	s.finish(w, r, err, "/admin/rounds/"+round.Month+"/review", reviewRefusals, func(status int, msg string) {
		s.renderReview(w, r, round, status, msg)
	})
}

func (s *Server) handleAdminSongKeys(w http.ResponseWriter, r *http.Request, round domain.Round) {
	err := s.roundSvc.SetSongKey(r.Context(), round.ClubID, round.ID, formID(r, "submission_id"), r.FormValue("song_key"))
	s.finishReview(w, r, round, err)
}

func (s *Server) handleAdminQuotes(w http.ResponseWriter, r *http.Request, round domain.Round) {
	if r.FormValue("action") == "delete" {
		s.finishReview(w, r, round, s.quotes.Delete(r.Context(), round.ClubID, round.ID, formID(r, "quote_id")))
		return
	}
	var ballotID *int64
	if id := formID(r, "ballot_id"); id > 0 {
		ballotID = &id
	}
	category := domain.QuoteCategory(strings.TrimSpace(r.FormValue("category")))
	err := s.roundSvc.AddFeaturedQuote(r.Context(), round.ClubID, round.ID, formID(r, "submission_id"), category, ballotID, r.FormValue("quote"))
	s.finishReview(w, r, round, err)
}

// handleAdminNotes saves the notes written on the results preview.
func (s *Server) handleAdminNotes(w http.ResponseWriter, r *http.Request, round domain.Round) {
	notes := make(map[string]string, len(domain.NoteSections))
	for _, section := range domain.NoteSections {
		notes[section] = r.FormValue("note_" + section)
	}
	err := s.roundSvc.SetNotes(r.Context(), round.ClubID, round.ID, notes)
	s.finish(w, r, err, "/rounds/"+round.Month+"/results", notesRefusals, func(status int, msg string) {
		if round.Phase != domain.PhaseReview { // nothing to preview
			s.fail(w, r, status, msg)
			return
		}
		s.renderResults(w, r, round, status, msg)
	})
}

func (s *Server) handleAdminPublish(w http.ResponseWriter, r *http.Request, round domain.Round) {
	err := s.roundSvc.Publish(r.Context(), round.ClubID, round.ID, r.FormValue("confirm_uncurated") == "1")
	s.finish(w, r, err, "/rounds/"+round.Month+"/results", publishRefusals, func(status int, msg string) {
		s.renderReview(w, r, round, status, msg)
	})
}

// formID reads an ID from the form. A missing or malformed one is 0, which no
// row has.
func formID(r *http.Request, field string) int64 {
	id, _ := strconv.ParseInt(r.FormValue(field), 10, 64)
	return id
}
