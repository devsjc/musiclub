package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
	"unicode/utf8"
)

const maxMediaError = 1000 // characters; the column allows no more

// Media records the progress of audio downloads. The rules about them (queueing,
// retry times, retention, what may be played) are in 0004_media.sql.
type Media struct{ db *sql.DB }

func NewMedia(db *sql.DB) *Media { return &Media{db: db} }

// MediaJob is a song whose audio is waiting to be downloaded.
type MediaJob struct {
	SubmissionID int64
	FileName     string // where the finished download must be stored
	URL          string
}

// Next returns the oldest pending download that is due.
func (s *Media) Next(ctx context.Context, now time.Time) (MediaJob, bool, error) {
	var j MediaJob
	err := s.db.QueryRowContext(ctx,
		`SELECT m.submission_id, m.file_name, s.url
		   FROM submission_media m JOIN submissions s ON s.id = m.submission_id
		  WHERE m.status = 'pending' AND (m.next_attempt_at IS NULL OR m.next_attempt_at <= ?)
		  ORDER BY m.submission_id LIMIT 1`,
		now.UTC().Format(sqliteTime)).Scan(&j.SubmissionID, &j.FileName, &j.URL)
	if errors.Is(err, sql.ErrNoRows) {
		return MediaJob{}, false, nil
	}
	return j, err == nil, err
}

// Complete marks the job's download as stored.
//
// Like Skip and Fail, it changes nothing if the row was deleted, or deleted and
// recreated under another file name, while the job ran. There is nothing to do
// then: the database has already listed the file for removal.
func (s *Media) Complete(ctx context.Context, j MediaJob, now time.Time) error {
	return s.finish(ctx, j, now, `status = 'ready', error = NULL, next_attempt_at = NULL`)
}

// Skip marks the job as one that will never be downloaded (unsupported link).
func (s *Media) Skip(ctx context.Context, j MediaJob, reason string, now time.Time) error {
	return s.finish(ctx, j, now, `status = 'skipped', error = ?, next_attempt_at = NULL`, truncate(reason, maxMediaError))
}

// Fail records a failed attempt. Unless the failure is permanent, the database
// schedules a retry.
func (s *Media) Fail(ctx context.Context, j MediaJob, msg string, permanent bool, now time.Time) error {
	set := `attempts = attempts + 1, error = ?`
	if permanent {
		set += `, status = 'failed', next_attempt_at = NULL`
	}
	return s.finish(ctx, j, now, set, truncate(msg, maxMediaError))
}

// finish applies set to the job's row while it is still the same pending row.
func (s *Media) finish(ctx context.Context, j MediaJob, now time.Time, set string, args ...any) error {
	args = append(args, now.UTC().Format(sqliteTime), j.SubmissionID, j.FileName)
	_, err := s.db.ExecContext(ctx,
		`UPDATE submission_media SET `+set+`, updated_at = ?
		  WHERE submission_id = ? AND file_name = ? AND status = 'pending'`, args...)
	return err
}

// DrainTrash unlinks every file listed in media_trash through remove, then
// forgets the name. A name whose removal fails stays for the next call. It holds
// no transaction while remove runs.
func (s *Media) DrainTrash(ctx context.Context, remove func(name string) error) error {
	rows, err := s.db.QueryContext(ctx, `SELECT file_name FROM media_trash`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return err
		}
		names = append(names, n)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close() // there is only one connection, and it is needed below

	for _, n := range names {
		if err := remove(n); err != nil {
			return err
		}
		if _, err := s.db.ExecContext(ctx, `DELETE FROM media_trash WHERE file_name = ?`, n); err != nil {
			return err
		}
	}
	return nil
}

// PlayableFile returns the file holding a song's audio, if the round may play it
// now (the playable view), or ErrNotFound.
func (s *Media) PlayableFile(ctx context.Context, clubID, roundID, submissionID int64) (string, error) {
	var name string
	err := s.db.QueryRowContext(ctx,
		`SELECT file_name FROM playable WHERE club_id = ? AND round_id = ? AND submission_id = ?`,
		clubID, roundID, submissionID).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return name, err
}

// truncate shortens s to at most max characters.
func truncate(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}
