package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"musiclub/internal/domain"
)

type Ballots struct{ db *sql.DB }

func NewBallots(db *sql.DB) *Ballots { return &Ballots{db: db} }

// Create saves a voter's ballot and guesses. The database enforces the voting rules.
func (s *Ballots) Create(ctx context.Context, clubID int64, b domain.Ballot, now time.Time) error {
	guesses := []byte("{}")
	if len(b.Guesses) > 0 {
		var err error
		if guesses, err = json.Marshal(b.Guesses); err != nil {
			return err
		}
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO cast_ballots (club_id, round_id, voter_id, favorite_submission_id, favorite_comment,
		                          best_fit_submission_id, best_fit_comment, submitted_at, guesses)
		VALUES (?, ?, ?, ?, NULLIF(?, ''), ?, NULLIF(?, ''), ?, ?)`,
		clubID, b.RoundID, b.VoterID, b.FavoriteSubmissionID, b.FavoriteComment,
		b.BestFitSubmissionID, b.BestFitComment, now.UTC().Format(sqliteTime), string(guesses))
	return ruleError(err, fmt.Errorf("%w: that song or player isn't part of this round", ErrInvalidBallot))
}
