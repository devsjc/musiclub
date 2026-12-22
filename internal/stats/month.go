package stats

import (
	"cmp"
	"context"
	"database/sql"
	"slices"

	"musiclub/internal/db"
)

// RoundSummary is a closed round, and the season up to it.
type RoundSummary struct {
	Songs   []Song // most votes first
	Winners []Winner
	Guesses map[int64]map[int64]Guess // submission ID -> guesser ID
	History History
}

// Song is a song, who submitted it, and how it was voted and guessed.
type Song struct {
	ID, PlayerID                int64
	Submitter                   string
	IsBonus                     bool
	Artist, Title, URL, Note    string
	Answer                      string // to the round's question
	FavoriteVotes, BestFitVotes int
	Guesses                     // of who submitted it
	Reviews                     []Review
}

// Votes counts both categories.
func (s Song) Votes() int { return s.FavoriteVotes + s.BestFitVotes }

// Review is a vote for a song, and what the voter said, if anything.
type Review struct{ Category, Voter, Comment string }

// Winner is a song that won a category: favorite, best_fit or overall.
type Winner struct {
	Category                 string
	Submitter, Artist, Title string
	Votes                    int
	Quotes                   []Quote
}

// Quote is a featured quote. The voter is empty if it isn't from a ballot.
type Quote struct{ Text, Voter string }

// Guess is who a player thought submitted a song.
type Guess struct {
	Name    string
	Correct bool
}

// ByRound orders the players by their points in the round.
func (s RoundSummary) ByRound() []PlayerHistory {
	out := slices.Clone(s.History.Players)
	slices.SortStableFunc(out, func(a, b PlayerHistory) int { return cmp.Compare(b.Last().Points, a.Last().Points) })
	return out
}

// MonthSummary is a round's results. A preview reads every phase, so an admin can
// see a round in review; callers must show players only a closed round.
func (s *Store) MonthSummary(ctx context.Context, roundID int64, preview bool) (RoundSummary, error) {
	guessView := "guess_results"
	if preview {
		guessView = "all_guess_results"
	}
	var sum RoundSummary
	var clubID, seasonID int64
	var month string
	err := s.db.QueryRowContext(ctx, `SELECT club_id, season_id, month FROM rounds WHERE id = ?`, roundID).Scan(&clubID, &seasonID, &month)
	if err != nil {
		return sum, err
	}
	if sum.History, err = s.history(ctx, clubID, seasonID, month, preview); err != nil {
		return sum, err
	}
	if sum.Songs, err = s.songs(ctx, roundID, guessView); err != nil {
		return sum, err
	}
	if sum.Winners, err = s.winners(ctx, roundID); err != nil {
		return sum, err
	}
	sum.Guesses, err = s.guesses(ctx, roundID, guessView)
	return sum, err
}

func (s *Store) songs(ctx context.Context, roundID int64, guessView string) ([]Song, error) {
	songs, err := db.Query(ctx, s.db, func(r *sql.Rows, v *Song) error {
		return r.Scan(&v.ID, &v.PlayerID, &v.Submitter, &v.IsBonus, &v.Artist, &v.Title, &v.URL, &v.Note, &v.Answer,
			&v.FavoriteVotes, &v.BestFitVotes, &v.Correct, &v.Total)
	}, `SELECT s.id, p.id, p.name, s.is_bonus, s.artist, s.title, s.url, COALESCE(s.note, ''), COALESCE(s.answer, ''), t.favorite, t.best_fit,
		       (SELECT COALESCE(SUM(correct), 0) FROM `+guessView+` g WHERE g.submission_id = s.id),
		       (SELECT COUNT(*)                  FROM `+guessView+` g WHERE g.submission_id = s.id)
		  FROM submissions s
		  JOIN players p ON p.id = s.player_id
		  JOIN tallies t ON t.submission_id = s.id
		 WHERE s.round_id = ?
		 ORDER BY t.votes DESC, s.position, s.id`, roundID)
	if err != nil {
		return nil, err
	}
	type row struct {
		id int64
		Review
	}
	reviews, err := db.Query(ctx, s.db, func(r *sql.Rows, v *row) error {
		return r.Scan(&v.id, &v.Category, &v.Voter, &v.Comment)
	}, `SELECT v.submission_id, v.category, p.name, COALESCE(v.comment, '')
		  FROM votes v
		  JOIN ballots b ON b.id = v.ballot_id
		  JOIN players p ON p.id = b.voter_id
		 WHERE v.round_id = ?
		 ORDER BY v.category DESC, p.name`, roundID)
	for _, r := range reviews {
		i := slices.IndexFunc(songs, func(v Song) bool { return v.ID == r.id })
		songs[i].Reviews = append(songs[i].Reviews, r.Review)
	}
	return songs, err
}

// winners returns the winners of each category, best song first, with their quotes.
func (s *Store) winners(ctx context.Context, roundID int64) ([]Winner, error) {
	type key struct {
		category string
		id       int64
	}
	type quote struct {
		key
		Quote
	}
	quotes, err := db.Query(ctx, s.db, func(r *sql.Rows, q *quote) error {
		return r.Scan(&q.category, &q.id, &q.Text, &q.Voter)
	}, `SELECT q.category, q.submission_id, q.quote, COALESCE(p.name, '')
		  FROM featured_quotes q
		  LEFT JOIN ballots b ON b.id = q.ballot_id
		  LEFT JOIN players p ON p.id = b.voter_id
		 WHERE q.round_id = ?
		 ORDER BY q.position, q.id`, roundID)
	if err != nil {
		return nil, err
	}
	about := map[key][]Quote{}
	for _, q := range quotes {
		about[q.key] = append(about[q.key], q.Quote)
	}
	return db.Query(ctx, s.db, func(r *sql.Rows, w *Winner) error {
		var id int64
		err := r.Scan(&w.Category, &id, &w.Votes, &w.Submitter, &w.Artist, &w.Title)
		w.Quotes = about[key{w.Category, id}]
		return err
	}, `SELECT w.category, s.id, w.votes, p.name, s.artist, s.title
		  FROM winners w
		  JOIN submissions s ON s.id = w.submission_id
		  JOIN players p     ON p.id = s.player_id
		 WHERE w.round_id = ?
		 ORDER BY CASE w.category WHEN 'favorite' THEN 1 WHEN 'best_fit' THEN 2 ELSE 3 END, s.position, s.id`, roundID)
}

func (s *Store) guesses(ctx context.Context, roundID int64, guessView string) (map[int64]map[int64]Guess, error) {
	type row struct {
		submission, guesser int64
		Guess
	}
	rows, err := db.Query(ctx, s.db, func(r *sql.Rows, v *row) error {
		return r.Scan(&v.submission, &v.guesser, &v.Name, &v.Correct)
	}, `SELECT g.submission_id, g.guesser_id, p.name, g.correct
		  FROM `+guessView+` g JOIN players p ON p.id = g.guessed_player_id
		 WHERE g.round_id = ?`, roundID)
	out := map[int64]map[int64]Guess{}
	for _, r := range rows {
		if out[r.submission] == nil {
			out[r.submission] = map[int64]Guess{}
		}
		out[r.submission][r.guesser] = r.Guess
	}
	return out, err
}
