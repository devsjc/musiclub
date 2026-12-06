package stats

import (
	"context"
	"database/sql"

	"musiclub/internal/db"
	"musiclub/internal/domain"
)

// MonthSummary computes stats for a single closed round.
func (s *Store) MonthSummary(ctx context.Context, roundID int64) (RoundSummary, error) {
	summary := RoundSummary{RoundID: roundID}
	var err error
	if summary.PlayerPoints, err = s.roundPoints(ctx, roundID); err != nil {
		return summary, err
	}
	if summary.GuessStats, err = s.guessStats(ctx, "round_id", roundID); err != nil {
		return summary, err
	}
	if summary.FeaturedQuotes, err = s.roundQuotes(ctx, roundID); err != nil {
		return summary, err
	}
	if summary.Songs, err = s.roundSongs(ctx, roundID); err != nil {
		return summary, err
	}
	summary.Winners, err = s.roundWinners(ctx, roundID)
	return summary, err
}

func (s *Store) roundPoints(ctx context.Context, roundID int64) ([]PlayerPoints, error) {
	return db.Query(ctx, s.db, func(r *sql.Rows, p *PlayerPoints) error {
		return r.Scan(&p.PlayerID, &p.Name, &p.Total, &p.FavoriteVotes, &p.BestFitVotes, &p.FavoriteWins, &p.BestFitWins, &p.Trendsetter)
	}, `SELECT p.id, p.name, SUM(e.points) AS total,
		       COALESCE(SUM(e.points) FILTER (WHERE e.kind = 'favorite_vote'), 0),
		       COALESCE(SUM(e.points) FILTER (WHERE e.kind = 'best_fit_vote'), 0),
		       COALESCE(SUM(e.points) FILTER (WHERE e.kind = 'favorite_winner'), 0),
		       COALESCE(SUM(e.points) FILTER (WHERE e.kind = 'best_fit_winner'), 0),
		       COALESCE(SUM(e.points) FILTER (WHERE e.kind = 'trendsetter'), 0)
		  FROM score_events e JOIN players p ON p.id = e.player_id
		 WHERE e.round_id = ?
		 GROUP BY p.id
		 ORDER BY total DESC, p.name`, roundID)
}

func (s *Store) roundQuotes(ctx context.Context, roundID int64) ([]QuoteView, error) {
	return db.Query(ctx, s.db, func(r *sql.Rows, q *QuoteView) error {
		return r.Scan(&q.Quote.ID, &q.Quote.RoundID, &q.Quote.Category, &q.Quote.SubmissionID,
			&q.Quote.BallotID, &q.Quote.Quote, &q.Quote.Position, &q.SubmitterName, &q.VoterName)
	}, `SELECT q.id, q.round_id, q.category, q.submission_id, q.ballot_id, q.quote, q.position,
		       submitter.name, COALESCE(voter.name, '')
		  FROM featured_quotes q
		  JOIN submissions s ON s.id = q.submission_id
		  JOIN players submitter ON submitter.id = s.player_id
		  LEFT JOIN ballots b ON b.id = q.ballot_id
		  LEFT JOIN players voter ON voter.id = b.voter_id
		 WHERE q.round_id = ?
		 ORDER BY q.category, q.position, q.id`, roundID)
}

func (s *Store) roundSongs(ctx context.Context, roundID int64) ([]SongReveal, error) {
	return db.Query(ctx, s.db, func(r *sql.Rows, v *SongReveal) error {
		return r.Scan(&v.SubmitterName, &v.Submission.ID, &v.Submission.PlayerID, &v.Submission.Artist,
			&v.Submission.Title, &v.Submission.URL, &v.Submission.Note)
	}, `SELECT p.name, s.id, s.player_id, s.artist, s.title, s.url, COALESCE(s.note, '')
		  FROM submissions s JOIN players p ON p.id = s.player_id
		 WHERE s.round_id = ?
		 ORDER BY s.position, s.id`, roundID)
}

func (s *Store) roundWinners(ctx context.Context, roundID int64) (Winners, error) {
	type row struct {
		category string
		WinnerView
	}
	rows, err := db.Query(ctx, s.db, func(r *sql.Rows, v *row) error {
		return r.Scan(&v.category, &v.Votes, &v.SubmitterName, &v.Submission.ID, &v.Submission.PlayerID,
			&v.Submission.Artist, &v.Submission.Title)
	}, `SELECT w.category, w.votes, p.name, s.id, s.player_id, s.artist, s.title
		  FROM winners w
		  JOIN submissions s ON s.id = w.submission_id
		  JOIN players p ON p.id = s.player_id
		 WHERE w.round_id = ?
		 ORDER BY s.position, s.id`, roundID)

	var w Winners
	for _, r := range rows {
		switch r.category {
		case string(domain.QuoteCategoryFavorite):
			w.Favorite = append(w.Favorite, r.WinnerView)
		case string(domain.QuoteCategoryBestFit):
			w.BestFit = append(w.BestFit, r.WinnerView)
		default:
			w.Overall = append(w.Overall, r.WinnerView)
		}
	}
	return w, err
}
