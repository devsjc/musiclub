package rounds

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"musiclub/internal/domain"
	"musiclub/internal/store"
)

// SubmitBallot saves a voter's ballot and guesses for a round. The database
// enforces the voting rules; what's checked here is that the ballot is complete:
// a guess for every song but the voter's own (DESIGN.md §6.1).
func (s *Service) SubmitBallot(ctx context.Context, clubID, roundID, voterID int64, form url.Values) error {
	favID, err := strconv.ParseInt(form.Get("favorite_submission_id"), 10, 64)
	if err != nil {
		return fmt.Errorf("%w: missing favorite", store.ErrInvalidBallot)
	}
	fitID, err := strconv.ParseInt(form.Get("best_fit_submission_id"), 10, 64)
	if err != nil {
		return fmt.Errorf("%w: missing best fit", store.ErrInvalidBallot)
	}
	b := domain.Ballot{
		RoundID:              roundID,
		VoterID:              voterID,
		FavoriteSubmissionID: favID,
		FavoriteComment:      strings.TrimSpace(form.Get("favorite_comment")),
		BestFitSubmissionID:  fitID,
		BestFitComment:       strings.TrimSpace(form.Get("best_fit_comment")),
	}

	subs, err := s.subs.List(ctx, clubID, roundID)
	if err != nil {
		return err
	}
	for _, sub := range subs {
		if sub.PlayerID == voterID {
			continue
		}
		guessedID, err := strconv.ParseInt(form.Get(fmt.Sprintf("guess_%d", sub.ID)), 10, 64)
		if err != nil {
			return fmt.Errorf("%w: missing guess for a song", store.ErrInvalidBallot)
		}
		b.Guesses = append(b.Guesses, domain.Guess{SubmissionID: sub.ID, GuessedPlayerID: guessedID})
	}
	return s.ballots.Create(ctx, clubID, b, s.now())
}

// VoteFinal saves a voter's choice of the song of the season.
func (s *Service) VoteFinal(ctx context.Context, clubID, roundID, voterID int64, form url.Values) error {
	id, err := strconv.ParseInt(form.Get("submission_id"), 10, 64)
	if err != nil {
		return fmt.Errorf("%w: choose a song", store.ErrInvalidBallot)
	}
	return s.finals.Vote(ctx, clubID, roundID, voterID, id, s.now())
}
