package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"time"

	"musiclub/internal/domain"
	"musiclub/internal/linkresolver"
	"musiclub/internal/rounds"
	"musiclub/internal/store"
)

// The stage of a round is what its page shows; the phase and whether it is a
// final decide it. Templates switch on the stage alone.
const (
	stageTheme  = "theme"
	stageSubmit = "submit"
	stageVote   = "vote"
	stageFinal  = "final"
	stageReview = "review"
	stageClosed = "closed"
)

func stageOf(r domain.Round) string {
	switch {
	case r.Phase == domain.PhaseThemePending:
		return stageTheme
	case r.Phase == domain.PhaseSubmitting:
		return stageSubmit
	case r.Phase == domain.PhaseVoting && r.IsFinal:
		return stageFinal
	case r.Phase == domain.PhaseVoting:
		return stageVote
	case r.Phase == domain.PhaseReview:
		return stageReview
	}
	return stageClosed
}

// roundView is a round plus everything its templates need to show it: the
// stage, the wording for it, and what this viewer may do.
type roundView struct {
	domain.Round
	Stage          string // see stageOf
	ViewerIsPicker bool
	CanSetTheme    bool   // the viewer is the picker or an admin
	CanReview      bool   // the viewer is an admin and the round is ready to review
	AdminNext      string // the admin's button to move the round on; empty if there is none
	Summary        string // the round's state in a line, for the club's home page
	Open           bool   // the phase's deadline hasn't passed
	Due            string // the phase's deadline, in the configured zone; empty if it has none
	Left           string // time left until then, e.g. "3 days left"
}

func (s *Server) roundView(ctx context.Context, r domain.Round) roundView {
	v := roundView{Round: r, Stage: stageOf(r)}
	if p := playerFrom(ctx); p != nil {
		v.ViewerIsPicker = p.ID == r.PickerID
		v.CanSetTheme = v.ViewerIsPicker || p.IsAdmin
		v.CanReview = p.IsAdmin && v.Stage == stageReview
	}
	if r.DueAt != nil {
		now := time.Now()
		v.Open = now.Before(*r.DueAt)
		v.Due = r.DueAt.In(s.loc).Format("Mon 2 Jan, 15:04")
		v.Left = countdown(now, *r.DueAt)
	}
	switch v.Stage {
	case stageSubmit:
		v.AdminNext = "Advance to voting"
	case stageVote, stageFinal:
		v.AdminNext = "Advance to review"
	}
	v.Summary = summaryOf(v)
	return v
}

// summaryOf is the round's state as a line for the club's home page. The
// template adds any countdown and the full stop.
func summaryOf(v roundView) string {
	switch v.Stage {
	case stageTheme:
		if v.ViewerIsPicker {
			return "it's your turn to pick the theme"
		}
		return "waiting on " + v.PickerName + " to pick a theme"
	case stageSubmit:
		return v.Theme + ". Submissions are open"
	case stageVote, stageFinal:
		return v.Theme + ". Voting is open"
	case stageReview:
		return v.Theme + ". Voting is closed and results are coming soon"
	}
	return v.Theme
}

// inRound loads the round named in the path for h, or writes a 404 if there
// isn't one.
func (s *Server) inRound(h func(http.ResponseWriter, *http.Request, domain.Round)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		round, err := s.rounds.ByMonth(r.Context(), clubFrom(r.Context()).ID, r.PathValue("month"))
		if errors.Is(err, store.ErrNotFound) {
			s.fail(w, r, http.StatusNotFound, "No such round.")
			return
		}
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		h(w, r, round)
	}
}

// requirePlayer returns the current player, or sends the visitor to say who they are.
func (s *Server) requirePlayer(w http.ResponseWriter, r *http.Request) (*domain.Player, bool) {
	p := playerFrom(r.Context())
	if p == nil {
		http.Redirect(w, r, clubPath(r.Context(), "/whoami"), http.StatusSeeOther)
		return nil, false
	}
	return p, true
}

// songForm is the submission form's fields: what the viewer just posted, if it
// was rejected.
type songForm struct {
	Artist, Title, URL, Note, Answer string
	Bonus                            bool // it is their bonus track
}

func postedSong(r *http.Request) songForm {
	return songForm{
		Artist: r.FormValue("artist"), Title: r.FormValue("title"), URL: r.FormValue("url"), Note: r.FormValue("note"), Answer: r.FormValue("answer"),
		Bonus: r.FormValue("bonus") != "",
	}
}

// songStep is the second step of submitting: choosing a link for the song.
type songStep struct {
	Round   domain.Round
	Form    songForm
	Matches []linkresolver.Match
}

// statusView is the polled "who has submitted / voted" checklist.
type statusView struct {
	ClubSlug string
	Month    string
	Phase    domain.Phase // the phase this checklist was rendered for
	Heading  string
	People   []store.CheckItem // names and ticks, never songs
}

// What the viewer can do in a stage that asks something of the players.
const (
	panelSignIn  = "signin"  // say who they are
	panelForm    = "form"    // submit or vote
	panelDone    = "done"    // nothing more: they have
	panelMissed  = "missed"  // nothing: the deadline has passed
	panelAllOwn  = "all_own" // nothing: every song in the final is theirs
	panelNothing = ""        // nothing: there are no songs to vote on
)

// roundPage is what the round page template renders.
type roundPage struct {
	roundView
	Panel     string              // see the constants above
	Status    *statusView         // submit, vote, final
	Form      songForm            // submit
	Song      domain.Submission   // submit: the viewer's, once they have
	Bonus     *domain.Submission  // submit: the viewer's for the season, once they have played it
	Songs     []domain.Submission // vote
	Players   []domain.Player     // vote: who can be guessed
	Guesses   url.Values          // vote: those made so far
	Finalists []store.Finalist    // final
	Audio     map[int64]bool      // vote, final: the songs that can be played here
}

func (s *Server) handleRound(w http.ResponseWriter, r *http.Request, round domain.Round) {
	if round.Phase == domain.PhaseClosed {
		http.Redirect(w, r, clubPath(r.Context(), "/rounds/"+round.Month+"/results"), http.StatusSeeOther)
		return
	}
	s.renderRound(w, r, http.StatusOK, round, "")
}

func (s *Server) renderRound(w http.ResponseWriter, r *http.Request, status int, round domain.Round, msg string) {
	s.renderRoundForm(w, r, status, round, msg, songForm{})
}

// renderRoundForm renders the round page. The form is what to fill the submission
// form with, to keep what the viewer typed after an error.
func (s *Server) renderRoundForm(w http.ResponseWriter, r *http.Request, status int, round domain.Round, msg string, form songForm) {
	ctx := r.Context()
	view := roundPage{roundView: s.roundView(ctx, round), Form: form}
	if err := s.fillRound(ctx, &view); err != nil {
		s.serverError(w, r, err)
		return
	}
	s.render(w, r, status, "round", page{Title: round.Month, Error: msg, Data: view})
}

// fillRound loads what the round page shows for the round's stage.
func (s *Server) fillRound(ctx context.Context, view *roundPage) (err error) {
	if view.Status, err = s.statusFor(ctx, view.Round); err != nil || view.Status == nil {
		return err
	}
	songs := true
	switch view.Stage {
	case stageVote:
		if err := s.fillBallot(ctx, view); err != nil {
			return err
		}
		songs = len(view.Songs) > 0
	case stageFinal:
		if view.Finalists, err = s.finals.List(ctx, view.ClubID, view.ID); err != nil {
			return err
		}
		songs = len(view.Finalists) > 0
	}

	if view.Audio, err = s.audio.Playable(ctx, view.ID); err != nil {
		return err
	}

	player := playerFrom(ctx)
	view.Panel = panelFor(view, player, songs)
	if view.Stage == stageSubmit && view.Panel == panelDone {
		return s.fillSongs(ctx, view, player.ID)
	}
	return nil
}

// fillSongs loads the songs the viewer has submitted.
func (s *Server) fillSongs(ctx context.Context, view *roundPage, playerID int64) (err error) {
	if !view.Form.Bonus {
		view.Form = songForm{} // a second go at their main song mustn't turn into their bonus track
	}
	if view.Song, err = s.submissions.ByPlayer(ctx, view.ClubID, view.ID, playerID); err != nil {
		return err
	}
	bonus, err := s.submissions.Bonus(ctx, view.ClubID, view.ID, playerID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	view.Bonus = &bonus
	return err
}

// fillBallot loads the songs to vote for and the players to guess.
func (s *Server) fillBallot(ctx context.Context, view *roundPage) (err error) {
	if view.Songs, err = s.submissions.List(ctx, view.ClubID, view.ID); err != nil {
		return err
	}
	view.Players, err = s.submissions.Submitters(ctx, view.ClubID, view.ID)
	return err
}

func panelFor(view *roundPage, player *domain.Player, songs bool) string {
	if player == nil {
		return panelSignIn
	}
	i := slices.IndexFunc(view.Status.People, func(c store.CheckItem) bool { return c.PlayerID == player.ID })
	switch {
	case i >= 0 && view.Status.People[i].Done:
		return panelDone
	case !songs:
		return panelNothing
	case i < 0: // the checklist leaves out only those with nothing to vote for
		return panelAllOwn
	case view.Open:
		return panelForm
	}
	return panelMissed
}

// statusFor builds the checklist for the round's current stage, or nil if the
// stage has none.
func (s *Server) statusFor(ctx context.Context, round domain.Round) (*statusView, error) {
	v := &statusView{ClubSlug: clubFrom(ctx).Slug, Month: round.Month, Phase: round.Phase}
	switch round.Phase {
	case domain.PhaseSubmitting:
		v.Heading = "Who has submitted"
	case domain.PhaseVoting:
		v.Heading = "Who has voted"
	default:
		return nil, nil
	}
	var err error
	v.People, err = s.rounds.Checklist(ctx, round.ClubID, round.ID)
	return v, err
}

// handleRoundStatus serves the polled checklist. If the round has moved on from
// the phase the page was rendered for, it tells HTMX to reload the whole page.
func (s *Server) handleRoundStatus(w http.ResponseWriter, r *http.Request, round domain.Round) {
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

func (s *Server) handleSubmissionSearch(w http.ResponseWriter, r *http.Request, round domain.Round) {
	step := songStep{Round: round, Form: postedSong(r)}
	var err error
	if step.Matches, err = s.roundSvc.SuggestLinks(r.Context(), step.Form.Artist, step.Form.Title); err != nil {
		slog.Error("provider search failed", "error", err)
	}
	s.renderFragment(w, r, http.StatusOK, "submission-candidates", page{Data: step})
}

func (s *Server) handleSubmissionManualURL(w http.ResponseWriter, r *http.Request, round domain.Round) {
	s.renderFragment(w, r, http.StatusOK, "submission-manual-url", page{Data: songStep{Round: round, Form: postedSong(r)}})
}

// handleSubmission saves the current player's song for the round.
func (s *Server) handleSubmission(w http.ResponseWriter, r *http.Request, round domain.Round) {
	ctx := r.Context()
	player, ok := s.requirePlayer(w, r)
	if !ok {
		return
	}

	// A confirmed suggestion arrives as candidate_index plus that candidate's
	// match_<i>_* fields; a pasted link arrives as url.
	form := postedSong(r)
	song := rounds.Song{Artist: form.Artist, Title: form.Title, URL: form.URL, Note: form.Note, Answer: form.Answer, IsBonus: form.Bonus, LinkSource: "manual"}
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

	_, err := s.roundSvc.SubmitSong(ctx, round.ClubID, round.ID, player.ID, song)
	s.finish(w, r, err, "/rounds/"+round.Month, submitRefusals, func(status int, msg string) {
		s.renderRoundForm(w, r, status, round, msg, songForm{Artist: song.Artist, Title: song.Title, URL: song.URL, Note: song.Note, Answer: song.Answer, Bonus: song.IsBonus})
	})
}

// finishRound is finish for a write on the round page.
func (s *Server) finishRound(w http.ResponseWriter, r *http.Request, round domain.Round, err error, rules refusals) {
	s.finish(w, r, err, "/rounds/"+round.Month, rules, func(status int, msg string) { s.renderRound(w, r, status, round, msg) })
}

// handleSetTheme lets the round's picker, or an admin on their behalf, set the
// theme, which opens submissions.
func (s *Server) handleSetTheme(w http.ResponseWriter, r *http.Request, round domain.Round) {
	player, ok := s.requirePlayer(w, r)
	if !ok {
		return
	}
	err := s.roundSvc.SetTheme(r.Context(), round.ClubID, round.ID, player.ID, r.FormValue("theme"), r.FormValue("question"))
	s.finishRound(w, r, round, err, themeRefusals)
}

// handleBallot saves the voter's ballot and guesses, or their vote in a final.
func (s *Server) handleBallot(w http.ResponseWriter, r *http.Request, round domain.Round) {
	player, ok := s.requirePlayer(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		s.serverError(w, r, err)
		return
	}
	submit := s.roundSvc.SubmitBallot
	if round.IsFinal {
		submit = s.roundSvc.VoteFinal
	}
	err := submit(r.Context(), round.ClubID, round.ID, player.ID, r.Form)
	s.finishRound(w, r, round, err, ballotRefusals)
}

// handleBallotGuesses returns the guesses fragment for HTMX.
func (s *Server) handleBallotGuesses(w http.ResponseWriter, r *http.Request, round domain.Round) {
	_ = r.ParseForm()
	view := roundPage{roundView: roundView{Round: round}, Guesses: r.Form}
	if err := s.fillBallot(r.Context(), &view); err != nil {
		s.serverError(w, r, err)
		return
	}
	s.renderFragment(w, r, http.StatusOK, "guesses_fragment", page{Title: round.Month, Data: view})
}
