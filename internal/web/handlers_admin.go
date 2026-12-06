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

type adminSubmission struct {
	ID         int64
	PlayerName string
}

type adminView struct {
	Players      []domain.Player
	Season       store.SeasonProgress
	Round        *roundView // the round in progress, if any
	Submissions  []adminSubmission
	DefaultMonth string // pre-filled in the "start a round" form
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
	if errors.Is(err, store.ErrNotFound) {
		s.render(w, r, status, "admin", page{Title: "Admin", Error: msg, Data: view})
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	v, err := s.roundView(ctx, round)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	view.Round = &v

	subs, err := s.roundSvc.ListSubmissions(ctx, club.ID, round.ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	names := make(map[int64]string, len(players))
	for _, p := range players {
		names[p.ID] = p.Name
	}
	for _, sub := range subs {
		view.Submissions = append(view.Submissions, adminSubmission{ID: sub.ID, PlayerName: names[sub.PlayerID]})
	}
	s.render(w, r, status, "admin", page{Title: "Admin", Error: msg, Data: view})
}

// handleAdminStartRound kicks off the round for a month: one with a random
// picker, or the season's final.
func (s *Server) handleAdminStartRound(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	_, err := s.roundSvc.StartRound(ctx, clubFrom(ctx).ID, strings.TrimSpace(r.FormValue("month")))
	if err == nil {
		http.Redirect(w, r, clubPath(ctx, "/admin"), http.StatusSeeOther)
		return
	}
	if status, msg, ok := startRefusals.match(err); ok {
		s.renderAdmin(w, r, status, msg)
		return
	}
	s.serverError(w, r, err)
}

// handleAdminPlayers is the single endpoint for player management; the form's
// "action" field picks the operation.
func (s *Server) handleAdminPlayers(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	clubID := clubFrom(ctx).ID

	var err error
	switch action := r.FormValue("action"); action {
	case "add":
		_, err = s.players.Create(ctx, clubID, r.FormValue("name"), r.FormValue("is_admin") != "")
	case "activate", "deactivate", "grant_admin", "revoke_admin":
		var id int64
		if id, err = strconv.ParseInt(r.FormValue("player_id"), 10, 64); err != nil {
			err = store.ErrNotFound
			break
		}
		switch action {
		case "activate":
			err = s.players.SetActive(ctx, clubID, id, true)
		case "deactivate":
			err = s.players.SetActive(ctx, clubID, id, false)
		case "grant_admin":
			err = s.players.SetAdmin(ctx, clubID, id, true)
		case "revoke_admin":
			err = s.players.SetAdmin(ctx, clubID, id, false)
		}
	default:
		s.renderAdmin(w, r, http.StatusBadRequest, "Unknown action.")
		return
	}

	if err == nil {
		http.Redirect(w, r, clubPath(ctx, "/admin"), http.StatusSeeOther)
		return
	}
	if status, msg, ok := playerRefusals.match(err); ok {
		s.renderAdmin(w, r, status, msg)
		return
	}
	s.serverError(w, r, err)
}

// handleAdminAdvanceRound lets an admin force a round to advance to the next phase.
func (s *Server) handleAdminAdvanceRound(w http.ResponseWriter, r *http.Request, round domain.Round) {
	err := s.roundSvc.AdvanceRound(r.Context(), round.ClubID, round.ID)
	if err == nil {
		http.Redirect(w, r, clubPath(r.Context(), "/admin"), http.StatusSeeOther)
		return
	}
	if status, msg, ok := advanceRefusals.match(err); ok {
		s.renderAdmin(w, r, status, msg)
		return
	}
	s.serverError(w, r, err)
}

// handleAdminDeleteSubmission deletes a player's submission.
func (s *Server) handleAdminDeleteSubmission(w http.ResponseWriter, r *http.Request, round domain.Round) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, r, http.StatusNotFound, "Invalid submission ID.")
		return
	}

	err = s.roundSvc.DeleteSubmission(r.Context(), round.ClubID, round.ID, id)
	switch {
	case err == nil:
		http.Redirect(w, r, clubPath(r.Context(), "/admin"), http.StatusSeeOther)
		return
	case errors.Is(err, store.ErrNotFound):
		s.fail(w, r, http.StatusNotFound, "Submission not found.")
		return
	}
	if status, msg, ok := deleteRefusals.match(err); ok {
		s.renderAdmin(w, r, status, msg)
		return
	}
	s.serverError(w, r, err)
}
