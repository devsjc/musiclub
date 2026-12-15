package store

import (
	"context"
	"database/sql"

	"musiclub/internal/db"
)

type Notes struct{ db *sql.DB }

func NewNotes(db *sql.DB) *Notes { return &Notes{db: db} }

// Save replaces a round's notes, by section. An empty note removes it.
func (n *Notes) Save(ctx context.Context, clubID, roundID int64, notes map[string]string) error {
	tx, err := n.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for section, body := range notes {
		if body == "" {
			_, err = tx.ExecContext(ctx,
				`DELETE FROM round_notes
				  WHERE section = ? AND round_id IN (SELECT id FROM rounds WHERE id = ? AND club_id = ?)`,
				section, roundID, clubID)
		} else {
			_, err = tx.ExecContext(ctx,
				`INSERT INTO round_notes (round_id, section, body)
				 SELECT id, ?, ? FROM rounds WHERE id = ? AND club_id = ?
				 ON CONFLICT (round_id, section) DO UPDATE SET body = excluded.body`,
				section, body, roundID, clubID)
		}
		if err != nil {
			return ruleError(err, nil)
		}
	}
	return tx.Commit()
}

// List returns a round's notes by section.
func (n *Notes) List(ctx context.Context, clubID, roundID int64) (map[string]string, error) {
	type row struct{ section, body string }
	rows, err := db.Query(ctx, n.db, func(r *sql.Rows, v *row) error {
		return r.Scan(&v.section, &v.body)
	}, `SELECT n.section, n.body FROM round_notes n JOIN rounds r ON r.id = n.round_id
		 WHERE n.round_id = ? AND r.club_id = ?`, roundID, clubID)
	notes := make(map[string]string, len(rows))
	for _, v := range rows {
		notes[v.section] = v.body
	}
	return notes, err
}
