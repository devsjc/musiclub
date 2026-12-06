package stats

import (
	"context"
	"database/sql"
)

// query runs a query and scans each row into a T.
func query[T any](ctx context.Context, db *sql.DB, scan func(*sql.Rows, *T) error, q string, args ...any) ([]T, error) {
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []T
	for rows.Next() {
		var v T
		if err := scan(rows, &v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// guessStats summarises the guesses where the scope column ("round_id",
// "season_id" or "club_id") is id.
func (s *Store) guessStats(ctx context.Context, scope string, id int64) (GuessStats, error) {
	by := func(player string) ([]GuessStat, error) {
		return query(ctx, s.db, func(r *sql.Rows, g *GuessStat) error {
			return r.Scan(&g.PlayerID, &g.Name, &g.Correct, &g.Total, &g.Pct)
		}, `SELECT p.id, p.name, SUM(g.correct), COUNT(*), 100.0 * SUM(g.correct) / COUNT(*) AS pct
			  FROM guess_results g JOIN players p ON p.id = g.`+player+`
			 WHERE g.`+scope+` = ?
			 GROUP BY p.id
			 ORDER BY pct DESC, p.name`, id)
	}

	var gs GuessStats
	err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(100.0 * SUM(correct) / COUNT(*), 0.0) FROM guess_results WHERE `+scope+` = ?`, id).Scan(&gs.OverallCorrectPct)
	if err != nil {
		return gs, err
	}
	if gs.BySubmitter, err = by("submitter_id"); err != nil {
		return gs, err
	}
	gs.ByGuesser, err = by("guesser_id")
	return gs, err
}
