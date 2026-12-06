package store

import (
	"context"
	"time"
)

// advance moves rounds one step on: submitting to voting (which sets the voting
// deadline; a trigger shuffles the songs) or voting to review. Its parameter ?1
// is the time.
const advance = `
	UPDATE rounds
	   SET phase = CASE phase WHEN 'submitting' THEN 'voting' ELSE 'review' END,
	       voting_due_at = CASE phase
	           WHEN 'submitting' THEN datetime(?1, '+' || (SELECT voting_days FROM clubs WHERE id = club_id) || ' days')
	           ELSE voting_due_at END
	 WHERE phase IN ('submitting', 'voting')`

// AdvancePhases advances every round whose deadline has passed or whose active
// players have all submitted or voted.
func (s *Rounds) AdvancePhases(ctx context.Context, now time.Time) error {
	_, err := s.db.ExecContext(ctx, advance+`
		AND (CASE phase WHEN 'submitting' THEN submissions_due_at ELSE voting_due_at END <= ?1
		     OR NOT EXISTS (SELECT 1 FROM checklist c WHERE c.round_id = rounds.id AND c.active AND NOT c.done))`,
		now.UTC().Format(sqliteTime))
	return err
}

// ForceAdvance advances a round without waiting for its deadline or players.
func (s *Rounds) ForceAdvance(ctx context.Context, clubID, roundID int64, now time.Time) error {
	res, err := s.db.ExecContext(ctx, advance+` AND club_id = ?2 AND id = ?3`,
		now.UTC().Format(sqliteTime), clubID, roundID)
	if err != nil {
		return err
	}
	return s.wrongPhaseIfUnchanged(ctx, res, clubID, roundID)
}

// Publish closes a round in review, which makes its results and scores visible.
func (s *Rounds) Publish(ctx context.Context, clubID, roundID int64, now time.Time) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE rounds SET phase = 'closed', closed_at = ? WHERE club_id = ? AND id = ? AND phase = 'review'`,
		now.UTC().Format(sqliteTime), clubID, roundID)
	if err != nil {
		return err
	}
	return s.wrongPhaseIfUnchanged(ctx, res, clubID, roundID)
}

// CheckItem is one player on a round's "who has submitted / voted" checklist.
type CheckItem struct {
	PlayerID int64
	Name     string
	Done     bool
}

// Checklist says who has done what the round's current phase asks for (never
// what they chose). It is empty in phases that ask nothing of the players.
func (s *Rounds) Checklist(ctx context.Context, clubID, roundID int64) ([]CheckItem, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT c.player_id, c.name, c.done FROM checklist c JOIN rounds r ON r.id = c.round_id
		  WHERE r.club_id = ? AND r.id = ? ORDER BY c.name COLLATE NOCASE`, clubID, roundID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []CheckItem
	for rows.Next() {
		var c CheckItem
		if err := rows.Scan(&c.PlayerID, &c.Name, &c.Done); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
