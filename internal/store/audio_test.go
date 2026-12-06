package store

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"musiclub/internal/domain"
)

func saveAllAudio(t *testing.T, a *Audio) {
	t.Helper()
	wanted, err := a.Wanted(context.Background())
	require.NoError(t, err)
	for _, w := range wanted {
		require.NoError(t, a.Save(context.Background(), w, []byte("audio")))
	}
}

func savedAudio(t *testing.T, a *Audio) (n int) {
	t.Helper()
	require.NoError(t, a.db.QueryRow(`SELECT COUNT(*) FROM audio`).Scan(&n))
	return n
}

func TestAudioPlaysOnlyWhileVoting(t *testing.T) {
	e := newScores(t)
	ctx := context.Background()
	a := NewAudio(e.rounds.db)
	e.submit("a", "x", 0)
	e.submit("b", "y", 0)
	e.submit("c", "z", 0)
	get := func() error {
		_, err := a.Get(ctx, e.round.ID, e.subs["b"].ID)
		return err
	}

	saveAllAudio(t, a)
	require.ErrorIs(t, get(), ErrNotFound, "songs are still coming in")
	e.advance()
	require.NoError(t, get())
	playable, err := a.Playable(ctx, e.round.ID)
	require.NoError(t, err)
	require.Len(t, playable, 3)
	e.vote("a", "b", "c")
	e.advance()
	require.ErrorIs(t, get(), ErrNotFound, "voting is over")

	// Publishing keeps the favourite (not the best fit), but doesn't play it.
	e.publish()
	require.ErrorIs(t, get(), ErrNotFound)
	var kept int64
	require.NoError(t, a.db.QueryRow(`SELECT submission_id FROM audio`).Scan(&kept))
	require.Equal(t, e.subs["b"].ID, kept)
	require.Equal(t, 1, savedAudio(t, a))
}

func TestAudioOfFavouritesLastsUntilTheNextSeason(t *testing.T) {
	e := newFinal(t) // four favourites, as the third round was a tie
	ctx := context.Background()
	a := NewAudio(e.rounds.db)
	wanted, err := a.Wanted(ctx)
	require.NoError(t, err)
	require.Len(t, wanted, 4)
	saveAllAudio(t, a)

	// Another club's round closing leaves them alone.
	e.player(t, e.other, "z")
	r, err := e.rounds.Create(ctx, e.other.ID, "2026-04", t0, first)
	require.NoError(t, err)
	e.closeRound(t, r)

	playable, err := a.Playable(ctx, e.final.ID)
	require.NoError(t, err)
	require.Len(t, playable, 4)
	require.True(t, playable[e.songs[0][0].ID])
	require.NoError(t, e.rounds.ForceAdvance(ctx, e.club.ID, e.final.ID, t0))
	playable, err = a.Playable(ctx, e.final.ID)
	require.NoError(t, err)
	require.Empty(t, playable, "voting is over")

	require.NoError(t, e.rounds.Publish(ctx, e.club.ID, e.final.ID, t0))
	require.Zero(t, savedAudio(t, a), "the next season has started")
	wanted, err = a.Wanted(ctx)
	require.NoError(t, err)
	require.Empty(t, wanted)
}

func TestAudioOfAReplacedSongIsNotSaved(t *testing.T) {
	e := newSubs(t)
	ctx := context.Background()
	a := NewAudio(e.rounds.db)
	submit := func(key string) domain.Submission {
		sub, err := e.subs.Create(ctx, e.club.ID, e.round.ID, e.sam.ID, song(key), t0)
		require.NoError(t, err)
		return sub
	}

	old := submit("old")
	require.NoError(t, e.subs.Delete(ctx, e.club.ID, e.round.ID, old.ID))
	require.Equal(t, old.ID, submit("new").ID, "SQLite reuses the ID")
	require.NoError(t, a.Save(ctx, WantedAudio{old.ID, old.URL}, []byte("old song")))
	require.Zero(t, savedAudio(t, a))

	saveAllAudio(t, a)
	require.Equal(t, 1, savedAudio(t, a))
	require.NoError(t, e.subs.Delete(ctx, e.club.ID, e.round.ID, old.ID))
	require.Zero(t, savedAudio(t, a), "deleting a song deletes its audio")
}
