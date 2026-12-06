// Package rounds is the lifecycle service: it parses and cleans what players and
// admins send, and drives rounds from phase to phase. The rules themselves are
// enforced by the database (internal/db/migrations).
package rounds

import (
	"context"
	"database/sql"
	"errors"
	"math/rand/v2"
	"strings"
	"time"
	"unicode/utf8"

	"musiclub/internal/domain"
	"musiclub/internal/linkresolver"
	"musiclub/internal/store"
)

const (
	maxTheme = 100
)

var (
	ErrInvalidMonth  = errors.New("month must look like 2026-03")
	ErrThemeRequired = errors.New("a theme is required")
	ErrThemeTooLong  = errors.New("the theme must be at most 100 characters")
)

type Service struct {
	rounds   *store.Rounds
	subs     *store.Submissions
	ballots  *store.Ballots
	quotes   *store.Quotes
	scores   *store.Scores
	finals   *store.Finals
	resolver *linkresolver.Resolver
	now      func() time.Time
	intn     func(n int) int
}

func New(db *sql.DB, resolver *linkresolver.Resolver) *Service {
	return &Service{
		rounds:   store.NewRounds(db),
		subs:     store.NewSubmissions(db),
		ballots:  store.NewBallots(db),
		quotes:   store.NewQuotes(db),
		scores:   store.NewScores(db),
		finals:   store.NewFinals(db),
		resolver: resolver,
		now:      time.Now,
		intn:     rand.IntN,
	}
}

// StartRound creates the club's round for month ("YYYY-MM"): one with a theme
// picker chosen at random, or the season's final (DESIGN.md §5.4).
func (s *Service) StartRound(ctx context.Context, clubID int64, month string) (domain.Round, error) {
	if t, err := time.Parse("2006-01", month); err != nil || t.Format("2006-01") != month {
		return domain.Round{}, ErrInvalidMonth
	}
	return s.rounds.Create(ctx, clubID, month, s.now(), s.choose)
}

// SetTheme records the theme, from its picker or an admin, and opens the submission window.
func (s *Service) SetTheme(ctx context.Context, clubID, roundID, playerID int64, theme string) error {
	theme = strings.TrimSpace(theme)
	switch {
	case theme == "":
		return ErrThemeRequired
	case utf8.RuneCountInString(theme) > maxTheme:
		return ErrThemeTooLong
	}
	return s.rounds.SetTheme(ctx, clubID, roundID, playerID, theme, s.now())
}

func (s *Service) choose(ids []int64) int64 { return ids[s.intn(len(ids))] }

// Tick advances any rounds that have met their phase transition conditions
// (DESIGN.md §4). It is idempotent and safe to run concurrently.
func (s *Service) Tick(ctx context.Context, now time.Time) error {
	return s.rounds.AdvancePhases(ctx, now)
}

// AdvanceRound lets an admin immediately advance a round's phase
// (submitting -> voting or voting -> review).
func (s *Service) AdvanceRound(ctx context.Context, clubID, roundID int64) error {
	return s.rounds.ForceAdvance(ctx, clubID, roundID, s.now())
}
