package web

import (
	"errors"
	"net/http"

	"musiclub/internal/linkresolver"
	"musiclub/internal/rounds"
	"musiclub/internal/store"
)

// refusal says how a refused write is shown: a status and a message. An empty
// message shows the error's own text, for errors written to be read.
type refusal struct {
	errs   []error
	status int
	msg    string
}

func refuse(status int, msg string, errs ...error) refusal {
	return refusal{errs: errs, status: status, msg: msg}
}

// refusals is a list of refusals, checked in order.
type refusals []refusal

// match finds how err should be shown. ok is false for an error not listed,
// which is a server error.
func (rs refusals) match(err error) (status int, msg string, ok bool) {
	for _, rl := range rs {
		for _, e := range rl.errs {
			if errors.Is(err, e) {
				if rl.msg == "" {
					return rl.status, err.Error(), true
				}
				return rl.status, rl.msg, true
			}
		}
	}
	return 0, "", false
}

// finish answers a write that returned err. If it succeeded, the browser goes to
// a path within the club. If rules say how to show the error, show does. Anything
// else is a server error.
func (s *Server) finish(w http.ResponseWriter, r *http.Request, err error, to string, rules refusals, show func(status int, msg string)) {
	if err == nil {
		http.Redirect(w, r, clubPath(r.Context(), to), http.StatusSeeOther)
		return
	}
	if status, msg, ok := rules.match(err); ok {
		show(status, msg)
		return
	}
	s.serverError(w, r, err)
}

// The refusals for each kind of write. Each handler shows what its own
// refusals say, so the same error can read differently on different pages.
var (
	submitRefusals = refusals{
		refuse(http.StatusConflict, "Submissions aren't open for this round.", store.ErrWrongPhase, store.ErrDeadlinePassed),
		refuse(http.StatusConflict, "You have already submitted a song.", store.ErrAlreadySubmitted),
		refuse(http.StatusConflict, "", store.ErrBonusUsed),
		refuse(http.StatusUnprocessableEntity, "",
			rounds.ErrArtistRequired, rounds.ErrTitleRequired, rounds.ErrSongFieldLong, rounds.ErrSongUnreadable,
			rounds.ErrNoteTooLong, rounds.ErrAnswerTooLong, rounds.ErrMatchedLink, linkresolver.ErrURLRequired, linkresolver.ErrURLTooLong,
			linkresolver.ErrURLInvalid),
	}
	themeRefusals = refusals{
		refuse(http.StatusForbidden, "", store.ErrNotPicker),
		refuse(http.StatusConflict, "The theme has already been set.", store.ErrWrongPhase),
		refuse(http.StatusUnprocessableEntity, "", rounds.ErrThemeRequired, rounds.ErrThemeTooLong, rounds.ErrQuestionTooLong),
	}
	ballotRefusals = refusals{
		refuse(http.StatusConflict, "Voting isn't open for this round.", store.ErrWrongPhase, store.ErrDeadlinePassed),
		refuse(http.StatusConflict, "", store.ErrAlreadyVoted),
		refuse(http.StatusUnprocessableEntity, "", store.ErrInvalidBallot),
	}
	startRefusals = refusals{
		refuse(http.StatusUnprocessableEntity, "", rounds.ErrInvalidMonth, store.ErrMonthTaken, store.ErrRoundOpen, store.ErrNoPlayers),
	}
	advanceRefusals = refusals{
		refuse(http.StatusConflict, "This round cannot be advanced.", store.ErrWrongPhase),
	}
	deleteRefusals = refusals{
		refuse(http.StatusNotFound, "Submission not found.", store.ErrNotFound),
		refuse(http.StatusConflict, "Songs can't be deleted once voting is over.", store.ErrWrongPhase),
		refuse(http.StatusConflict, "", store.ErrSubmissionInUse),
	}
	playerRefusals = refusals{
		refuse(http.StatusNotFound, "No such player in this club.", store.ErrNotFound),
		refuse(http.StatusUnprocessableEntity, "", store.ErrPlayerNameRequired, store.ErrPlayerNameTooLong,
			store.ErrPlayerNameTaken, store.ErrLastAdmin),
	}
	reviewRefusals = refusals{
		refuse(http.StatusConflict, "", store.ErrWrongPhase),
		refuse(http.StatusUnprocessableEntity, "", store.ErrNotFound, store.ErrNotAWinner,
			rounds.ErrSongKeyRequired, rounds.ErrQuoteRequired),
	}
	notesRefusals = refusals{
		refuse(http.StatusConflict, "Notes can only be changed before the results are published.", store.ErrWrongPhase),
		refuse(http.StatusUnprocessableEntity, "", rounds.ErrRoundNoteTooLong),
	}
	publishRefusals = refusals{
		refuse(http.StatusConflict, "No quotes have been featured yet. Check 'Publish anyway' to proceed without quotes.", rounds.ErrQuotesNotCurated),
		refuse(http.StatusConflict, "", store.ErrWrongPhase),
	}
)
