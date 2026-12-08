package web

import (
	"net/http"
	"strconv"

	"musiclub/internal/domain"
	"musiclub/internal/stats"
)

func (s *Server) handleRoundResults(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	club := clubFrom(ctx)

	month := r.PathValue("month")
	rnd, err := s.rounds.ByMonth(ctx, club.ID, month)
	if err != nil {
		s.fail(w, r, http.StatusNotFound, "Not found")
		return
	}
	if rnd.Phase != domain.PhaseClosed {
		http.Redirect(w, r, "/c/"+club.Slug+"/rounds/"+month, http.StatusSeeOther)
		return
	}

	if rnd.IsFinal {
		finalists, err := s.finals.List(ctx, club.ID, rnd.ID)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		s.render(w, r, http.StatusOK, "final_results", page{
			Title: "Results - " + rnd.Month,
			Data:  map[string]any{"Round": rnd, "Finalists": finalists},
		})
		return
	}

	summary, err := s.stats.MonthSummary(ctx, rnd.ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	current, err := s.currentRound(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	s.render(w, r, http.StatusOK, "results", page{
		Title: "Results - " + rnd.Month,
		Data: map[string]any{
			"Round":   rnd,
			"Summary": summary,
			"Current": current,
			"Race":    newRace(summary.History),
		},
	})
}

// handleClubStats shows one season, ?season=N (the open one by default), or ?season=all.
func (s *Server) handleClubStats(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	club := clubFrom(ctx)

	seasons, err := s.stats.Seasons(ctx, club.ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	var season stats.Season // zero for all of them
	if want := r.FormValue("season"); want != "all" {
		for _, n := range seasons {
			if want == strconv.Itoa(n.Number) || want == "" && !n.Closed {
				season = n
			}
		}
		if season.ID == 0 {
			s.fail(w, r, http.StatusNotFound, "No such season.")
			return
		}
	}
	cs, err := s.stats.ClubStats(ctx, club.ID, season.ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	s.render(w, r, http.StatusOK, "stats", page{
		Title: "Stats - " + club.Name,
		Data: map[string]any{
			"ClubStats": cs,
			"Race":      newRace(cs.History),
			"Season":    season,
			"Seasons":   seasons,
		},
	})
}

func (s *Server) handlePlayerStats(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	club := clubFrom(ctx)

	idStr := r.PathValue("id")
	playerID, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		s.fail(w, r, http.StatusNotFound, "Not found")
		return
	}

	profile, err := s.stats.PlayerProfile(ctx, club.ID, playerID)
	if err != nil {
		s.fail(w, r, http.StatusNotFound, "Not found")
		return
	}

	s.render(w, r, http.StatusOK, "player_stats", page{
		Title: "Stats - " + profile.Name,
		Data: map[string]any{
			"Profile": profile,
		},
	})
}
