package rounds

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"musiclub/internal/domain"
	"musiclub/internal/store"
)

// maxComment is the longest comment on a favourite or best-fit song (the database also enforces it).
const maxComment = 1000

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
	favComment, fitComment := strings.TrimSpace(form.Get("favorite_comment")), strings.TrimSpace(form.Get("best_fit_comment"))
	if utf8.RuneCountInString(favComment) > maxComment || utf8.RuneCountInString(fitComment) > maxComment {
		return fmt.Errorf("%w: comments must be at most %d characters", store.ErrInvalidBallot, maxComment)
	}
	return s.ballots.Create(ctx, clubID, domain.Ballot{
		RoundID:              roundID,
		VoterID:              voterID,
		FavoriteSubmissionID: favID,
		FavoriteComment:      favComment,
		BestFitSubmissionID:  fitID,
		BestFitComment:       fitComment,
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
