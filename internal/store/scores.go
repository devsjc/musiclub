package store

import (
	"context"
	"database/sql"

	"musiclub/internal/domain"
)

// Scores reads the voting views. It covers rounds that aren't closed yet, so it
// is only for the admin's review page; players see internal/stats.
type Scores struct{ db *sql.DB }

func NewScores(db *sql.DB) *Scores { return &Scores{db: db} }

// Tally is a song's votes.
type Tally struct {
	Favorite, BestFit int
	Winner            bool // won either category
}

// Overall is the votes in both categories combined.
func (t Tally) Overall() int { return t.Favorite + t.BestFit }

// Tallies returns the votes for each of the round's songs, by submission ID.
func (s *Scores) Tallies(ctx context.Context, clubID, roundID int64) (map[int64]Tally, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT s.id,
		        COUNT(*) FILTER (WHERE v.category = 'favorite'),
		        COUNT(*) FILTER (WHERE v.category = 'best_fit'),
		        EXISTS (SELECT 1 FROM winners w WHERE w.round_id = s.round_id AND w.submission_id = s.id AND w.category <> 'overall')
		   FROM submissions s LEFT JOIN votes v ON v.submission_id = s.id
		  WHERE s.club_id = ? AND s.round_id = ?
		  GROUP BY s.id`, clubID, roundID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := map[int64]Tally{}
	for rows.Next() {
		var id int64
		var t Tally
		if err := rows.Scan(&id, &t.Favorite, &t.BestFit, &t.Winner); err != nil {
			return nil, err
		}
		out[id] = t
	}
	return out, rows.Err()
}

// WinningComment is a voter's comment on a song in a category it won.
type WinningComment struct {
	BallotID     int64
	SubmissionID int64
	Category     domain.QuoteCategory
	SongTitle    string
	Comment      string
}

// WinningComments returns the comments that could become featured quotes.
func (s *Scores) WinningComments(ctx context.Context, clubID, roundID int64) ([]WinningComment, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT v.ballot_id, v.submission_id, v.category, s.artist || ' — ' || s.title, v.comment
		   FROM votes v
		   JOIN winners w USING (round_id, category, submission_id)
		   JOIN submissions s ON s.id = v.submission_id
		  WHERE s.club_id = ? AND s.round_id = ? AND trim(v.comment) <> ''
		  ORDER BY v.ballot_id, v.category DESC`, clubID, roundID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []WinningComment
	for rows.Next() {
		var c WinningComment
		if err := rows.Scan(&c.BallotID, &c.SubmissionID, &c.Category, &c.SongTitle, &c.Comment); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
