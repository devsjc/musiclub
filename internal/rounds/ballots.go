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

// SubmitBallot saves the ballot a voter posted. Guesses are in guess_<submission ID>
// fields. The database enforces the voting rules.
func (s *Service) SubmitBallot(ctx context.Context, clubID, roundID, voterID int64, form url.Values) error {
	favID, err := strconv.ParseInt(form.Get("favorite_submission_id"), 10, 64)
	if err != nil {
		return fmt.Errorf("%w: missing favorite", store.ErrInvalidBallot)
	}
	fitID, err := strconv.ParseInt(form.Get("best_fit_submission_id"), 10, 64)
	if err != nil {
		return fmt.Errorf("%w: missing best fit", store.ErrInvalidBallot)
	}
	guesses := map[int64]int64{}
	for field := range form {
		id, ok := strings.CutPrefix(field, "guess_")
		if !ok {
			continue
		}
		subID, err1 := strconv.ParseInt(id, 10, 64)
		playerID, err2 := strconv.ParseInt(form.Get(field), 10, 64)
		if err1 == nil && err2 == nil { // otherwise it's missing
			guesses[subID] = playerID
		}
	}
	return s.ballots.Create(ctx, clubID, domain.Ballot{
		RoundID:              roundID,
		VoterID:              voterID,
		FavoriteSubmissionID: favID,
		FavoriteComment:      strings.TrimSpace(form.Get("favorite_comment")),
		BestFitSubmissionID:  fitID,
		BestFitComment:       strings.TrimSpace(form.Get("best_fit_comment")),
		Guesses:              guesses,
	}, s.now())
}

// VoteFinal saves a voter's choice of the song of the season.
func (s *Service) VoteFinal(ctx context.Context, clubID, roundID, voterID int64, form url.Values) error {
	id, err := strconv.ParseInt(form.Get("submission_id"), 10, 64)
	if err != nil {
		return fmt.Errorf("%w: choose a song", store.ErrInvalidBallot)
	}
	return s.finals.Vote(ctx, clubID, roundID, voterID, id, s.now())
}
