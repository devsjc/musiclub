package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"musiclub/internal/domain"
	"musiclub/internal/linkresolver"
	"musiclub/internal/rounds"
	"musiclub/internal/store"
)

// roundView is a round plus what its templates need to know about it.
type roundView struct {
	domain.Round
	Picker         domain.Player
	ViewerIsPicker bool
	SubmissionsDue string // formatted in the configured zone; empty until set
	Left           string // time left in the current phase, e.g. "3 days left"; empty if it has no deadline
}

func (s *Server) roundView(ctx context.Context, r domain.Round) (roundView, error) {
	picker, err := s.players.Get(ctx, r.ClubID, r.PickerID)
	if err != nil {
		return roundView{}, err
	}
	v := roundView{Round: r, Picker: picker}
	if p := playerFrom(ctx); p != nil {
		v.ViewerIsPicker = p.ID == r.PickerID
	}
	if r.SubmissionsDueAt != nil {
		v.SubmissionsDue = r.SubmissionsDueAt.In(s.loc).Format("Mon 2 Jan, 15:04")
	}
	switch {
	case r.Phase == domain.PhaseSubmitting && r.SubmissionsDueAt != nil:
		v.Left = countdown(time.Now(), *r.SubmissionsDueAt)
	case r.Phase == domain.PhaseVoting && r.VotingDueAt != nil:
		v.Left = countdown(time.Now(), *r.VotingDueAt)
	}
	return v, nil
}

// roundByMonth loads the round named in the path, writing a 404 if there isn't one.
func (s *Server) roundByMonth(w http.ResponseWriter, r *http.Request) (domain.Round, bool) {
	round, err := s.rounds.ByMonth(r.Context(), clubFrom(r.Context()).ID, r.PathValue("month"))
	if errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, http.StatusNotFound, "No such round.")
		return domain.Round{}, false
	}
	if err != nil {
		s.serverError(w, r, err)
		return domain.Round{}, false
	}
	return round, true
}

// songForm is the submission form's fields: the viewer's saved song, or what
// they just posted if it was rejected.
type songForm struct {
	Artist, Title, URL, Note string
	Saved                    bool // the viewer has a song in this round
}

// submitter is one line of the "who has submitted" checklist: a name and a tick, never the song.
type submitter struct {
	ID        int64
	Name      string
	Done      bool // has acted in the phase the checklist is for
	Submitted bool
	Voted     bool
}

// statusView is the polled "who has submitted / voted" checklist.
type statusView struct {
	ClubSlug string
	Month    string
	Phase    domain.Phase // the phase this checklist was rendered for
	Heading  string
	People   []submitter
	ViewerID int64 // 0 for anonymous visitors
	PickerID int64
	// Mine is the viewer's own tab in the jukebox view. It is only set on the
	// full page; the polled fragment leaves it nil and keeps the tab already shown.
	Mine *mySong
}

// mySong is what the viewer's own tab shows in the jukebox view.
type mySong struct {
	Artist, Title string
	Editable      bool // the tab holds the submission form's artist and title fields
}

// ballotView holds the data for the voting phase form.
type ballotView struct {
	Submissions []domain.Submission
	Players     []domain.Player // submitters who can be guessed
	Ballot      *domain.Ballot  // nil if the viewer hasn't voted yet
	VotingOpen  bool            // false if the deadline passed
	VotingDue   string
}

// roundPage is what the round page template renders.
type roundPage struct {
	roundView
	Form       songForm
	SubmitOpen bool        // the submitting phase is still within its deadline
	Status     *statusView // checklist for the submitting and voting phases
	Cabinet    *statusView // everyone's progress in any phase, for the jukebox view
	BallotView *ballotView
	Guesses    url.Values
}

func (s *Server) handleRound(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	round, ok := s.roundByMonth(w, r)
	if !ok {
		return
	}
	if round.Phase == domain.PhaseClosed {
		http.Redirect(w, r, clubPath(ctx, "/rounds/"+round.Month+"/results"), http.StatusSeeOther)
		return
	}
	s.renderRound(w, r, http.StatusOK, round, "")
}

func (s *Server) renderRound(w http.ResponseWriter, r *http.Request, status int, round domain.Round, msg string) {
	s.renderRoundForm(w, r, status, round, msg, nil)
}

// renderRoundForm renders the round page; a non-nil form replaces the viewer's
// saved song in the submission form (used to keep what they typed after an error).
func (s *Server) renderRoundForm(w http.ResponseWriter, r *http.Request, status int, round domain.Round, msg string, form *songForm) {
	ctx := r.Context()
	v, err := s.roundView(ctx, round)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	view := roundPage{roundView: v}

	if round.Phase == domain.PhaseSubmitting {
		view.SubmitOpen = round.SubmissionsDueAt != nil && time.Now().Before(*round.SubmissionsDueAt)
		if view.Status, err = s.statusFor(ctx, round); err != nil {
			s.serverError(w, r, err)
			return
		}
		if player := playerFrom(ctx); player != nil {
			saved, err := s.submissions.ByPlayer(ctx, round.ClubID, round.ID, player.ID)
			switch {
			case err == nil:
				view.Form = songForm{Artist: saved.Artist, Title: saved.Title, URL: saved.URL, Note: saved.Note, Saved: true}
			case !errors.Is(err, store.ErrNotFound):
				s.serverError(w, r, err)
				return
			}
		}
		if form != nil {
			form.Saved = view.Form.Saved
			view.Form = *form
		}
	} else if round.Phase == domain.PhaseVoting {
		bv := &ballotView{
			VotingOpen: round.VotingDueAt != nil && time.Now().Before(*round.VotingDueAt),
		}
		if round.VotingDueAt != nil {
			bv.VotingDue = round.VotingDueAt.In(s.loc).Format("Mon 2 Jan, 15:04")
		}
		subs, err := s.submissions.List(ctx, round.ClubID, round.ID)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		bv.Submissions = subs

		players, err := s.players.List(ctx, round.ClubID)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		done, err := s.submissions.Submitters(ctx, round.ClubID, round.ID)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		for _, p := range players {
			if done[p.ID] {
				bv.Players = append(bv.Players, p)
			}
		}

		if view.Status, err = s.statusFor(ctx, round); err != nil {
			s.serverError(w, r, err)
			return
		}

		if player := playerFrom(ctx); player != nil {
			b, err := s.ballots.ByVoter(ctx, round.ClubID, round.ID, player.ID)
			if err == nil {
				bv.Ballot = &b
			} else if !errors.Is(err, store.ErrNotFound) {
				s.serverError(w, r, err)
				return
			}
		}
		view.BallotView = bv
	}

	if view.Cabinet = view.Status; view.Cabinet == nil {
		if view.Cabinet, err = s.progressFor(ctx, round); err != nil {
			s.serverError(w, r, err)
			return
		}
	}
	if view.Cabinet.Mine, err = s.mySong(ctx, round, view); err != nil {
		s.serverError(w, r, err)
		return
	}
	s.render(w, r, status, "round", page{Title: round.Month, Error: msg, Data: view})
}

// mySong is the viewer's own tab: the submission form while they can still
// submit, then their song. Nil if they have no song to show.
func (s *Server) mySong(ctx context.Context, round domain.Round, view roundPage) (*mySong, error) {
	player := playerFrom(ctx)
	switch {
	case player == nil, round.Phase == domain.PhaseThemePending:
		return nil, nil
	case round.Phase == domain.PhaseSubmitting:
		if !view.Form.Saved && !view.SubmitOpen {
			return nil, nil
		}
		return &mySong{Artist: view.Form.Artist, Title: view.Form.Title, Editable: !view.Form.Saved}, nil
	}
	saved, err := s.submissions.ByPlayer(ctx, round.ClubID, round.ID, player.ID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &mySong{Artist: saved.Artist, Title: saved.Title}, nil
}

// statusFor builds the checklist for the round's current phase, or nil if the
// phase has none.
func (s *Server) statusFor(ctx context.Context, round domain.Round) (*statusView, error) {
	if round.Phase != domain.PhaseSubmitting && round.Phase != domain.PhaseVoting {
		return nil, nil
	}
	return s.progressFor(ctx, round)
}

// progressFor lists every active player in the club, and anyone else who has
// taken part, with whether they have submitted and voted. Done ticks the action
// for the round's phase: voting in the voting phase, otherwise submitting.
func (s *Server) progressFor(ctx context.Context, round domain.Round) (*statusView, error) {
	v := &statusView{ClubSlug: clubFrom(ctx).Slug, Month: round.Month, Phase: round.Phase, PickerID: round.PickerID}
	if p := playerFrom(ctx); p != nil {
		v.ViewerID = p.ID
	}
	switch round.Phase {
	case domain.PhaseSubmitting:
		v.Heading = "Who has submitted"
	case domain.PhaseVoting:
		v.Heading = "Who has voted"
	}

	players, err := s.players.List(ctx, round.ClubID)
	if err != nil {
		return nil, err
	}
	submitted, err := s.submissions.Submitters(ctx, round.ClubID, round.ID)
	if err != nil {
		return nil, err
	}
	voted, err := s.ballots.Voters(ctx, round.ClubID, round.ID)
	if err != nil {
		return nil, err
	}
	for _, p := range players {
		done := submitted[p.ID]
		if round.Phase == domain.PhaseVoting {
			done = voted[p.ID]
		}
		if p.Active || done {
			v.People = append(v.People, submitter{ID: p.ID, Name: p.Name, Done: done, Submitted: submitted[p.ID], Voted: voted[p.ID]})
		}
	}
	return v, nil
}

// handleRoundStatus serves the polled checklist. If the round has moved on from
// the phase the page was rendered for, it tells HTMX to reload the whole page.
func (s *Server) handleRoundStatus(w http.ResponseWriter, r *http.Request) {
	round, ok := s.roundByMonth(w, r)
	if !ok {
		return
	}
	status, err := s.statusFor(r.Context(), round)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if status == nil || string(round.Phase) != r.URL.Query().Get("phase") {
		w.Header().Set("HX-Refresh", "true")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	s.renderFragment(w, r, http.StatusOK, "status", page{Data: status})
}

func (s *Server) handleSubmissionSearch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	round, ok := s.roundByMonth(w, r)
	if !ok {
		return
	}

	club := clubFrom(ctx)

	artist := r.FormValue("artist")
	title := r.FormValue("title")
	note := r.FormValue("note")

	matches, err := s.roundSvc.SuggestLinks(ctx, artist, title)
	if err != nil {
		slog.Error("provider search failed", "error", err)
	}

	data := struct {
		ClubSlug string
		Round    domain.Round
		Artist   string
		Title    string
		Note     string
		Matches  []linkresolver.Match
	}{ClubSlug: club.Slug, Round: round, Artist: artist, Title: title, Note: note, Matches: matches}

	s.renderFragment(w, r, http.StatusOK, "submission-candidates", page{Data: data})
}

func (s *Server) handleSubmissionManualURL(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	round, ok := s.roundByMonth(w, r)
	if !ok {
		return
	}
	club := clubFrom(ctx)

	artist := r.FormValue("artist")
	title := r.FormValue("title")
	note := r.FormValue("note")

	data := struct {
		ClubSlug string
		Round    domain.Round
		Artist   string
		Title    string
		Note     string
	}{ClubSlug: club.Slug, Round: round, Artist: artist, Title: title, Note: note}

	s.renderFragment(w, r, http.StatusOK, "submission-manual-url", page{Data: data})
}

// handleSubmission saves the current player's song for the round.
func (s *Server) handleSubmission(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	player := playerFrom(ctx)
	if player == nil {
		http.Redirect(w, r, clubPath(ctx, "/whoami"), http.StatusSeeOther)
		return
	}
	round, ok := s.roundByMonth(w, r)
	if !ok {
		return
	}

	// A confirmed suggestion arrives as candidate_index plus that candidate's
	// match_<i>_* fields; a pasted link arrives as url.
	song := rounds.Song{
		Artist:     r.FormValue("artist"),
		Title:      r.FormValue("title"),
		URL:        r.FormValue("url"),
		Note:       r.FormValue("note"),
		LinkSource: "manual",
	}
	if r.FormValue("link_source") == "matched" {
		prefix := "match_" + r.FormValue("candidate_index") + "_"
		song.LinkSource = "matched"
		song.URL = r.FormValue(prefix + "url")
		song.ExternalID = r.FormValue(prefix + "extid")
		// The service's artist and title replace what was typed (DESIGN.md §5.3).
		if v := r.FormValue(prefix + "artist"); v != "" {
			song.Artist = v
		}
		if v := r.FormValue(prefix + "title"); v != "" {
			song.Title = v
		}
	}

	form := songForm{Artist: song.Artist, Title: song.Title, URL: song.URL, Note: song.Note}

	_, err := s.roundSvc.SubmitSong(ctx, round.ClubID, round.ID, player.ID, song)
	switch {
	case err == nil:
		http.Redirect(w, r, clubPath(ctx, "/rounds/"+round.Month), http.StatusSeeOther)
	case errors.Is(err, store.ErrWrongPhase), errors.Is(err, store.ErrDeadlinePassed):
		s.renderRound(w, r, http.StatusConflict, round, "Submissions aren't open for this round.")
	case errors.Is(err, store.ErrAlreadySubmitted):
		s.renderRound(w, r, http.StatusConflict, round, "You have already submitted a song.")
	case errors.Is(err, rounds.ErrArtistRequired),
		errors.Is(err, rounds.ErrTitleRequired),
		errors.Is(err, rounds.ErrSongFieldLong),
		errors.Is(err, rounds.ErrSongUnreadable),
		errors.Is(err, rounds.ErrNoteTooLong),
		errors.Is(err, rounds.ErrMatchedLink),
		errors.Is(err, linkresolver.ErrURLRequired),
		errors.Is(err, linkresolver.ErrURLTooLong),
		errors.Is(err, linkresolver.ErrURLInvalid):
		s.renderRoundForm(w, r, http.StatusUnprocessableEntity, round, err.Error(), &form)
	default:
		s.serverError(w, r, err)
	}
}

// handleSetTheme lets the round's picker set the theme, which opens submissions.
func (s *Server) handleSetTheme(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	player := playerFrom(ctx)
	if player == nil {
		http.Redirect(w, r, clubPath(ctx, "/whoami"), http.StatusSeeOther)
		return
	}
	round, ok := s.roundByMonth(w, r)
	if !ok {
		return
	}

	err := s.roundSvc.SetTheme(ctx, round.ClubID, round.ID, player.ID, r.FormValue("theme"))
	switch {
	case err == nil:
		http.Redirect(w, r, clubPath(ctx, "/rounds/"+round.Month), http.StatusSeeOther)
	case errors.Is(err, store.ErrNotPicker):
		s.fail(w, r, http.StatusForbidden, err.Error())
	case errors.Is(err, store.ErrWrongPhase):
		s.renderRound(w, r, http.StatusConflict, round, "The theme has already been set.")
	case errors.Is(err, rounds.ErrThemeRequired),
		errors.Is(err, rounds.ErrThemeTooLong):
		s.renderRound(w, r, http.StatusUnprocessableEntity, round, err.Error())
	default:
		s.serverError(w, r, err)
	}
}

// handleBallot saves the voter's ballot and guesses.
func (s *Server) handleBallot(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	player := playerFrom(ctx)
	if player == nil {
		http.Redirect(w, r, clubPath(ctx, "/whoami"), http.StatusSeeOther)
		return
	}
	round, ok := s.roundByMonth(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		s.serverError(w, r, err)
		return
	}

	// Create domain.Ballot from form
	// We'll let a new rounds.Service method handle the business logic
	err := s.roundSvc.SubmitBallot(ctx, round.ClubID, round.ID, player.ID, r.Form)
	switch {
	case err == nil:
		http.Redirect(w, r, clubPath(ctx, "/rounds/"+round.Month), http.StatusSeeOther)
	case errors.Is(err, store.ErrWrongPhase), errors.Is(err, store.ErrDeadlinePassed):
		s.renderRound(w, r, http.StatusConflict, round, "Voting isn't open for this round.")
	case errors.Is(err, store.ErrAlreadyVoted):
		s.renderRound(w, r, http.StatusConflict, round, err.Error())
	default:
		// For other validation errors, show them on the form
		if errors.Is(err, rounds.ErrInvalidBallot) {
			s.renderRound(w, r, http.StatusUnprocessableEntity, round, err.Error())
		} else {
			s.serverError(w, r, err)
		}
	}
}

// handleBallotGuesses returns the guesses fragment for HTMX.
func (s *Server) handleBallotGuesses(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	round, ok := s.roundByMonth(w, r)
	if !ok {
		return
	}

	subs, err := s.submissions.List(ctx, round.ClubID, round.ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	players, err := s.players.List(ctx, round.ClubID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	done, err := s.submissions.Submitters(ctx, round.ClubID, round.ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	var guessPlayers []domain.Player
	for _, p := range players {
		if done[p.ID] {
			guessPlayers = append(guessPlayers, p)
		}
	}

	_ = r.ParseForm()
	view := roundPage{
		roundView:  roundView{Round: round},
		BallotView: &ballotView{Submissions: subs, Players: guessPlayers},
		Guesses:    r.Form,
	}

	s.renderFragment(w, r, http.StatusOK, "guesses_fragment", page{
		Title: round.Month,
		Data:  view,
	})
}
