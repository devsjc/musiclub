package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"musiclub/internal/domain"
)

const submissionCols = `id, round_id, player_id, (SELECT name FROM players WHERE id = player_id), title, artist, url, url_service, link_source,
	COALESCE(external_id, ''), COALESCE(note, ''), song_key, submitted_at, position`

type Submissions struct{ db *sql.DB }

func NewSubmissions(db *sql.DB) *Submissions { return &Submissions{db: db} }

// Song is what a player gives when submitting. SongKey is computed by the caller.
type Song struct {
	Title, Artist string
	URL           string
	URLService    string
	LinkSource    string
	ExternalID    string
	Note          string
	SongKey       string
}

// Create saves the player's song for the round. The database refuses it unless
// the round is open for submissions and the player is active, in the same club,
// and hasn't already submitted.
func (s *Submissions) Create(ctx context.Context, clubID, roundID, playerID int64, song Song, now time.Time) (domain.Submission, error) {
	sub, err := scanSubmission(s.db.QueryRowContext(ctx,
		`INSERT INTO submissions (club_id, round_id, player_id, title, artist, url, url_service, link_source, external_id, note, song_key, submitted_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, NULLIF(?, ''), NULLIF(?, ''), ?, ?)
		 RETURNING `+submissionCols,
		clubID, roundID, playerID, song.Title, song.Artist, song.URL, song.URLService, song.LinkSource, song.ExternalID, song.Note, song.SongKey,
		now.UTC().Format(sqliteTime)))
	return sub, ruleError(err, ErrNotFound)
}

// List returns all submissions for the round, ordered by position (or id).
func (s *Submissions) List(ctx context.Context, clubID, roundID int64) ([]domain.Submission, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+submissionCols+` FROM submissions
		  WHERE round_id = ? AND club_id = ?
		  ORDER BY COALESCE(position, id), id`,
		roundID, clubID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.Submission
	for rows.Next() {
		sub, err := scanSubmission(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sub)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return out, nil
}

// Delete removes a submission, unless voting is over or it is on a ballot. Only an admin can invoke the corresponding route.
func (s *Submissions) Delete(ctx context.Context, clubID, roundID, submissionID int64) error {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM submissions
		 WHERE id = ? AND round_id = ? AND club_id = ?`,
		submissionID, roundID, clubID)
	if err != nil {
		return ruleError(err, ErrSubmissionInUse)
	}
	return notFoundIfUnchanged(res)
}

// ByPlayer returns the player's song for the round, or ErrNotFound. The round
// must belong to the club.
func (s *Submissions) ByPlayer(ctx context.Context, clubID, roundID, playerID int64) (domain.Submission, error) {
	sub, err := scanSubmission(s.db.QueryRowContext(ctx,
		`SELECT `+submissionCols+` FROM submissions
		  WHERE round_id = ? AND player_id = ? AND club_id = ?`,
		roundID, playerID, clubID))
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Submission{}, ErrNotFound
	}
	return sub, err
}

// Submitters returns the players who have submitted a song to the round, by
// name. It says who, never what: that stays hidden until the round is closed.
func (s *Submissions) Submitters(ctx context.Context, clubID, roundID int64) ([]domain.Player, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+playerCols+` FROM players
		  WHERE id IN (SELECT player_id FROM submissions WHERE club_id = ? AND round_id = ?)
		  ORDER BY name`, clubID, roundID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.Player
	for rows.Next() {
		p, err := scanPlayer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Submissions) SetSongKey(ctx context.Context, clubID, roundID, submissionID int64, key string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE submissions SET song_key = ?
		 WHERE id = ? AND round_id = ? AND club_id = ?`,
		key, submissionID, roundID, clubID)
	if err != nil {
		return ruleError(err, nil)
	}
	return notFoundIfUnchanged(res)
}

func scanSubmission(row interface{ Scan(...any) error }) (domain.Submission, error) {
	var sub domain.Submission
	var at string
	var pos sql.NullInt64
	if err := row.Scan(&sub.ID, &sub.RoundID, &sub.PlayerID, &sub.Submitter, &sub.Title, &sub.Artist, &sub.URL, &sub.URLService,
		&sub.LinkSource, &sub.ExternalID, &sub.Note, &sub.SongKey, &at, &pos); err != nil {
		return domain.Submission{}, err
	}
	var err error
	if sub.SubmittedAt, err = parseTime(at); err != nil {
		return domain.Submission{}, err
	}
	if pos.Valid {
		p := int(pos.Int64)
		sub.Position = &p
	}
	return sub, nil
}
