package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"musiclub/internal/domain"
)

type Ballots struct{ db *sql.DB }

func NewBallots(db *sql.DB) *Ballots { return &Ballots{db: db} }

// Create saves a voter's ballot and guesses. The database enforces the voting
// rules, but not that there is a guess for every song: the caller ensures that.
func (s *Ballots) Create(ctx context.Context, clubID int64, b domain.Ballot, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	notInRound := fmt.Errorf("%w: that song or player isn't part of this round", ErrInvalidBallot)
	res, err := tx.ExecContext(ctx, `
		INSERT INTO ballots (club_id, round_id, voter_id, favorite_submission_id, favorite_comment, best_fit_submission_id, best_fit_comment, submitted_at)
		VALUES (?, ?, ?, ?, NULLIF(?, ''), ?, NULLIF(?, ''), ?)
	`, clubID, b.RoundID, b.VoterID, b.FavoriteSubmissionID, b.FavoriteComment, b.BestFitSubmissionID, b.BestFitComment, now.UTC().Format(sqliteTime))
	if err != nil {
		return ruleError(err, notInRound)
	}
	ballotID, err := res.LastInsertId()
	if err != nil {
		return err
	}

	for _, g := range b.Guesses {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO guesses (ballot_id, round_id, submission_id, guessed_player_id)
			VALUES (?, ?, ?, ?)
		`, ballotID, b.RoundID, g.SubmissionID, g.GuessedPlayerID)
		if err != nil {
			return ruleError(err, notInRound)
		}
	}

	return tx.Commit()
}

func (s *Ballots) ByVoter(ctx context.Context, clubID, roundID, voterID int64) (domain.Ballot, error) {
	var b domain.Ballot
	var at string
	err := s.db.QueryRowContext(ctx, `
		SELECT b.id, b.round_id, b.voter_id, b.favorite_submission_id, coalesce(b.favorite_comment, ''), b.best_fit_submission_id, coalesce(b.best_fit_comment, ''), b.submitted_at
		FROM ballots b
		WHERE b.club_id = ? AND b.round_id = ? AND b.voter_id = ?
	`, clubID, roundID, voterID).Scan(&b.ID, &b.RoundID, &b.VoterID, &b.FavoriteSubmissionID, &b.FavoriteComment, &b.BestFitSubmissionID, &b.BestFitComment, &at)
	if err == sql.ErrNoRows {
		return domain.Ballot{}, ErrNotFound
	}
	if err != nil {
		return domain.Ballot{}, err
	}
	if b.SubmittedAt, err = parseTime(at); err != nil {
		return domain.Ballot{}, err
	}

	rows, err := s.db.QueryContext(ctx, `SELECT submission_id, guessed_player_id FROM guesses WHERE ballot_id = ?`, b.ID)
	if err != nil {
		return domain.Ballot{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var g domain.Guess
		if err := rows.Scan(&g.SubmissionID, &g.GuessedPlayerID); err != nil {
			return domain.Ballot{}, err
		}
		b.Guesses = append(b.Guesses, g)
	}
	return b, rows.Err()
}
