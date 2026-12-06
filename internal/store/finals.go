package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Finals holds the vote in a season's "best of the best" round.
type Finals struct{ db *sql.DB }

func NewFinals(db *sql.DB) *Finals { return &Finals{db: db} }

// Finalist is a song that won favourite in one of the season's rounds. Its
// submitter is already public, but Votes and Winner aren't until the final closes.
type Finalist struct {
	SubmissionID  int64
	PlayerID      int64
	SubmitterName string
	Month         string // of the round it won
	Theme         string
	Artist, Title string
	URL           string
	Votes         int
	Winner        bool // a song of the season, or leading so far
}

// List returns the songs in the final, in the order they qualified.
func (s *Finals) List(ctx context.Context, clubID, roundID int64) ([]Finalist, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT s.id, p.id, p.name, r.month, r.theme, s.artist, s.title, s.url,
		        (SELECT COUNT(*) FROM final_votes v WHERE v.round_id = f.round_id AND v.submission_id = s.id),
		        EXISTS (SELECT 1 FROM winners w WHERE w.round_id = f.round_id AND w.submission_id = s.id AND w.category = 'season')
		   FROM finalists f
		   JOIN submissions s ON s.id = f.submission_id
		   JOIN rounds r      ON r.id = s.round_id
		   JOIN players p     ON p.id = s.player_id
		  WHERE s.club_id = ? AND f.round_id = ?
		  ORDER BY r.id, s.position`, clubID, roundID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Finalist
	for rows.Next() {
		var f Finalist
		if err := rows.Scan(&f.SubmissionID, &f.PlayerID, &f.SubmitterName, &f.Month, &f.Theme,
			&f.Artist, &f.Title, &f.URL, &f.Votes, &f.Winner); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// Vote casts a player's one vote for the song of the season.
func (s *Finals) Vote(ctx context.Context, clubID, roundID, voterID, submissionID int64, now time.Time) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO final_votes (club_id, round_id, voter_id, submission_id, submitted_at) VALUES (?, ?, ?, ?, ?)`,
		clubID, roundID, voterID, submissionID, now.UTC().Format(sqliteTime))
	return ruleError(err, fmt.Errorf("%w: that song or player isn't part of this round", ErrInvalidBallot))
}

// HasVoted says whether the player has voted in the final.
func (s *Finals) HasVoted(ctx context.Context, clubID, roundID, voterID int64) (bool, error) {
	var one int
	err := s.db.QueryRowContext(ctx,
		`SELECT 1 FROM final_votes WHERE club_id = ? AND round_id = ? AND voter_id = ?`, clubID, roundID, voterID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}
