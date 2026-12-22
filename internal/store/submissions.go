package store

import (
	"context"
	"database/sql"
	"time"

	"musiclub/internal/db"
	"musiclub/internal/domain"
)

const submissionCols = `id, round_id, player_id, (SELECT name FROM players WHERE id = player_id), is_bonus, title, artist, url, url_service, link_source,
	COALESCE(external_id, ''), COALESCE(note, ''), COALESCE(answer, ''), song_key, submitted_at, position`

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
	Answer        string
	SongKey       string
	IsBonus       bool // the player's bonus track
}

// Create saves the player's song for the round. The database refuses it unless
// the round is open for submissions and the player is active, in the same club,
// and hasn't already submitted (or, for a bonus track, played one this season).
func (s *Submissions) Create(ctx context.Context, clubID, roundID, playerID int64, song Song, now time.Time) (domain.Submission, error) {
	sub, err := queryOne(ctx, s.db, scanSubmission,
		`INSERT INTO submissions (club_id, round_id, player_id, bonus_season_id, title, artist, url, url_service, link_source, external_id, note, answer, song_key, submitted_at)
		 VALUES (?1, ?2, ?3, iif(?4, (SELECT season_id FROM rounds WHERE id = ?2), NULL), ?, ?, ?, ?, ?, NULLIF(?, ''), NULLIF(?, ''), NULLIF(?, ''), ?, ?)
		 RETURNING `+submissionCols,
		clubID, roundID, playerID, song.IsBonus, song.Title, song.Artist, song.URL, song.URLService, song.LinkSource, song.ExternalID, song.Note, song.Answer, song.SongKey,
		now.UTC().Format(sqliteTime))
	return sub, ruleError(err, ErrNotFound)
}

// List returns all submissions for the round, ordered by position (or id).
func (s *Submissions) List(ctx context.Context, clubID, roundID int64) ([]domain.Submission, error) {
	return db.Query(ctx, s.db, scanSubmission,
		`SELECT `+submissionCols+` FROM submissions
		  WHERE round_id = ? AND club_id = ?
		  ORDER BY COALESCE(position, id), id`,
		roundID, clubID)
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

// ByPlayer returns the player's main song for the round, or ErrNotFound. The round
// must belong to the club.
func (s *Submissions) ByPlayer(ctx context.Context, clubID, roundID, playerID int64) (domain.Submission, error) {
	return queryOne(ctx, s.db, scanSubmission,
		`SELECT `+submissionCols+` FROM submissions
		  WHERE round_id = ? AND player_id = ? AND club_id = ? AND NOT is_bonus`,
		roundID, playerID, clubID)
}

// Bonus returns the bonus track the player has used in the round's season, in any
// of its rounds, or ErrNotFound.
func (s *Submissions) Bonus(ctx context.Context, clubID, roundID, playerID int64) (domain.Submission, error) {
	return queryOne(ctx, s.db, scanSubmission,
		`SELECT `+submissionCols+` FROM submissions
		  WHERE player_id = ? AND club_id = ? AND bonus_season_id = (SELECT season_id FROM rounds WHERE id = ?)`,
		playerID, clubID, roundID)
}

// Submitters returns the players who have submitted a song to the round, by
// name. It says who, never what: that stays hidden until the round is closed.
func (s *Submissions) Submitters(ctx context.Context, clubID, roundID int64) ([]domain.Player, error) {
	return db.Query(ctx, s.db, scanPlayer,
		`SELECT `+playerCols+` FROM players
		  WHERE id IN (SELECT player_id FROM submissions WHERE club_id = ? AND round_id = ?)
		  ORDER BY name`, clubID, roundID)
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

func scanSubmission(r *sql.Rows, sub *domain.Submission) error {
	var at string
	err := r.Scan(&sub.ID, &sub.RoundID, &sub.PlayerID, &sub.Submitter, &sub.IsBonus, &sub.Title, &sub.Artist, &sub.URL, &sub.URLService,
		&sub.LinkSource, &sub.ExternalID, &sub.Note, &sub.Answer, &sub.SongKey, &at, &sub.Position)
	if err != nil {
		return err
	}
	sub.SubmittedAt, err = parseTime(at)
	return err
}
