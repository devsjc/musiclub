package store

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"musiclub/internal/db"
	"musiclub/internal/domain"
)

type roundsEnv struct {
	rounds  *Rounds
	players *Players
	club    domain.Club
	other   domain.Club
}

func newRounds(t *testing.T) *roundsEnv {
	t.Helper()
	d, err := db.Open(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { d.Close() })

	clubs := NewClubs(d)
	a, err := clubs.Create(context.Background(), "a", "A")
	require.NoError(t, err)
	b, err := clubs.Create(context.Background(), "b", "B")
	require.NoError(t, err)
	return &roundsEnv{rounds: NewRounds(d), players: NewPlayers(d), club: a, other: b}
}

func (e *roundsEnv) player(t *testing.T, c domain.Club, name string) domain.Player {
	t.Helper()
	p, err := e.players.Create(context.Background(), c.ID, name, false)
	require.NoError(t, err)
	return p
}

// first always picks the lowest ID, last the highest.
func first(ids []int64) int64 { return ids[0] }
func last(ids []int64) int64  { return ids[len(ids)-1] }

// closeRound takes a newly created round through every phase.
func (e *roundsEnv) closeRound(t *testing.T, r domain.Round) {
	t.Helper()
	ctx, now := context.Background(), time.Now()
	if !r.IsFinal {
		require.NoError(t, e.rounds.SetTheme(ctx, r.ClubID, r.ID, r.PickerID, "Rain", now))
		require.NoError(t, e.rounds.ForceAdvance(ctx, r.ClubID, r.ID, now))
	}
	require.NoError(t, e.rounds.ForceAdvance(ctx, r.ClubID, r.ID, now))
	require.NoError(t, e.rounds.Publish(ctx, r.ClubID, r.ID, now))
}

func TestRoundsCreate(t *testing.T) {
	e := newRounds(t)
	ctx := context.Background()
	sam := e.player(t, e.club, "sam")

	r, err := e.rounds.Create(ctx, e.club.ID, "2026-03", t0, first)
	require.NoError(t, err)
	require.Equal(t, sam.ID, r.PickerID)
	require.Equal(t, 1, r.Season)
	require.Equal(t, domain.PhaseThemePending, r.Phase)
	require.Empty(t, r.Theme)
	require.Nil(t, r.SubmissionsDueAt)
	require.Equal(t, e.club.ID, r.ClubID)

	_, err = e.rounds.Create(ctx, e.club.ID, "2026-04", t0, first)
	require.ErrorIs(t, err, ErrRoundOpen, "second open round")
	e.closeRound(t, r)
	_, err = e.rounds.Create(ctx, e.club.ID, "2026-03", t0, first)
	require.ErrorIs(t, err, ErrMonthTaken, "repeat month")
}

func TestRoundsCreateNeedsActivePlayers(t *testing.T) {
	e := newRounds(t)
	ctx := context.Background()
	_, err := e.rounds.Create(ctx, e.club.ID, "2026-03", t0, first)
	require.ErrorIs(t, err, ErrNoPlayers, "no players")

	retired := e.player(t, e.club, "retired")
	e.player(t, e.club, "admin")
	_, err = e.players.db.Exec(`UPDATE players SET active = 0 WHERE id = ?`, retired.ID)
	require.NoError(t, err)
	r, err := e.rounds.Create(ctx, e.club.ID, "2026-03", t0, last)
	require.NoError(t, err)
	require.NotEqual(t, retired.ID, r.PickerID, "retired player must not be picked")
}

func TestRoundsEveryonePicksOnceThenFinal(t *testing.T) {
	e := newRounds(t)
	ctx := context.Background()
	a, b := e.player(t, e.club, "a"), e.player(t, e.club, "b")

	var picked []int64
	var seasons []int
	for _, month := range []string{"2026-01", "2026-02", "2026-03", "2026-04"} {
		r, err := e.rounds.Create(ctx, e.club.ID, month, t0, first)
		require.NoError(t, err)
		require.Equal(t, r.PickerID == 0, r.IsFinal)
		picked, seasons = append(picked, r.PickerID), append(seasons, r.Season)
		e.closeRound(t, r)
	}
	require.Equal(t, []int64{a.ID, b.ID, 0, a.ID}, picked)
	require.Equal(t, []int{1, 1, 1, 2}, seasons)
}

func TestRoundsPickerIncludesPlayersWhoJoinLate(t *testing.T) {
	e := newRounds(t)
	ctx := context.Background()
	a := e.player(t, e.club, "a")
	r, err := e.rounds.Create(ctx, e.club.ID, "2026-01", t0, first)
	require.NoError(t, err)
	require.Equal(t, a.ID, r.PickerID)
	e.closeRound(t, r)

	b := e.player(t, e.club, "b") // must pick before the final
	r, err = e.rounds.Create(ctx, e.club.ID, "2026-02", t0, first)
	require.NoError(t, err)
	require.Equal(t, b.ID, r.PickerID, "want b")
	require.Equal(t, 1, r.Season)
}

func TestRoundsSetTheme(t *testing.T) {
	e := newRounds(t)
	ctx := context.Background()
	sam, kit := e.player(t, e.club, "sam"), e.player(t, e.club, "kit")
	_, err := e.rounds.db.Exec(`UPDATE clubs SET submission_days = 10 WHERE id = ?`, e.club.ID)
	require.NoError(t, err)

	r, err := e.rounds.Create(ctx, e.club.ID, "2026-01", t0, first)
	require.NoError(t, err)
	require.Equal(t, sam.ID, r.PickerID)
	now := time.Date(2026, 1, 5, 12, 30, 0, 0, time.UTC)

	require.ErrorIs(t, e.rounds.SetTheme(ctx, e.club.ID, r.ID, kit.ID, "Rain", now), ErrNotPicker, "non-picker")
	require.ErrorIs(t, e.rounds.SetTheme(ctx, e.other.ID, r.ID, sam.ID, "Rain", now), ErrNotFound, "other club")
	got, _ := e.rounds.Get(ctx, e.club.ID, r.ID)
	require.Equal(t, domain.PhaseThemePending, got.Phase, "rejected writes changed the round")

	// An admin can set it on the picker's behalf, but only in their own club.
	foreign, err := e.players.Create(ctx, e.other.ID, "foreign", true)
	require.NoError(t, err)
	require.ErrorIs(t, e.rounds.SetTheme(ctx, e.club.ID, r.ID, foreign.ID, "Rain", now), ErrNotPicker, "another club's admin")
	require.NoError(t, e.players.SetAdmin(ctx, e.club.ID, kit.ID, true))
	require.NoError(t, e.rounds.SetTheme(ctx, e.club.ID, r.ID, kit.ID, "Rain", now))
	got, err = e.rounds.ByMonth(ctx, e.club.ID, "2026-01")
	require.NoError(t, err)
	require.Equal(t, domain.PhaseSubmitting, got.Phase)
	require.Equal(t, "Rain", got.Theme)
	wantDue := time.Date(2026, 1, 15, 12, 30, 0, 0, time.UTC)
	require.NotNil(t, got.SubmissionsDueAt)
	require.True(t, got.SubmissionsDueAt.Equal(wantDue), "due = %v, want %v", got.SubmissionsDueAt, wantDue)

	require.ErrorIs(t, e.rounds.SetTheme(ctx, e.club.ID, r.ID, sam.ID, "Sun", now), ErrWrongPhase, "second SetTheme")
}

func TestRoundsAreClubScoped(t *testing.T) {
	e := newRounds(t)
	ctx := context.Background()
	e.player(t, e.club, "sam")
	e.player(t, e.other, "bob")

	r, err := e.rounds.Create(ctx, e.club.ID, "2026-01", t0, first)
	require.NoError(t, err)
	_, err = e.rounds.Get(ctx, e.other.ID, r.ID)
	require.ErrorIs(t, err, ErrNotFound, "Get across clubs")
	_, err = e.rounds.ByMonth(ctx, e.other.ID, "2026-01")
	require.ErrorIs(t, err, ErrNotFound, "ByMonth across clubs")
	_, err = e.rounds.Current(ctx, e.other.ID)
	require.ErrorIs(t, err, ErrNotFound, "Current across clubs")
	// The other club is free to run the same month at the same time.
	_, err = e.rounds.Create(ctx, e.other.ID, "2026-01", t0, first)
	require.NoError(t, err, "other club's round")
}
