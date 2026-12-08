package store

import (
	"errors"
	"fmt"
	"strings"
)

var (
	ErrWrongPhase       = errors.New("the round is not in the right phase for that")
	ErrDeadlinePassed   = errors.New("the deadline has passed")
	ErrRoundOpen        = errors.New("this club already has a round in progress")
	ErrMonthTaken       = errors.New("this club already has a round for that month")
	ErrSeasonIncomplete = errors.New("every active player must pick a theme before the final")
	ErrAlreadySubmitted = errors.New("you have already submitted a song for this round")
	ErrBonusUsed        = errors.New("you have already played your bonus track this season")
	ErrSubmissionInUse  = errors.New("that song is already on a ballot, so it can't be deleted")
	ErrAlreadyVoted     = errors.New("you have already cast your ballot")
	ErrInvalidBallot    = errors.New("invalid ballot")
	ErrNotAWinner       = errors.New("quotes can only be attached to a winning submission in its winning category")
	ErrPlayerNameTaken  = errors.New("a player with that name already exists in this club")
	ErrLastAdmin        = errors.New("a club must keep at least one active admin")
	ErrSlugTaken        = errors.New("club slug already exists")
)

// rules maps the database's own rules (the migrations' RAISE codes and
// constraints) to errors, by what SQLite's message ends with.
var rules = []struct {
	message string
	err     error
}{
	{"wrong_phase", ErrWrongPhase},
	{"deadline_passed", ErrDeadlinePassed},
	{"inactive_player", ErrNotFound},
	{"last_admin", ErrLastAdmin},
	{"not_a_winner", ErrNotAWinner},
	{"season_incomplete", ErrSeasonIncomplete},
	{"not_a_finalist", fmt.Errorf("%w: that song isn't in the final", ErrInvalidBallot)},
	{"UNIQUE constraint failed: final_votes.round_id, final_votes.voter_id", ErrAlreadyVoted},
	{"own_song", fmt.Errorf("%w: cannot vote for your own song", ErrInvalidBallot)},
	{"missing_guess", fmt.Errorf("%w: missing guess for a song", ErrInvalidBallot)},
	{"not_a_submitter", fmt.Errorf("%w: that player has no song in this round", ErrInvalidBallot)},
	{"own_guess", fmt.Errorf("%w: cannot guess your own song or yourself", ErrInvalidBallot)},
	{"CHECK constraint failed: different_songs", fmt.Errorf("%w: favorite and best fit must be different songs", ErrInvalidBallot)},
	{"guessed_twice", fmt.Errorf("%w: cannot guess the same player twice", ErrInvalidBallot)},
	{"UNIQUE constraint failed: ballots.round_id, ballots.voter_id", ErrAlreadyVoted},
	{"UNIQUE constraint failed: submissions.round_id, submissions.player_id", ErrAlreadySubmitted},
	{"UNIQUE constraint failed: submissions.bonus_season_id, submissions.player_id", ErrBonusUsed},
	{"UNIQUE constraint failed: rounds.club_id, rounds.month", ErrMonthTaken},
	{"UNIQUE constraint failed: rounds.club_id", ErrRoundOpen},
	{"UNIQUE constraint failed: players.club_id, players.name", ErrPlayerNameTaken},
	{"UNIQUE constraint failed: clubs.slug", ErrSlugTaken},
}

// ruleError turns an error from the database refusing a write into the matching
// error above. Other errors, including nil, are returned unchanged. Foreign key
// failures name no constraint, so callers say what one means to them: the thing
// referred to doesn't exist in this club or round (or, for a delete, is in use).
func ruleError(err, foreignKey error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	// The driver appends the result code: "constraint failed: wrong_phase (1811)".
	if i := strings.LastIndex(msg, " ("); i >= 0 {
		msg = msg[:i]
	}
	for _, r := range rules {
		if strings.HasSuffix(msg, r.message) {
			return r.err
		}
	}
	if foreignKey != nil && strings.HasSuffix(msg, "FOREIGN KEY constraint failed") {
		return foreignKey
	}
	return err
}
