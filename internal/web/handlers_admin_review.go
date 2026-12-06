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

// reviewError shows why an edit on the review page was refused.
func (s *Server) reviewError(w http.ResponseWriter, r *http.Request, round domain.Round, err error) {
	if status, msg, ok := reviewRefusals.match(err); ok {
		s.renderReview(w, r, round, status, msg)
		return
	}
	s.serverError(w, r, err)
}

func (s *Server) handleAdminSongKeys(w http.ResponseWriter, r *http.Request, round domain.Round) {
	club := clubFrom(r.Context())
	subID, err := strconv.ParseInt(r.FormValue("submission_id"), 10, 64)
	if err != nil {
		s.fail(w, r, http.StatusBadRequest, "Invalid submission ID")
		return
	}
	if err := s.roundSvc.SetSongKey(r.Context(), club.ID, round.ID, subID, r.FormValue("song_key")); err != nil {
		s.reviewError(w, r, round, err)
		return
	}
	http.Redirect(w, r, "/c/"+club.Slug+"/admin/rounds/"+round.Month+"/review", http.StatusSeeOther)
}

func (s *Server) handleAdminQuotes(w http.ResponseWriter, r *http.Request, round domain.Round) {
	ctx := r.Context()
	club := clubFrom(ctx)

	if r.FormValue("action") == "delete" {
		quoteID, err := strconv.ParseInt(r.FormValue("quote_id"), 10, 64)
		if err != nil {
			s.fail(w, r, http.StatusBadRequest, "Invalid quote ID")
			return
		}
		if err := s.roundSvc.DeleteFeaturedQuote(ctx, club.ID, round.ID, quoteID); err != nil {
			s.reviewError(w, r, round, err)
			return
		}
	} else {
		subID, err := strconv.ParseInt(r.FormValue("submission_id"), 10, 64)
		if err != nil {
			s.fail(w, r, http.StatusBadRequest, "Invalid submission ID")
			return
		}
		cat := domain.QuoteCategory(strings.TrimSpace(r.FormValue("category")))
		var ballotID *int64
		if bID, err := strconv.ParseInt(r.FormValue("ballot_id"), 10, 64); err == nil && bID > 0 {
			ballotID = &bID
		}
		if err := s.roundSvc.AddFeaturedQuote(ctx, club.ID, round.ID, subID, cat, ballotID, r.FormValue("quote")); err != nil {
			s.reviewError(w, r, round, err)
			return
		}
	}
	http.Redirect(w, r, "/c/"+club.Slug+"/admin/rounds/"+round.Month+"/review", http.StatusSeeOther)
}

func (s *Server) handleAdminPublish(w http.ResponseWriter, r *http.Request, round domain.Round) {
	ctx := r.Context()
	club := clubFrom(ctx)
	force := r.FormValue("confirm_uncurated") == "1"
	err := s.roundSvc.Publish(ctx, club.ID, round.ID, force)
	if err == nil {
		http.Redirect(w, r, "/c/"+club.Slug+"/rounds/"+round.Month+"/results", http.StatusSeeOther)
		return
	}
	if status, msg, ok := publishRefusals.match(err); ok {
		s.renderReview(w, r, round, status, msg)
		return
	}
	s.serverError(w, r, err)
}
