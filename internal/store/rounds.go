package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"musiclub/internal/db"
	"musiclub/internal/domain"
)

var (
	ErrNoPlayers = errors.New("the club has no active players to pick a theme")
	ErrNotPicker = errors.New("only the picker or an admin can set the theme")
)

const roundCols = `id, club_id, month, season, is_final, COALESCE(picker_id, 0), COALESCE(picker_name, ''),
	COALESCE(theme, ''), phase, due_at, closed_at, COALESCE(question, '')`

// ChoosePicker is given the IDs of the eligible players (never empty) and
// returns the one to use. Keeping the random choice outside the store lets the
// rounds service own it and tests make it deterministic.
type ChoosePicker func(candidateIDs []int64) int64

type Rounds struct{ db *sql.DB }

func NewRounds(db *sql.DB) *Rounds { return &Rounds{db: db} }

// finalTheme is what a season's last round is called.
const finalTheme = "Best of the best"

// Create starts the club's next round. While anyone has yet to pick a theme this
// season it is a theme_pending round, with one of them chosen as its picker
// (DESIGN.md §5.4). After that it is the season's final, open for voting.
func (s *Rounds) Create(ctx context.Context, clubID int64, month string, now time.Time, choose ChoosePicker) (domain.Round, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Round{}, err
	}
	defer tx.Rollback()

	ids, err := stillToPick(ctx, tx, clubID)
	if err != nil {
		return domain.Round{}, err
	}
	const season = `(SELECT id FROM seasons WHERE club_id = ?1 AND closed_at IS NULL)`
	var id int64
	if len(ids) > 0 {
		err = tx.QueryRowContext(ctx,
			`INSERT INTO rounds (club_id, month, season_id, picker_id) VALUES (?1, ?2, `+season+`, ?3) RETURNING id`,
			clubID, month, choose(ids)).Scan(&id)
	} else {
		err = tx.QueryRowContext(ctx,
			`INSERT INTO rounds (club_id, month, season_id, is_final, theme, phase, voting_due_at)
			 SELECT id, ?2, `+season+`, 1, ?3, 'voting', datetime(?4, '+' || voting_days || ' days') FROM clubs WHERE id = ?1
			 RETURNING id`,
			clubID, month, finalTheme, now.UTC().Format(sqliteTime)).Scan(&id)
	}
	switch err = ruleError(err, ErrNotFound); {
	case errors.Is(err, ErrSeasonIncomplete):
		return domain.Round{}, ErrNoPlayers // nobody to pick, yet nobody has picked
	case err != nil:
		return domain.Round{}, err
	}
	r, err := getRound(ctx, tx, `club_id = ? AND id = ?`, clubID, id)
	if err != nil {
		return domain.Round{}, err
	}
	return r, tx.Commit()
}

// SetTheme stores the theme and opens the submission window: the round moves
// to submitting with a deadline of now plus the club's submission_days. Only
// the round's picker or an admin may do this, and only while it is theme_pending.
func (s *Rounds) SetTheme(ctx context.Context, clubID, roundID, playerID int64, theme, question string, now time.Time) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE rounds
		    SET theme = ?, question = NULLIF(?, ''), phase = 'submitting',
		        submissions_due_at = datetime(?, '+' || (SELECT submission_days FROM clubs WHERE id = rounds.club_id) || ' days')
		  WHERE club_id = ? AND id = ? AND phase = 'theme_pending'
		    AND EXISTS (SELECT 1 FROM players p WHERE p.id = ? AND p.club_id = rounds.club_id AND p.active
		                   AND (p.is_admin OR p.id = picker_id))`,
		theme, question, now.UTC().Format(sqliteTime), clubID, roundID, playerID)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n > 0 {
		return err
	}

	// Nothing updated: work out why.
	r, err := s.Get(ctx, clubID, roundID)
	if err != nil {
		return err
	}
	if r.Phase != domain.PhaseThemePending {
		return ErrWrongPhase
	}
	return ErrNotPicker
}

// wrongPhaseIfUnchanged explains a conditional update that matched no row: the
// round either isn't the club's or isn't in the phase the update is for.
func (s *Rounds) wrongPhaseIfUnchanged(ctx context.Context, res sql.Result, clubID, roundID int64) error {
	if n, err := res.RowsAffected(); err != nil || n > 0 {
		return err
	}
	if _, err := s.Get(ctx, clubID, roundID); err != nil {
		return err
	}
	return ErrWrongPhase
}

// Get returns the round if it belongs to the club, otherwise ErrNotFound.
func (s *Rounds) Get(ctx context.Context, clubID, id int64) (domain.Round, error) {
	return getRound(ctx, s.db, `club_id = ? AND id = ?`, clubID, id)
}

// ByMonth returns the club's round for a "YYYY-MM" month, or ErrNotFound.
func (s *Rounds) ByMonth(ctx context.Context, clubID int64, month string) (domain.Round, error) {
	return getRound(ctx, s.db, `club_id = ? AND month = ?`, clubID, month)
}

// Current returns the club's round that isn't closed yet, or ErrNotFound.
func (s *Rounds) Current(ctx context.Context, clubID int64) (domain.Round, error) {
	return getRound(ctx, s.db, `club_id = ? AND phase <> 'closed'`, clubID)
}

// stillToPick returns the IDs of the club's active players who haven't picked a
// theme this season.
func stillToPick(ctx context.Context, q db.Queryer, clubID int64) ([]int64, error) {
	return db.Query(ctx, q, func(r *sql.Rows, id *int64) error {
		return r.Scan(id)
	},
		`SELECT player_id FROM still_to_pick WHERE club_id = ? ORDER BY player_id`, clubID)
}

// SeasonProgress is the club's open season.
type SeasonProgress struct {
	Number  int
	ToPick  []string // names of the players yet to pick a theme; when empty, the final is next
	Started bool     // it has had a round
}

// Season returns the club's open season.
func (s *Rounds) Season(ctx context.Context, clubID int64) (SeasonProgress, error) {
	var p SeasonProgress
	if err := s.db.QueryRowContext(ctx,
		`SELECT number, EXISTS (SELECT 1 FROM rounds WHERE season_id = seasons.id)
		   FROM seasons WHERE club_id = ? AND closed_at IS NULL`, clubID).Scan(&p.Number, &p.Started); err != nil {
		return p, err
	}
	var err error
	p.ToPick, err = db.Query(ctx, s.db, func(r *sql.Rows, name *string) error {
		return r.Scan(name)
	}, `SELECT name FROM still_to_pick WHERE club_id = ? ORDER BY name`, clubID)
	return p, err
}

func getRound(ctx context.Context, q db.Queryer, where string, args ...any) (domain.Round, error) {
	return queryOne(ctx, q, func(rows *sql.Rows, r *domain.Round) error {
		var due, closed sql.NullString
		err := rows.Scan(&r.ID, &r.ClubID, &r.Month, &r.Season, &r.IsFinal, &r.PickerID, &r.PickerName, &r.Theme, &r.Phase, &due, &closed, &r.Question)
		if err != nil {
			return err
		}
		if r.DueAt, err = parseNullTime(due); err != nil {
			return err
		}
		r.ClosedAt, err = parseNullTime(closed)
		return err
	}, `SELECT `+roundCols+` FROM round_details WHERE `+where, args...)
}
