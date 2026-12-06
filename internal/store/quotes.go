package store

import (
	"context"
	"database/sql"

	"musiclub/internal/domain"
)

type Quotes struct{ db *sql.DB }

func NewQuotes(db *sql.DB) *Quotes { return &Quotes{db: db} }

// Add inserts a featured quote.
func (q *Quotes) Add(ctx context.Context, clubID int64, quote domain.FeaturedQuote) error {
	res, err := q.db.ExecContext(ctx,
		`INSERT INTO featured_quotes (round_id, category, submission_id, ballot_id, quote)
		 SELECT id, ?, ?, ?, ? FROM rounds WHERE id = ? AND club_id = ?`,
		quote.Category, quote.SubmissionID, quote.BallotID, quote.Quote, quote.RoundID, clubID)
	if err != nil {
		return ruleError(err, ErrNotFound)
	}
	return notFoundIfUnchanged(res)
}

// Delete removes a featured quote.
func (q *Quotes) Delete(ctx context.Context, clubID, roundID, quoteID int64) error {
	res, err := q.db.ExecContext(ctx,
		`DELETE FROM featured_quotes
		  WHERE id = ? AND round_id IN (SELECT id FROM rounds WHERE id = ? AND club_id = ?)`,
		quoteID, roundID, clubID)
	if err != nil {
		return ruleError(err, nil)
	}
	return notFoundIfUnchanged(res)
}

// Missing says whether the round is in review with winners but no quotes yet.
func (q *Quotes) Missing(ctx context.Context, clubID, roundID int64) (bool, error) {
	var missing bool
	err := q.db.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM rounds r JOIN winners w ON w.round_id = r.id
		                 WHERE r.club_id = ? AND r.id = ? AND r.phase = 'review' AND w.category IN ('favorite', 'best_fit')
		                   AND NOT EXISTS (SELECT 1 FROM featured_quotes f WHERE f.round_id = r.id))`,
		clubID, roundID).Scan(&missing)
	return missing, err
}

func (q *Quotes) List(ctx context.Context, clubID, roundID int64) ([]domain.FeaturedQuote, error) {
	rows, err := q.db.QueryContext(ctx,
		`SELECT q.id, q.round_id, q.category, q.submission_id, q.ballot_id, q.quote, q.position
		 FROM featured_quotes q
		 JOIN rounds r ON r.id = q.round_id
		 WHERE q.round_id = ? AND r.club_id = ?
		 ORDER BY q.category, q.position`, roundID, clubID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.FeaturedQuote
	for rows.Next() {
		var fq domain.FeaturedQuote
		var bid sql.NullInt64
		if err := rows.Scan(&fq.ID, &fq.RoundID, &fq.Category, &fq.SubmissionID, &bid, &fq.Quote, &fq.Position); err != nil {
			return nil, err
		}
		if bid.Valid {
			id := bid.Int64
			fq.BallotID = &id
		}
		out = append(out, fq)
	}
	return out, rows.Err()
}
