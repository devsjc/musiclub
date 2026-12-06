package store

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"musiclub/internal/domain"
)

// scoreEnv is a club with players a to e, and a round to score.
type scoreEnv struct {
	*roundsEnv
	t       *testing.T
	round   domain.Round
	players map[string]domain.Player
	subs    map[string]domain.Submission // by player name
}

func newScores(t *testing.T) *scoreEnv {
	t.Helper()
	e := &scoreEnv{roundsEnv: newRounds(t), t: t, players: map[string]domain.Player{}, subs: map[string]domain.Submission{}}
	for _, n := range []string{"a", "b", "c", "d", "e"} {
		e.players[n] = e.player(t, e.club, n)
	}
	r, err := e.rounds.Create(context.Background(), e.club.ID, "2026-03", t0, first)
	require.NoError(t, err)
	require.NoError(t, e.rounds.SetTheme(context.Background(), e.club.ID, r.ID, r.PickerID, "Rain", t0))
	e.round = r
	return e
}

func (e *scoreEnv) submit(player, key string, after time.Duration) {
	e.t.Helper()
	sub, err := NewSubmissions(e.rounds.db).Create(context.Background(), e.club.ID, e.round.ID, e.players[player].ID, song(key), t0.Add(after))
	require.NoError(e.t, err)
	e.subs[player] = sub
}

func (e *scoreEnv) advance() {
	e.t.Helper()
	require.NoError(e.t, e.rounds.ForceAdvance(context.Background(), e.club.ID, e.round.ID, t0))
}

// vote casts voter's ballot for the songs by the players named.
func (e *scoreEnv) vote(voter, favorite, bestFit string) {
	e.t.Helper()
	var subs []domain.Submission
	for _, sub := range e.subs {
		subs = append(subs, sub)
	}
	require.NoError(e.t, NewBallots(e.rounds.db).Create(context.Background(), e.club.ID, domain.Ballot{
		RoundID: e.round.ID, VoterID: e.players[voter].ID,
		FavoriteSubmissionID: e.subs[favorite].ID, BestFitSubmissionID: e.subs[bestFit].ID,
		Guesses: truth(e.players[voter].ID, subs...),
	}, t0))
}

func (e *scoreEnv) publish() {
	e.t.Helper()
	require.NoError(e.t, e.rounds.Publish(context.Background(), e.club.ID, e.round.ID, t0))
}

// events returns "player kind points" for each score event, in no useful order.
func (e *scoreEnv) events() []string {
	e.t.Helper()
	rows, err := e.rounds.db.Query(`SELECT p.name, e.kind, e.points FROM score_events e JOIN players p ON p.id = e.player_id`)
	require.NoError(e.t, err)
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name, kind string
		var points int
		require.NoError(e.t, rows.Scan(&name, &kind, &points))
		out = append(out, fmt.Sprintf("%s %s %d", name, kind, points))
	}
	require.NoError(e.t, rows.Err())
	return out
}

func TestScoresOnlyOnceClosed(t *testing.T) {
	e := newScores(t)
	e.submit("a", "1", 0)
	e.submit("b", "2", 0)
	e.advance()
	e.vote("c", "a", "b")
	e.advance()
	require.Empty(t, e.events(), "scores must stay hidden until the round is published")
	e.publish()
	require.ElementsMatch(t, []string{
		"a favorite_vote 1", "b best_fit_vote 1",
		"a favorite_winner 1", "b best_fit_winner 1",
		"a overall_winner 0", "b overall_winner 0", // an honour, not points
	}, e.events())
}

func TestScoresWinnerAndTies(t *testing.T) {
	e := newScores(t)
	e.submit("a", "1", 0)
	e.submit("b", "2", 0)
	e.submit("c", "3", 0)
	e.advance()
	e.vote("d", "a", "b")
	e.vote("e", "a", "c")
	e.vote("b", "c", "a")
	e.advance()
	e.publish()
	require.ElementsMatch(t, []string{
		"a favorite_vote 1", "a favorite_vote 1", "c favorite_vote 1",
		"b best_fit_vote 1", "c best_fit_vote 1", "a best_fit_vote 1",
		"a favorite_winner 1",
		"a best_fit_winner 1", "b best_fit_winner 1", "c best_fit_winner 1", // three-way tie
		"a overall_winner 0",
	}, e.events())
}

func TestScoresNoVotesNoWinner(t *testing.T) {
	e := newScores(t)
	e.submit("a", "1", 0)
	e.advance()
	e.advance()
	e.publish()
	require.Empty(t, e.events())
}

func TestScoresTrendsetter(t *testing.T) {
	e := newScores(t)
	e.submit("c", "same", 2*time.Hour)
	e.submit("a", "same", 0) // earliest, though not the lowest ID
	e.submit("b", "same", time.Hour)
	e.submit("d", "tied", 0) // tied on time: the lowest ID is first
	e.submit("e", "tied", 0)
	e.advance()
	e.advance()
	e.publish()
	require.ElementsMatch(t, []string{"a trendsetter 1", "a trendsetter 1", "d trendsetter 1"}, e.events())

	// Splitting a false duplicate changes the scores of a closed round at once.
	require.NoError(t, NewSubmissions(e.rounds.db).SetSongKey(context.Background(), e.club.ID, e.round.ID, e.subs["e"].ID, "split"))
	require.ElementsMatch(t, []string{"a trendsetter 1", "a trendsetter 1"}, e.events())
}

func TestTallies(t *testing.T) {
	e := newScores(t)
	e.submit("a", "1", 0)
	e.submit("b", "2", 0)
	e.submit("c", "3", 0)
	e.advance()
	e.vote("d", "a", "b")
	got, err := NewScores(e.rounds.db).Tallies(context.Background(), e.club.ID, e.round.ID)
	require.NoError(t, err)
	require.Equal(t, map[int64]Tally{
		e.subs["a"].ID: {Favorite: 1, Winner: true},
		e.subs["b"].ID: {BestFit: 1, Winner: true},
		e.subs["c"].ID: {},
	}, got)
}
