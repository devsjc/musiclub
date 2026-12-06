package web

import (
	"errors"
	"net/http"

	"musiclub/internal/store"
)

// handleClubHome is the club landing page: the current round, if there is one.
func (s *Server) handleClubHome(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var current *roundView
	round, err := s.rounds.Current(ctx, clubFrom(ctx).ID)
	switch {
	case err == nil:
		v := s.roundView(ctx, round)
		current = &v
	case !errors.Is(err, store.ErrNotFound):
		s.serverError(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "home", page{Title: clubFrom(ctx).Name, Data: current})
}
