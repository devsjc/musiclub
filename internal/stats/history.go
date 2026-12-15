package stats

import (
	"context"
	"database/sql"

	"musiclub/internal/db"
)

// History is how the players did in a run of closed rounds.
type History struct {
	Rounds  []HistoryRound  // oldest first
	Players []PlayerHistory // those who took part, highest score first
}

type HistoryRound struct{ Month, Theme string }

// PlayerHistory is a player's score over all the rounds, and in each.
type PlayerHistory struct {
	PlayerScore
	Rounds []Score // in step with History.Rounds
}

// Last is the player's score in the latest round.
func (p PlayerHistory) Last() Score { return p.Rounds[len(p.Rounds)-1] }

type PlayerScore struct {
	PlayerID int64
	Name     string
	Score
}

// Score is what a player got from one or more rounds.
type Score struct {
	Played                                           int // rounds they had a song in
	Points, FavoriteVotes, BestFitVotes, Trendsetter int
	FavoriteWins, BestFitWins, SeasonWins            int
	Guesses                                                  // theirs
	About                                            Guesses // others', about their songs
	// The player's place among the others, from 1; 0 if they have nothing to rank.
	GuessPlace, WinsPlace int
}

// Wins counts those in either category.
func (s Score) Wins() int { return s.FavoriteWins + s.BestFitWins }

// Average is points per round played.
func (s Score) Average() float64 { return float64(s.Points) / float64(max(s.Played, 1)) }

// Guesses counts some guesses and how many were right.
type Guesses struct{ Correct, Total int }

// Pct is the share that were right.
func (g Guesses) Pct() float64 { return 100 * float64(g.Correct) / float64(max(g.Total, 1)) }

// history covers one of the club's seasons, or all if seasonID is 0, up to and
// including a month. A preview also counts the round in review, which is what
// the round's results will show once it's published.
func (s *Store) history(ctx context.Context, clubID, seasonID int64, through string, preview bool) (History, error) {
	src, counted := "player_rounds", "phase = 'closed'"
	if preview {
		src, counted = "all_player_rounds", "phase IN ('closed', 'review')"
	}
	var h History
	var err error
	h.Rounds, err = db.Query(ctx, s.db, func(r *sql.Rows, v *HistoryRound) error {
		return r.Scan(&v.Month, &v.Theme)
	}, `SELECT month, theme FROM rounds
		 WHERE club_id = ?1 AND (?2 = 0 OR season_id = ?2) AND month <= ?3 AND `+counted+` AND NOT is_final
		 ORDER BY month`, clubID, seasonID, through)
	if err != nil {
		return h, err
	}
	totals, err := s.scores(ctx, src, "club_id", counted, clubID, seasonID, through)
	if err != nil {
		return h, err
	}
	rounds, err := s.scores(ctx, src, "month", counted+" AND NOT is_final", clubID, seasonID, through)
	byPlayer := map[int64][]Score{}
	for _, r := range rounds {
		byPlayer[r.PlayerID] = append(byPlayer[r.PlayerID], r.Score)
	}
	for _, t := range totals {
		if t.Played > 0 || t.Guesses.Total > 0 {
			h.Players = append(h.Players, PlayerHistory{t, byPlayer[t.PlayerID]})
		}
	}
	return h, err
}

// scores sums up every player's rounds for each value of a column.
func (s *Store) scores(ctx context.Context, src, per, where string, clubID, seasonID int64, through string) ([]PlayerScore, error) {
	return db.Query(ctx, s.db, func(r *sql.Rows, p *PlayerScore) error {
		return r.Scan(&p.PlayerID, &p.Name, &p.Played, &p.Points, &p.FavoriteVotes, &p.BestFitVotes, &p.Trendsetter,
			&p.FavoriteWins, &p.BestFitWins, &p.SeasonWins, &p.Correct, &p.Total, &p.About.Correct, &p.About.Total,
			&p.GuessPlace, &p.WinsPlace)
	}, `SELECT player_id, name, SUM(played), SUM(points), SUM(favorite_votes), SUM(best_fit_votes), SUM(trendsetter),
		       SUM(favorite_wins), SUM(best_fit_wins), SUM(season_wins), SUM(correct), SUM(guesses), SUM(found_by), SUM(guessed_by),
		       iif(SUM(correct) > 0, DENSE_RANK() OVER (PARTITION BY `+per+` ORDER BY 1.0 * SUM(correct) / SUM(guesses) DESC), 0),
		       iif(SUM(favorite_wins + best_fit_wins) > 0, DENSE_RANK() OVER (PARTITION BY `+per+` ORDER BY SUM(favorite_wins + best_fit_wins) DESC), 0)
		  FROM `+src+`
		 WHERE club_id = ?1 AND (?2 = 0 OR season_id = ?2) AND month <= ?3 AND `+where+`
		 GROUP BY `+per+`, player_id
		 ORDER BY `+per+`, SUM(points) DESC, SUM(favorite_wins + best_fit_wins) DESC, name`, clubID, seasonID, through)
}
