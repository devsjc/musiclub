package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"musiclub/internal/domain"
)

var (
	ErrNoPlayers = errors.New("the club has no active players to pick a theme")
	ErrNotPicker = errors.New("only the picker or an admin can set the theme")
)

const roundCols = `id, club_id, month, (SELECT number FROM seasons WHERE id = season_id), is_final, COALESCE(picker_id, 0), COALESCE(theme, ''),
	phase, submissions_due_at, voting_due_at, created_at, closed_at`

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
	var row *sql.Row
	if len(ids) > 0 {
		row = tx.QueryRowContext(ctx,
			`INSERT INTO rounds (club_id, month, season_id, picker_id) VALUES (?1, ?2, `+season+`, ?3) RETURNING `+roundCols,
			clubID, month, choose(ids))
	} else {
		row = tx.QueryRowContext(ctx,
			`INSERT INTO rounds (club_id, month, season_id, is_final, theme, phase, voting_due_at)
			 SELECT id, ?2, `+season+`, 1, ?3, 'voting', datetime(?4, '+' || voting_days || ' days') FROM clubs WHERE id = ?1
			 RETURNING `+roundCols,
			clubID, month, finalTheme, now.UTC().Format(sqliteTime))
	}
	r, err := scanRound(row)
	switch err = ruleError(err, ErrNotFound); {
	case errors.Is(err, ErrSeasonIncomplete):
		return domain.Round{}, ErrNoPlayers // nobody to pick, yet nobody has picked
	case err != nil:
		return domain.Round{}, err
	}
	return r, tx.Commit()
}

// SetTheme stores the theme and opens the submission window: the round moves
// to submitting with a deadline of now plus the club's submission_days. Only
// the round's picker or an admin may do this, and only while it is theme_pending.
func (s *Rounds) SetTheme(ctx context.Context, clubID, roundID, playerID int64, theme string, now time.Time) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE rounds
		    SET theme = ?, phase = 'submitting',
		        submissions_due_at = datetime(?, '+' || (SELECT submission_days FROM clubs WHERE id = rounds.club_id) || ' days')
		  WHERE club_id = ? AND id = ? AND phase = 'theme_pending'
		    AND EXISTS (SELECT 1 FROM players p WHERE p.id = ? AND p.club_id = rounds.club_id AND p.active
		                   AND (p.is_admin OR p.id = picker_id))`,
		theme, now.UTC().Format(sqliteTime), clubID, roundID, playerID)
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

type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// stillToPick returns the IDs of the club's active players who haven't picked a
// theme this season.
func stillToPick(ctx context.Context, q queryer, clubID int64) ([]int64, error) {
	rows, err := q.QueryContext(ctx, `SELECT player_id FROM still_to_pick WHERE club_id = ? ORDER BY player_id`, clubID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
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
	rows, err := s.db.QueryContext(ctx, `SELECT name FROM still_to_pick WHERE club_id = ? ORDER BY name`, clubID)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return p, err
		}
		p.ToPick = append(p.ToPick, name)
	}
	return p, rows.Err()
}

func getRound(ctx context.Context, q queryer, where string, args ...any) (domain.Round, error) {
	r, err := scanRound(q.QueryRowContext(ctx, `SELECT `+roundCols+` FROM rounds WHERE `+where, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Round{}, ErrNotFound
	}
	return r, err
}

func scanRound(row interface{ Scan(...any) error }) (domain.Round, error) {
	var r domain.Round
	var phase, created string
	var subDue, voteDue, closed sql.NullString
	if err := row.Scan(&r.ID, &r.ClubID, &r.Month, &r.Season, &r.IsFinal, &r.PickerID, &r.Theme,
		&phase, &subDue, &voteDue, &created, &closed); err != nil {
		return domain.Round{}, err
	}
	r.Phase = domain.Phase(phase)

	var err error
	if r.CreatedAt, err = parseTime(created); err != nil {
		return domain.Round{}, err
	}
	for _, f := range []struct {
		in  sql.NullString
		out **time.Time
	}{{subDue, &r.SubmissionsDueAt}, {voteDue, &r.VotingDueAt}, {closed, &r.ClosedAt}} {
		if !f.in.Valid {
			continue
		}
		t, err := parseTime(f.in.String)
		if err != nil {
			return domain.Round{}, err
		}
		*f.out = &t
	}
	return r, nil
}
