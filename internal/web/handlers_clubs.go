package web

import (
	"context"
	"errors"
	"net/http"

	"musiclub/internal/store"
)

// currentRound is the club's open round, or nil if there isn't one.
func (s *Server) currentRound(ctx context.Context) (*roundView, error) {
	round, err := s.rounds.Current(ctx, clubFrom(ctx).ID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	v := s.roundView(ctx, round)
	return &v, err
}

// handleClubHome is the club landing page: the current round, if there is one.
// Newcomers go to the welcome page first.
func (s *Server) handleClubHome(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requirePlayer(w, r); !ok {
		return
	}
	current, err := s.currentRound(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "home", page{Title: clubFrom(r.Context()).Name, Data: current})
}
