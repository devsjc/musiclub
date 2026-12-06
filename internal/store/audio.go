package store

import (
	"context"
	"database/sql"
	"errors"

	"musiclub/internal/db"
)

// Audio holds downloaded songs. 0004_audio.sql decides which are wanted, when
// they are deleted and when they can be played.
type Audio struct{ db *sql.DB }

func NewAudio(db *sql.DB) *Audio { return &Audio{db: db} }

// WantedAudio is a song to download.
type WantedAudio struct {
	SubmissionID int64
	URL          string
}

// Wanted returns the songs still to be downloaded.
func (s *Audio) Wanted(ctx context.Context) ([]WantedAudio, error) {
	return db.Query(ctx, s.db, func(r *sql.Rows, w *WantedAudio) error {
		return r.Scan(&w.SubmissionID, &w.URL)
	},
		`SELECT submission_id, url FROM audio_wanted
		  WHERE submission_id NOT IN (SELECT submission_id FROM audio) ORDER BY submission_id`)
}

// Save stores a downloaded song. It does nothing if the song stopped being
// wanted, or was replaced by another, during the download.
func (s *Audio) Save(ctx context.Context, w WantedAudio, data []byte) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO audio (submission_id, data)
		 SELECT submission_id, ? FROM audio_wanted WHERE submission_id = ? AND url = ?`,
		data, w.SubmissionID, w.URL)
	return err
}

// Playable returns the IDs of the songs that can be played in the round now.
func (s *Audio) Playable(ctx context.Context, roundID int64) (map[int64]bool, error) {
	ids, err := db.Query(ctx, s.db, func(r *sql.Rows, id *int64) error {
		return r.Scan(id)
	}, `SELECT submission_id FROM playable WHERE round_id = ?`, roundID)
	out := map[int64]bool{}
	for _, id := range ids {
		out[id] = true
	}
	return out, err
}

// Get returns a song's audio, or ErrNotFound if it can't be played in the round now.
func (s *Audio) Get(ctx context.Context, roundID, submissionID int64) ([]byte, error) {
	var data []byte
	err := s.db.QueryRowContext(ctx,
		`SELECT data FROM playable WHERE round_id = ? AND submission_id = ?`, roundID, submissionID).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return data, err
}
