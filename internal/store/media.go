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

// ReadySubmissions returns which of the round's songs can be played now.
func (s *Media) ReadySubmissions(ctx context.Context, clubID, roundID int64) (map[int64]bool, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT submission_id FROM playable WHERE club_id = ? AND round_id = ?`, clubID, roundID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// MediaState is how one song's download is going.
type MediaState struct {
	Status   string // pending, ready, failed or skipped
	Attempts int    // failures so far
	Error    string // the last one; may quote the song's link, so never show it beside a submitter
}

// roundMedia selects from the round_media view for one club's round.
const roundMedia = ` FROM round_media m JOIN rounds r ON r.id = m.round_id WHERE r.club_id = ? AND r.id = ?`

// States returns the download state of each of the round's songs that has one,
// by submission id.
func (s *Media) States(ctx context.Context, clubID, roundID int64) (map[int64]MediaState, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT m.submission_id, m.status, m.attempts, COALESCE(m.error, '')`+roundMedia, clubID, roundID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]MediaState{}
	for rows.Next() {
		var id int64
		var st MediaState
		if err := rows.Scan(&id, &st.Status, &st.Attempts, &st.Error); err != nil {
			return nil, err
		}
		out[id] = st
	}
	return out, rows.Err()
}

// MediaCounts is how many of a round's downloads are in each state.
type MediaCounts struct{ Pending, Ready, Failed, Skipped int }

// Counts counts the round's downloads. Unlike States it says nothing about which
// song is which, so it is safe to show beside the players' names.
func (s *Media) Counts(ctx context.Context, clubID, roundID int64) (MediaCounts, error) {
	var c MediaCounts
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FILTER (WHERE m.status = 'pending'), COUNT(*) FILTER (WHERE m.status = 'ready'),
		        COUNT(*) FILTER (WHERE m.status = 'failed'),  COUNT(*) FILTER (WHERE m.status = 'skipped')`+roundMedia,
		clubID, roundID).Scan(&c.Pending, &c.Ready, &c.Failed, &c.Skipped)
	return c, err
}

// requeue puts downloads back in the queue, due now. It ends mid-condition: the
// callers say which of the round's songs.
const requeue = `UPDATE submission_media
	   SET status = 'pending', attempts = 0, next_attempt_at = NULL, error = NULL, updated_at = datetime('now')
	 WHERE submission_id IN (SELECT m.submission_id` + roundMedia + `)`

// Retry queues one song's download again, whatever state it is in: including a
// ready one whose file has gone missing.
func (s *Media) Retry(ctx context.Context, clubID, roundID, submissionID int64) error {
	res, err := s.db.ExecContext(ctx, requeue+` AND submission_id = ?`, clubID, roundID, submissionID)
	if err != nil {
		return err
	}
	return notFoundIfUnchanged(res)
}

// RetryFailed queues the round's failed and skipped downloads again.
func (s *Media) RetryFailed(ctx context.Context, clubID, roundID int64) error {
	_, err := s.db.ExecContext(ctx, requeue+` AND status IN ('failed', 'skipped')`, clubID, roundID)
	return err
}

// truncate shortens s to at most max characters.
func truncate(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}
