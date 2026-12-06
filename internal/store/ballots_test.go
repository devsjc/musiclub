package store

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"musiclub/internal/domain"
)

// newVotingRound has three songs, by sam, kit and pat, and is open for voting.
func newVotingRound(t *testing.T) (e *subsEnv, ballots *Ballots, pat domain.Player, subs [3]domain.Submission) {
	t.Helper()
	e = newSubs(t)
	ctx := context.Background()
	pat = e.player(t, e.club, "pat")
	for i, p := range []domain.Player{e.sam, e.kit, pat} {
		var err error
		subs[i], err = e.subs.Create(ctx, e.club.ID, e.round.ID, p.ID, song(p.Name), t0)
		require.NoError(t, err)
	}
	require.NoError(t, e.rounds.ForceAdvance(ctx, e.club.ID, e.round.ID, t0))
	return e, NewBallots(e.rounds.db), pat, subs
}

// truth guesses every song correctly, except the voter's own.
func truth(voterID int64, subs ...domain.Submission) map[int64]int64 {
	out := map[int64]int64{}
	for _, sub := range subs {
		if sub.PlayerID != voterID {
			out[sub.ID] = sub.PlayerID
		}
	}
	return out
}

func TestBallotsCreate(t *testing.T) {
	e, ballots, pat, subs := newVotingRound(t)
	sub2, sub1 := subs[1], subs[2]
	ctx := context.Background()

	b := domain.Ballot{
		RoundID:              e.round.ID,
		VoterID:              e.sam.ID,
		FavoriteSubmissionID: sub2.ID,
		FavoriteComment:      "Awesome",
		BestFitSubmissionID:  sub1.ID,
		BestFitComment:       "Fits the theme",
		Guesses:              truth(e.sam.ID, subs[:]...),
	}

	require.NoError(t, ballots.Create(ctx, e.club.ID, b, t0))

	// Second vote returns ErrAlreadyVoted
	err := ballots.Create(ctx, e.club.ID, b, t0.Add(time.Hour))
	require.ErrorIs(t, err, ErrAlreadyVoted)

	// Once, whole
	var got domain.Ballot
	var n, guesses int
	require.NoError(t, e.rounds.db.QueryRow(`SELECT COUNT(*), voter_id, favorite_submission_id, favorite_comment, best_fit_submission_id, best_fit_comment,
		(SELECT COUNT(*) FROM guesses) FROM ballots`).Scan(
		&n, &got.VoterID, &got.FavoriteSubmissionID, &got.FavoriteComment, &got.BestFitSubmissionID, &got.BestFitComment, &guesses))
	require.Equal(t, 1, n)
	require.Equal(t, 2, guesses)
	got.RoundID, got.Guesses = b.RoundID, b.Guesses
	require.Equal(t, b, got)

	// The checklist ticks sam only
	list, err := e.rounds.Checklist(ctx, e.club.ID, e.round.ID)
	require.NoError(t, err)
	require.Equal(t, []CheckItem{{e.kit.ID, "kit", false}, {pat.ID, "pat", false}, {e.sam.ID, "sam", true}}, list)
}

func TestBallotsCreateRefusals(t *testing.T) {
	e, ballots, _, subs := newVotingRound(t)
	sub2, sub1 := subs[1], subs[2]
	ctx := context.Background()

	b := domain.Ballot{
		RoundID:              e.round.ID,
		VoterID:              e.sam.ID,
		FavoriteSubmissionID: sub2.ID,
		BestFitSubmissionID:  sub1.ID,
	}

	// Inactive player cannot vote
	require.NoError(t, e.players.SetActive(ctx, e.club.ID, e.sam.ID, false))
	require.ErrorIs(t, ballots.Create(ctx, e.club.ID, b, t0), ErrNotFound)
	require.NoError(t, e.players.SetActive(ctx, e.club.ID, e.sam.ID, true))

	// Deadline passed
	past := t0.AddDate(0, 0, 15)
	require.ErrorIs(t, ballots.Create(ctx, e.club.ID, b, past), ErrDeadlinePassed)

	// Wrong phase
	require.NoError(t, e.rounds.ForceAdvance(ctx, e.club.ID, e.round.ID, t0))
	require.ErrorIs(t, ballots.Create(ctx, e.club.ID, b, t0), ErrWrongPhase)
}
