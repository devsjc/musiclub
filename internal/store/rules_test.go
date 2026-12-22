package store

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"musiclub/internal/domain"
)

// These go straight to the database: its rules must hold whatever the Go code does.

func TestRoundPhasesOnlyStepForward(t *testing.T) {
	phases := []string{"theme_pending", "submitting", "voting", "review", "closed"}
	for from := range phases {
		for to := range phases {
			e := newRounds(t)
			e.player(t, e.club, "sam")
			r, err := e.rounds.Create(context.Background(), e.club.ID, "2026-03", t0, first)
			require.NoError(t, err)
			set := func(phase int) error {
				// Fill in whatever the phase needs, so only the transition can be at fault.
				_, err := e.rounds.db.Exec(`UPDATE rounds SET phase = ?2,
					theme              = iif(?1 >= 1, 'Rain', NULL),
					submissions_due_at = iif(?1 >= 1, '2026-03-15 09:00:00', NULL),
					voting_due_at      = iif(?1 >= 2, '2026-03-29 09:00:00', NULL),
					closed_at          = iif(?1 >= 4, '2026-03-30 09:00:00', NULL) WHERE id = ?3`, phase, phases[phase], r.ID)
				return ruleError(err, nil)
			}
			for p := 1; p <= from; p++ {
				require.NoError(t, set(p))
			}
			if to == from || to == from+1 {
				require.NoError(t, set(to), "%s -> %s", phases[from], phases[to])
			} else {
				require.ErrorIs(t, set(to), ErrWrongPhase, "%s -> %s", phases[from], phases[to])
			}
		}
	}
}

func TestRoundPhaseNeedsItsData(t *testing.T) {
	e := newRounds(t)
	e.player(t, e.club, "sam")
	_, err := e.rounds.Create(context.Background(), e.club.ID, "2026-03", t0, first)
	require.NoError(t, err)
	_, err = e.rounds.db.Exec(`UPDATE rounds SET phase = 'submitting'`)
	require.ErrorContains(t, err, "CHECK constraint failed", "no theme or deadline")
	_, err = e.rounds.db.Exec(`UPDATE rounds SET theme = 'Rain'`)
	require.ErrorContains(t, err, "CHECK constraint failed", "theme without opening submissions")
}

func TestPickerIsFixed(t *testing.T) {
	e := newSubs(t)
	_, err := e.rounds.db.Exec(`UPDATE rounds SET picker_id = ?`, e.kit.ID)
	require.ErrorIs(t, ruleError(err, nil), ErrWrongPhase)
}

func TestBallotRules(t *testing.T) {
	e, ballots, pat, subs := newVotingRound(t)
	ctx := context.Background()
	alex := e.player(t, e.club, "alex") // votes, but has no song
	bob := e.player(t, e.other, "bob")

	valid := func() domain.Ballot {
		return domain.Ballot{
			RoundID: e.round.ID, VoterID: e.sam.ID,
			FavoriteSubmissionID: subs[1].ID, BestFitSubmissionID: subs[2].ID,
			Guesses: map[int64]int64{
				subs[1].ID: pat.ID,
				subs[2].ID: e.kit.ID,
			},
		}
	}
	for name, change := range map[string]func(*domain.Ballot){
		"same song twice":          func(b *domain.Ballot) { b.BestFitSubmissionID = subs[1].ID },
		"own song as favourite":    func(b *domain.Ballot) { b.FavoriteSubmissionID = subs[0].ID },
		"own song as best fit":     func(b *domain.Ballot) { b.BestFitSubmissionID = subs[0].ID },
		"song not in the round":    func(b *domain.Ballot) { b.FavoriteSubmissionID = 9999 },
		"voter from another club":  func(b *domain.Ballot) { b.VoterID = bob.ID },
		"missing a guess":          func(b *domain.Ballot) { delete(b.Guesses, subs[2].ID) },
		"no guesses":               func(b *domain.Ballot) { b.Guesses = nil },
		"guessing own song":        func(b *domain.Ballot) { b.Guesses[subs[0].ID] = pat.ID; delete(b.Guesses, subs[1].ID) },
		"guessing oneself":         func(b *domain.Ballot) { b.Guesses[subs[1].ID] = e.sam.ID },
		"guessing a non-submitter": func(b *domain.Ballot) { b.Guesses[subs[1].ID] = alex.ID },
		"guessing someone twice":   func(b *domain.Ballot) { b.Guesses[subs[2].ID] = pat.ID },
	} {
		b := valid()
		change(&b)
		require.ErrorIs(t, ballots.Create(ctx, e.club.ID, b, t0), ErrInvalidBallot, name)
	}
	var left int
	require.NoError(t, e.rounds.db.QueryRow(`SELECT (SELECT COUNT(*) FROM ballots) + (SELECT COUNT(*) FROM guesses)`).Scan(&left))
	require.Zero(t, left, "a refused ballot left a row")

	require.NoError(t, ballots.Create(ctx, e.club.ID, valid(), t0))
}

func TestSubmissionDeleteRules(t *testing.T) {
	e, ballots, pat, subs := newVotingRound(t)
	ctx := context.Background()
	require.NoError(t, ballots.Create(ctx, e.club.ID, domain.Ballot{
		RoundID: e.round.ID, VoterID: pat.ID,
		FavoriteSubmissionID: subs[0].ID, BestFitSubmissionID: subs[1].ID,
		Guesses: truth(pat.ID, subs[:]...),
	}, t0))

	del := func(i int) error { return e.subs.Delete(ctx, e.club.ID, e.round.ID, subs[i].ID) }
	require.ErrorIs(t, del(0), ErrSubmissionInUse, "voted for")
	require.ErrorIs(t, del(1), ErrSubmissionInUse, "voted for")

	advance := func() error { return e.rounds.ForceAdvance(ctx, e.club.ID, e.round.ID, t0) }
	publish := func() error { return e.rounds.Publish(ctx, e.club.ID, e.round.ID, t0) }
	for _, next := range []func() error{advance, publish} {
		require.NoError(t, next())
		require.ErrorIs(t, del(2), ErrWrongPhase, "a song nobody voted for, after voting")
	}
}

func TestGuessedSongCantBeDeleted(t *testing.T) {
	e, ballots, _, subs := newVotingRound(t)
	ctx := context.Background()
	alex := e.player(t, e.club, "alex")
	require.NoError(t, ballots.Create(ctx, e.club.ID, domain.Ballot{
		RoundID: e.round.ID, VoterID: alex.ID,
		FavoriteSubmissionID: subs[0].ID, BestFitSubmissionID: subs[1].ID,
		Guesses: truth(alex.ID, subs[:]...),
	}, t0))
	require.ErrorIs(t, e.subs.Delete(ctx, e.club.ID, e.round.ID, subs[2].ID), ErrSubmissionInUse)
}

func TestSongKeyAndQuoteRules(t *testing.T) {
	e, ballots, pat, subs := newVotingRound(t)
	ctx := context.Background()
	quotes := NewQuotes(e.rounds.db)
	require.NoError(t, ballots.Create(ctx, e.club.ID, domain.Ballot{
		RoundID: e.round.ID, VoterID: pat.ID,
		FavoriteSubmissionID: subs[0].ID, BestFitSubmissionID: subs[1].ID,
		Guesses: truth(pat.ID, subs[:]...),
	}, t0))
	quote := domain.FeaturedQuote{RoundID: e.round.ID, Category: domain.QuoteCategoryFavorite, SubmissionID: subs[0].ID, Quote: "Wow"}

	require.ErrorIs(t, e.subs.SetSongKey(ctx, e.club.ID, e.round.ID, subs[0].ID, "x"), ErrWrongPhase, "key while voting")
	require.ErrorIs(t, quotes.Add(ctx, e.club.ID, quote), ErrWrongPhase, "quote while voting")

	require.NoError(t, e.rounds.ForceAdvance(ctx, e.club.ID, e.round.ID, t0))
	require.NoError(t, e.subs.SetSongKey(ctx, e.club.ID, e.round.ID, subs[0].ID, "x"))
	require.ErrorIs(t, quotes.Add(ctx, e.other.ID, quote), ErrNotFound, "another club's round")
	loser := quote
	loser.SubmissionID = subs[1].ID // won best fit, not favourite
	require.ErrorIs(t, quotes.Add(ctx, e.club.ID, loser), ErrNotAWinner)
	require.NoError(t, quotes.Add(ctx, e.club.ID, quote))

	require.NoError(t, e.rounds.Publish(ctx, e.club.ID, e.round.ID, t0))
	list, err := quotes.List(ctx, e.club.ID, e.round.ID)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.ErrorIs(t, quotes.Delete(ctx, e.club.ID, e.round.ID, list[0].ID), ErrWrongPhase, "quote once closed")
}

func TestAdvanceShufflesAndStops(t *testing.T) {
	e, _, _, subs := newVotingRound(t)
	ctx := context.Background()
	list, err := e.subs.List(ctx, e.club.ID, e.round.ID)
	require.NoError(t, err)
	require.Len(t, list, len(subs))
	for i, sub := range list {
		require.Equal(t, i+1, *sub.Position)
	}

	// One step per tick, even long after both deadlines; and review is the end of the line.
	late := t0.AddDate(1, 0, 0)
	for range 2 {
		require.NoError(t, e.rounds.AdvancePhases(ctx, late))
		r, err := e.rounds.Get(ctx, e.club.ID, e.round.ID)
		require.NoError(t, err)
		require.Equal(t, domain.PhaseReview, r.Phase)
	}
	require.ErrorIs(t, e.rounds.ForceAdvance(ctx, e.club.ID, e.round.ID, late), ErrWrongPhase)
	require.ErrorIs(t, e.rounds.ForceAdvance(ctx, e.other.ID, e.round.ID, late), ErrNotFound)
	require.ErrorIs(t, e.rounds.Publish(ctx, e.other.ID, e.round.ID, time.Now()), ErrNotFound)
}

func TestBonusTrackRules(t *testing.T) {
	e := newSubs(t)
	ctx := context.Background()
	ballots, pat := NewBallots(e.rounds.db), e.player(t, e.club, "pat")
	submit := func(p domain.Player, key string, bonus bool) (domain.Submission, error) {
		s := song(key)
		s.IsBonus = bonus
		return e.subs.Create(ctx, e.club.ID, e.round.ID, p.ID, s, t0)
	}
	var subs []domain.Submission
	for _, p := range []domain.Player{e.sam, e.kit, pat} {
		s, err := submit(p, p.Name, false)
		require.NoError(t, err)
		subs = append(subs, s)
	}
	for _, p := range []domain.Player{e.sam, e.kit} {
		s, err := submit(p, p.Name+" bonus", true)
		require.NoError(t, err)
		subs = append(subs, s)
	}
	_, err := submit(e.sam, "again", true)
	require.ErrorIs(t, err, ErrBonusUsed)
	_, err = submit(e.sam, "again", false)
	require.ErrorIs(t, err, ErrAlreadySubmitted)
	main, err := e.subs.ByPlayer(ctx, e.club.ID, e.round.ID, e.sam.ID)
	require.NoError(t, err)
	require.False(t, main.IsBonus)

	// Each player can be guessed once for each kind of song.
	require.NoError(t, e.rounds.ForceAdvance(ctx, e.club.ID, e.round.ID, t0))
	b := domain.Ballot{
		RoundID: e.round.ID, VoterID: pat.ID,
		FavoriteSubmissionID: subs[0].ID, BestFitSubmissionID: subs[3].ID, Guesses: truth(pat.ID, subs...),
	}
	b.Guesses[subs[4].ID] = e.sam.ID // as well as their own bonus track
	require.ErrorIs(t, ballots.Create(ctx, e.club.ID, b, t0), ErrInvalidBallot)
	b.Guesses[subs[4].ID] = e.kit.ID
	require.NoError(t, ballots.Create(ctx, e.club.ID, b, t0))

	// Nor can it be used in a later round of the season.
	require.NoError(t, e.rounds.ForceAdvance(ctx, e.club.ID, e.round.ID, t0))
	require.NoError(t, e.rounds.Publish(ctx, e.club.ID, e.round.ID, t0))
	next, err := e.rounds.Create(ctx, e.club.ID, "2026-04", t0, first)
	require.NoError(t, err)
	require.NoError(t, e.rounds.SetTheme(ctx, e.club.ID, next.ID, next.PickerID, "Sun", "", t0))
	e.round = next
	_, err = submit(e.sam, "later", true)
	require.ErrorIs(t, err, ErrBonusUsed)
	_, err = submit(pat, "later", true)
	require.NoError(t, err)

	// Both songs' votes count.
	var points, rounds int
	require.NoError(t, e.rounds.db.QueryRow(`SELECT points, played FROM player_rounds WHERE player_id = ?`, e.sam.ID).Scan(&points, &rounds))
	require.Equal(t, []int{2, 1}, []int{points, rounds})
}
