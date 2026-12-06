package stats

import (
	"context"
	"database/sql"
)

func (s *Store) ClubStats(ctx context.Context, clubID int64) (ClubStats, error) {
	cs := ClubStats{ClubID: clubID}
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM rounds WHERE club_id = ? AND phase = 'closed'`, clubID).Scan(&cs.ClosedRounds)
	if err != nil {
		return cs, err
	}

	cs.MatrixPlayers, err = query(ctx, s.db, func(r *sql.Rows, h *PlayerMatrixHeader) error {
		return r.Scan(&h.ID, &h.Name)
	}, `SELECT id, name FROM players WHERE club_id = ? ORDER BY name`, clubID)
	if err != nil {
		return cs, err
	}

	cs.Leaderboard, err = query(ctx, s.db, func(r *sql.Rows, l *LeaderboardRow) error {
		return r.Scan(&l.PlayerID, &l.Name, &l.TotalPoints, &l.RoundsPlayed, &l.AvgPerRound)
	}, `SELECT player_id, name, total_points, rounds_played, COALESCE(1.0 * total_points / NULLIF(rounds_played, 0), 0.0)
		  FROM player_totals WHERE club_id = ?
		 ORDER BY total_points DESC, rounds_played DESC, name`, clubID)
	if err != nil {
		return cs, err
	}

	cs.Honours, err = query(ctx, s.db, func(r *sql.Rows, h *HonourRow) error {
		return r.Scan(&h.PlayerID, &h.Name, &h.FavoriteWins, &h.BestFitWins, &h.OverallWins, &h.Trendsetter)
	}, `SELECT player_id, name, favorite_wins, best_fit_wins, overall_wins, trendsetter
		  FROM player_totals WHERE club_id = ?
		 ORDER BY favorite_wins + best_fit_wins DESC, name`, clubID)
	if err != nil {
		return cs, err
	}

	if cs.GuessStats, err = s.guessStats(ctx, "club_id", clubID); err != nil {
		return cs, err
	}

	type cell struct {
		guesser, submitter int64
		pct                float64
	}
	cells, err := query(ctx, s.db, func(r *sql.Rows, c *cell) error {
		return r.Scan(&c.guesser, &c.submitter, &c.pct)
	}, `SELECT guesser_id, submitter_id, 100.0 * SUM(correct) / COUNT(*)
		  FROM guess_results WHERE club_id = ?
		 GROUP BY guesser_id, submitter_id`, clubID)
	cs.GuessMatrix = make(map[int64]map[int64]float64)
	for _, c := range cells {
		if cs.GuessMatrix[c.guesser] == nil {
			cs.GuessMatrix[c.guesser] = make(map[int64]float64)
		}
		cs.GuessMatrix[c.guesser][c.submitter] = c.pct
	}
	return cs, err
}

func (s *Store) PlayerProfile(ctx context.Context, clubID, playerID int64) (PlayerProfile, error) {
	var p PlayerProfile
	err := s.db.QueryRowContext(ctx,
		`SELECT p.id, p.club_id, p.name, p.active, p.is_admin,
		        t.total_points, t.rounds_played, t.favorite_wins, t.best_fit_wins, t.overall_wins, t.trendsetter
		   FROM players p JOIN player_totals t ON t.player_id = p.id
		  WHERE p.club_id = ? AND p.id = ?`, clubID, playerID).Scan(
		&p.Player.ID, &p.Player.ClubID, &p.Player.Name, &p.Player.Active, &p.Player.IsAdmin,
		&p.TotalPoints, &p.RoundsPlayed, &p.Honours.FavoriteWins, &p.Honours.BestFitWins, &p.Honours.OverallWins, &p.Honours.Trendsetter)
	if err != nil {
		return p, err
	}
	p.Honours.PlayerID, p.Honours.Name = p.Player.ID, p.Player.Name

	p.Songs, err = query(ctx, s.db, func(r *sql.Rows, v *PlayerSongReveal) error {
		return r.Scan(&v.Month, &v.Title, &v.Artist, &v.URL)
	}, `SELECT r.month, s.title, s.artist, s.url
		  FROM submissions s JOIN rounds r ON r.id = s.round_id
		 WHERE s.player_id = ? AND r.phase = 'closed'
		 ORDER BY r.month DESC`, playerID)
	return p, err
}
