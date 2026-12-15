package stats

import (
	"context"
	"database/sql"

	"musiclub/internal/db"
)

// always is a month after any other.
const always = "9999-12"

type Season struct {
	ID     int64
	Number int
	Closed bool
}

// Seasons returns the club's seasons, newest (the open one) first.
func (s *Store) Seasons(ctx context.Context, clubID int64) ([]Season, error) {
	return db.Query(ctx, s.db, func(r *sql.Rows, v *Season) error {
		return r.Scan(&v.ID, &v.Number, &v.Closed)
	}, `SELECT id, number, closed_at IS NOT NULL FROM seasons WHERE club_id = ? ORDER BY number DESC`, clubID)
}

// PastRound is a published round, to link to its results.
type PastRound struct {
	Month, Theme string
	Picker       string // empty for a final
	Winners      string // of best song, or of the season in a final
}

type ClubStats struct {
	Rounds  []PastRound // newest first
	History History
	Matrix  map[int64]map[int64]Guesses // guesser ID -> submitter ID
	Bonuses []BonusTrack
}

// BonusTrack is a player's bonus track and how it did. It has no title if they
// haven't played one.
type BonusTrack struct {
	Name          string
	Month, Theme  string
	Title, Artist string
	Votes         int
}

// ClubStats covers one of the club's seasons, or all of them if seasonID is 0.
func (s *Store) ClubStats(ctx context.Context, clubID, seasonID int64) (ClubStats, error) {
	var cs ClubStats
	var err error
	if cs.History, err = s.history(ctx, clubID, seasonID, always, false); err != nil {
		return cs, err
	}

	cs.Rounds, err = db.Query(ctx, s.db, func(r *sql.Rows, v *PastRound) error {
		return r.Scan(&v.Month, &v.Theme, &v.Picker, &v.Winners)
	}, `SELECT r.month, r.theme, COALESCE(p.name, ''),
		       COALESCE((SELECT group_concat(s.title || ' (' || q.name || ')', ', ' ORDER BY s.position, s.id)
		                   FROM winners w
		                   JOIN submissions s ON s.id = w.submission_id
		                   JOIN players q     ON q.id = s.player_id
		                  WHERE w.round_id = r.id AND w.category = iif(r.is_final, 'season', 'favorite')), '')
		  FROM rounds r LEFT JOIN players p ON p.id = r.picker_id
		 WHERE r.club_id = ?1 AND (?2 = 0 OR r.season_id = ?2) AND r.phase = 'closed'
		 ORDER BY r.month DESC`, clubID, seasonID)
	if err != nil {
		return cs, err
	}

	type cell struct {
		guesser, submitter int64
		Guesses
	}
	cells, err := db.Query(ctx, s.db, func(r *sql.Rows, c *cell) error {
		return r.Scan(&c.guesser, &c.submitter, &c.Correct, &c.Total)
	}, `SELECT guesser_id, submitter_id, SUM(correct), COUNT(*)
		  FROM guess_results WHERE club_id = ?1 AND (?2 = 0 OR season_id = ?2)
		 GROUP BY guesser_id, submitter_id`, clubID, seasonID)
	if err != nil {
		return cs, err
	}
	cs.Matrix = map[int64]map[int64]Guesses{}
	for _, c := range cells {
		if cs.Matrix[c.guesser] == nil {
			cs.Matrix[c.guesser] = map[int64]Guesses{}
		}
		cs.Matrix[c.guesser][c.submitter] = c.Guesses
	}

	// Only closed rounds count, or this would say who has a bonus track in the open one.
	cs.Bonuses, err = db.Query(ctx, s.db, func(r *sql.Rows, b *BonusTrack) error {
		return r.Scan(&b.Name, &b.Month, &b.Theme, &b.Title, &b.Artist, &b.Votes)
	}, `SELECT p.name, COALESCE(b.month, ''), COALESCE(b.theme, ''), COALESCE(b.title, ''), COALESCE(b.artist, ''), COALESCE(b.votes, 0)
		  FROM players p
		  LEFT JOIN (SELECT s.player_id, r.month, r.theme, s.title, s.artist, t.votes
		               FROM submissions s
		               JOIN rounds r  ON r.id = s.round_id AND r.phase = 'closed'
		               JOIN tallies t ON t.submission_id = s.id
		              WHERE s.is_bonus AND (?2 = 0 OR r.season_id = ?2)) b ON b.player_id = p.id
		 WHERE p.club_id = ?1 AND (p.active OR b.title IS NOT NULL)
		 ORDER BY b.votes DESC, p.name`, clubID, seasonID)
	return cs, err
}

type PlayerProfile struct {
	PlayerScore
	Songs []PlayerSong
}

type PlayerSong struct {
	Month, Title, Artist, URL string
	Bonus                     bool
}

// PlayerProfile covers all seasons.
func (s *Store) PlayerProfile(ctx context.Context, clubID, playerID int64) (PlayerProfile, error) {
	var p PlayerProfile
	err := s.db.QueryRowContext(ctx, `SELECT id, name FROM players WHERE club_id = ? AND id = ?`, clubID, playerID).Scan(&p.PlayerID, &p.Name)
	if err != nil {
		return p, err
	}
	totals, err := s.scores(ctx, "player_rounds", "club_id", "TRUE", clubID, 0, always)
	if err != nil {
		return p, err
	}
	for _, t := range totals {
		if t.PlayerID == playerID {
			p.PlayerScore = t
		}
	}
	p.Songs, err = db.Query(ctx, s.db, func(r *sql.Rows, v *PlayerSong) error {
		return r.Scan(&v.Month, &v.Title, &v.Artist, &v.URL, &v.Bonus)
	}, `SELECT r.month, s.title, s.artist, s.url, s.is_bonus
		  FROM submissions s JOIN rounds r ON r.id = s.round_id
		 WHERE s.player_id = ? AND r.phase = 'closed'
		 ORDER BY r.month DESC, s.is_bonus`, playerID)
	return p, err
}
