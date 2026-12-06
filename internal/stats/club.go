package stats

import (
	"context"
	"database/sql"

	"musiclub/internal/db"
)

// Seasons returns the club's seasons, newest (the open one) first.
func (s *Store) Seasons(ctx context.Context, clubID int64) ([]Season, error) {
	return db.Query(ctx, s.db, func(r *sql.Rows, v *Season) error {
		return r.Scan(&v.ID, &v.Number, &v.Closed, &v.FinalMonth)
	}, `SELECT n.id, n.number, n.closed_at IS NOT NULL, COALESCE(r.month, '')
		  FROM seasons n LEFT JOIN rounds r ON r.season_id = n.id AND r.is_final AND r.phase = 'closed'
		 WHERE n.club_id = ? ORDER BY n.number DESC`, clubID)
}

// ClubStats covers one of the club's seasons, or all of them if seasonID is 0.
func (s *Store) ClubStats(ctx context.Context, clubID, seasonID int64) (ClubStats, error) {
	cs := ClubStats{ClubID: clubID}
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM rounds WHERE club_id = ?1 AND (?2 = 0 OR season_id = ?2) AND phase = 'closed'`, clubID, seasonID).Scan(&cs.ClosedRounds)
	if err != nil {
		return cs, err
	}

	cs.MatrixPlayers, err = db.Query(ctx, s.db, func(r *sql.Rows, h *PlayerMatrixHeader) error {
		return r.Scan(&h.ID, &h.Name)
	}, `SELECT id, name FROM players WHERE club_id = ? ORDER BY name`, clubID)
	if err != nil {
		return cs, err
	}

	cs.Leaderboard, err = db.Query(ctx, s.db, func(r *sql.Rows, l *LeaderboardRow) error {
		return r.Scan(&l.PlayerID, &l.Name, &l.TotalPoints, &l.RoundsPlayed, &l.AvgPerRound)
	}, `SELECT player_id, name, SUM(total_points) AS points, SUM(rounds_played) AS played,
		       COALESCE(1.0 * SUM(total_points) / NULLIF(SUM(rounds_played), 0), 0.0)
		  FROM player_totals WHERE club_id = ?1 AND (?2 = 0 OR season_id = ?2)
		 GROUP BY player_id
		 ORDER BY points DESC, played DESC, name`, clubID, seasonID)
	if err != nil {
		return cs, err
	}

	cs.Honours, err = db.Query(ctx, s.db, func(r *sql.Rows, h *HonourRow) error {
		return r.Scan(&h.PlayerID, &h.Name, &h.FavoriteWins, &h.BestFitWins, &h.OverallWins, &h.SeasonWins, &h.Trendsetter)
	}, `SELECT player_id, name, SUM(favorite_wins), SUM(best_fit_wins), SUM(overall_wins), SUM(season_wins), SUM(trendsetter)
		  FROM player_totals WHERE club_id = ?1 AND (?2 = 0 OR season_id = ?2)
		 GROUP BY player_id
		 ORDER BY SUM(favorite_wins + best_fit_wins) DESC, name`, clubID, seasonID)
	if err != nil {
		return cs, err
	}

	scope, id := "club_id", clubID
	if seasonID != 0 {
		scope, id = "season_id", seasonID
	}
	if cs.GuessStats, err = s.guessStats(ctx, scope, id); err != nil {
		return cs, err
	}

	type cell struct {
		guesser, submitter int64
		pct                float64
	}
	cells, err := db.Query(ctx, s.db, func(r *sql.Rows, c *cell) error {
		return r.Scan(&c.guesser, &c.submitter, &c.pct)
	}, `SELECT guesser_id, submitter_id, 100.0 * SUM(correct) / COUNT(*)
		  FROM guess_results WHERE `+scope+` = ?
		 GROUP BY guesser_id, submitter_id`, id)
	cs.GuessMatrix = make(map[int64]map[int64]float64)
	for _, c := range cells {
		if cs.GuessMatrix[c.guesser] == nil {
			cs.GuessMatrix[c.guesser] = make(map[int64]float64)
		}
		cs.GuessMatrix[c.guesser][c.submitter] = c.pct
	}
	return cs, err
}

// PlayerProfile covers all seasons.
func (s *Store) PlayerProfile(ctx context.Context, clubID, playerID int64) (PlayerProfile, error) {
	var p PlayerProfile
	err := s.db.QueryRowContext(ctx,
		`SELECT p.id, p.club_id, p.name, p.active, p.is_admin,
		        SUM(t.total_points), SUM(t.rounds_played), SUM(t.favorite_wins), SUM(t.best_fit_wins),
		        SUM(t.overall_wins), SUM(t.season_wins), SUM(t.trendsetter)
		   FROM players p JOIN player_totals t ON t.player_id = p.id
		  WHERE p.club_id = ? AND p.id = ?
		  GROUP BY p.id`, clubID, playerID).Scan(
		&p.Player.ID, &p.Player.ClubID, &p.Player.Name, &p.Player.Active, &p.Player.IsAdmin,
		&p.TotalPoints, &p.RoundsPlayed, &p.Honours.FavoriteWins, &p.Honours.BestFitWins,
		&p.Honours.OverallWins, &p.Honours.SeasonWins, &p.Honours.Trendsetter)
	if err != nil {
		return p, err
	}
	p.Honours.PlayerID, p.Honours.Name = p.Player.ID, p.Player.Name

	p.Songs, err = db.Query(ctx, s.db, func(r *sql.Rows, v *PlayerSongReveal) error {
		return r.Scan(&v.Month, &v.Title, &v.Artist, &v.URL)
	}, `SELECT r.month, s.title, s.artist, s.url
		  FROM submissions s JOIN rounds r ON r.id = s.round_id
		 WHERE s.player_id = ? AND r.phase = 'closed'
		 ORDER BY r.month DESC`, playerID)
	return p, err
}
