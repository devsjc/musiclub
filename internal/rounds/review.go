package rounds

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"musiclub/internal/domain"
	"musiclub/internal/store"
)

var (
	ErrQuotesNotCurated = errors.New("no featured quotes selected for winning songs; check confirm to publish anyway")
	ErrSongKeyRequired  = errors.New("song key cannot be empty")
	ErrQuoteRequired    = errors.New("quote cannot be empty")
	ErrRoundNoteTooLong = fmt.Errorf("each note must be at most %d characters", domain.MaxNoteLength)
)

type ReviewData struct {
	Round           domain.Round
	Submissions     []domain.Submission
	Tallies         map[int64]store.Tally // by submission ID
	CandidateQuotes []store.WinningComment
	FeaturedQuotes  []domain.FeaturedQuote
	Finalists       []store.Finalist // for a final, which has none of the rest
}

// Review is everything the admin needs to curate a round before publishing it.
func (s *Service) Review(ctx context.Context, clubID, roundID int64) (ReviewData, error) {
	var d ReviewData
	var err error
	if d.Round, err = s.rounds.Get(ctx, clubID, roundID); err != nil {
		return ReviewData{}, err
	}
	if d.Round.Phase != domain.PhaseReview && d.Round.Phase != domain.PhaseClosed {
		return ReviewData{}, store.ErrWrongPhase
	}
	if d.Round.IsFinal {
		d.Finalists, err = s.finals.List(ctx, clubID, roundID)
		return d, err
	}
	if d.Submissions, err = s.subs.List(ctx, clubID, roundID); err != nil {
		return ReviewData{}, err
	}
	if d.Tallies, err = s.scores.Tallies(ctx, clubID, roundID); err != nil {
		return ReviewData{}, err
	}
	if d.CandidateQuotes, err = s.scores.WinningComments(ctx, clubID, roundID); err != nil {
		return ReviewData{}, err
	}
	if d.FeaturedQuotes, err = s.quotes.List(ctx, clubID, roundID); err != nil {
		return ReviewData{}, err
	}
	return d, nil
}

// SetSongKey merges or splits duplicates. On a closed round it changes the
// scores straight away, since they are derived from the keys.
func (s *Service) SetSongKey(ctx context.Context, clubID, roundID, submissionID int64, key string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return ErrSongKeyRequired
	}
	return s.subs.SetSongKey(ctx, clubID, roundID, submissionID, key)
}

func (s *Service) AddFeaturedQuote(ctx context.Context, clubID, roundID, submissionID int64, category domain.QuoteCategory, ballotID *int64, quote string) error {
	quote = strings.TrimSpace(quote)
	if quote == "" {
		return ErrQuoteRequired
	}
	return s.quotes.Add(ctx, clubID, domain.FeaturedQuote{
		RoundID:      roundID,
		Category:     category,
		SubmissionID: submissionID,
		BallotID:     ballotID,
		Quote:        quote,
	})
}

// SetNotes saves the admin's notes for the results page, one per section in
// domain.NoteSections. A blank note removes it. Only during review.
func (s *Service) SetNotes(ctx context.Context, clubID, roundID int64, notes map[string]string) error {
	clean := make(map[string]string, len(domain.NoteSections))
	for _, section := range domain.NoteSections {
		body := strings.TrimSpace(strings.ReplaceAll(notes[section], "\r\n", "\n"))
		if utf8.RuneCountInString(body) > domain.MaxNoteLength {
			return ErrRoundNoteTooLong
		}
		clean[section] = body
	}
	return s.notes.Save(ctx, clubID, roundID, clean)
}

// Publish closes the round. Unless forced, it refuses if there are winners but
// no featured quotes (DESIGN.md §10).
func (s *Service) Publish(ctx context.Context, clubID, roundID int64, force bool) error {
	if !force {
		missing, err := s.quotes.Missing(ctx, clubID, roundID)
		if err != nil {
			return err
		}
		if missing {
			return ErrQuotesNotCurated
		}
	}
	return s.rounds.Publish(ctx, clubID, roundID, s.now())
}
