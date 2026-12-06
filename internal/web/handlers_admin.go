package web

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"musiclub/internal/domain"
	"musiclub/internal/store"
)

func (s *Server) handleAdmin(w http.ResponseWriter, r *http.Request) {
	s.renderAdmin(w, r, http.StatusOK, "")
}

type adminView struct {
	Players      []domain.Player
	Season       store.SeasonProgress
	Round        *roundView // the round in progress, if any
	Submissions  []domain.Submission
	Audio        *store.MediaCounts // the round's downloads; nil when there is nothing to say
	DefaultMonth string             // pre-filled in the "start a round" form
}

func (s *Server) renderAdmin(w http.ResponseWriter, r *http.Request, status int, msg string) {
	ctx := r.Context()
	club := clubFrom(ctx)
	players, err := s.players.List(ctx, club.ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	view := adminView{Players: players, DefaultMonth: time.Now().In(s.loc).Format("2006-01")}
	if view.Season, err = s.rounds.Season(ctx, club.ID); err != nil {
		s.serverError(w, r, err)
		return
	}

	round, err := s.rounds.Current(ctx, club.ID)
	switch {
	case err == nil:
		v := s.roundView(ctx, round)
		view.Round = &v
		if view.Submissions, err = s.submissions.List(ctx, club.ID, round.ID); err != nil {
			s.serverError(w, r, err)
			return
		}
		if s.audioDir != "" {
			c, err := s.media.Counts(ctx, club.ID, round.ID)
			if err != nil {
				s.serverError(w, r, err)
				return
			}
			if c != (store.MediaCounts{}) {
				view.Audio = &c
			}
		}
	case !errors.Is(err, store.ErrNotFound):
		s.serverError(w, r, err)
		return
	}
	s.render(w, r, status, "admin", page{Title: "Admin", Error: msg, Data: view})
}

// finishAdmin is finish for a write on the admin page.
func (s *Server) finishAdmin(w http.ResponseWriter, r *http.Request, err error, rules refusals) {
	s.finish(w, r, err, "/admin", rules, func(status int, msg string) { s.renderAdmin(w, r, status, msg) })
}

// handleAdminStartRound kicks off the round for a month: one with a random
// picker, or the season's final.
func (s *Server) handleAdminStartRound(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	_, err := s.roundSvc.StartRound(ctx, clubFrom(ctx).ID, strings.TrimSpace(r.FormValue("month")))
	s.finishAdmin(w, r, err, startRefusals)
}

// handleAdminPlayers is the single endpoint for player management; the form's
// "action" field picks the operation.
func (s *Server) handleAdminPlayers(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	clubID := clubFrom(ctx).ID

	id := formID(r, "player_id")

	var err error
	switch r.FormValue("action") {
	case "add":
		_, err = s.players.Create(ctx, clubID, r.FormValue("name"), r.FormValue("is_admin") != "")
	case "activate":
		err = s.players.SetActive(ctx, clubID, id, true)
	case "deactivate":
		err = s.players.SetActive(ctx, clubID, id, false)
	case "grant_admin":
		err = s.players.SetAdmin(ctx, clubID, id, true)
	case "revoke_admin":
		err = s.players.SetAdmin(ctx, clubID, id, false)
	default:
		s.renderAdmin(w, r, http.StatusBadRequest, "Unknown action.")
		return
	}
	s.finishAdmin(w, r, err, playerRefusals)
}

// handleAdminAdvanceRound lets an admin force a round to advance to the next phase.
func (s *Server) handleAdminAdvanceRound(w http.ResponseWriter, r *http.Request, round domain.Round) {
	err := s.rounds.ForceAdvance(r.Context(), round.ClubID, round.ID, time.Now())
	s.finishAdmin(w, r, err, advanceRefusals)
}

// handleAdminDeleteSubmission deletes a player's submission.
func (s *Server) handleAdminDeleteSubmission(w http.ResponseWriter, r *http.Request, round domain.Round) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64) // 0 isn't any song
	err := s.submissions.Delete(r.Context(), round.ClubID, round.ID, id)
	s.finishAdmin(w, r, err, deleteRefusals)
}
