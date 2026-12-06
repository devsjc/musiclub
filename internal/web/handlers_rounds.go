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

// deadlineLayout is how deadlines are shown, in the configured zone.
const deadlineLayout = "Mon 2 Jan, 15:04"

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
	Stage          string        // see stageOf
	Picker         domain.Player // zero for a final
	ViewerIsPicker bool
	CanSetTheme    bool   // the viewer is the picker or an admin
	CanReview      bool   // the viewer is an admin and the round is ready to review
	AdminNext      string // the admin's button to move the round on; empty if there is none
	Summary        string // the round's state in a line, for the club's home page
	SubmissionsDue string // formatted in the configured zone; empty until set
	Left           string // time left in the current phase, e.g. "3 days left"; empty if it has no deadline
}

func (s *Server) roundView(ctx context.Context, r domain.Round) (roundView, error) {
	v := roundView{Round: r, Stage: stageOf(r)}
	if !r.IsFinal {
		picker, err := s.players.Get(ctx, r.ClubID, r.PickerID)
		if err != nil {
			return roundView{}, err
		}
		v.Picker = picker
	}
	if p := playerFrom(ctx); p != nil {
		v.ViewerIsPicker = p.ID == r.PickerID
		v.CanSetTheme = v.ViewerIsPicker || p.IsAdmin
		v.CanReview = p.IsAdmin && v.Stage == stageReview
	}
	if r.SubmissionsDueAt != nil {
		v.SubmissionsDue = r.SubmissionsDueAt.In(s.loc).Format(deadlineLayout)
	}
	switch {
	case r.Phase == domain.PhaseSubmitting && r.SubmissionsDueAt != nil:
		v.Left = countdown(time.Now(), *r.SubmissionsDueAt)
	case r.Phase == domain.PhaseVoting && r.VotingDueAt != nil:
		v.Left = countdown(time.Now(), *r.VotingDueAt)
	}
	v.Summary = summaryOf(v)
	switch v.Stage {
	case stageSubmit:
		v.AdminNext = "Advance to voting"
	case stageVote, stageFinal:
		v.AdminNext = "Advance to review"
	}
	return v, nil
}

// summaryOf is the round's state as a line for the club's home page. The
// template adds any countdown and the full stop.
func summaryOf(v roundView) string {
	switch v.Stage {
	case stageTheme:
		if v.ViewerIsPicker {
			return "it's your turn to pick the theme"
		}
		return "waiting on " + v.Picker.Name + " to pick a theme"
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

// songForm is the submission form's fields: the viewer's saved song, or what
// they just posted if it was rejected.
type songForm struct {
	Artist, Title, URL, Note string
	Saved                    bool // the viewer has a song in this round
}

// statusView is the polled "who has submitted / voted" checklist.
type statusView struct {
	ClubSlug string
	Month    string
	Phase    domain.Phase // the phase this checklist was rendered for
	Heading  string
	People   []store.CheckItem // names and ticks, never songs
}

// ballotView holds the data for the voting stage's form.
type ballotView struct {
	Submissions []domain.Submission
	Players     []domain.Player // submitters who can be guessed
	Ballot      *domain.Ballot  // nil if the viewer hasn't voted yet
	VotingOpen  bool            // false if the deadline passed
	VotingDue   string
	Panel       string // what the viewer sees: signin, cast, form, missed, or empty for nothing to vote on
}

// finalView holds the data for voting in a final.
type finalView struct {
	Finalists  []store.Finalist
	CanVote    bool // some finalist isn't the viewer's own song
	Voted      bool
	VotingOpen bool // false if the deadline passed
	VotingDue  string
	Panel      string // what the viewer sees: signin, cast, form, own (all theirs) or empty
}

// roundPage is what the round page template renders.
type roundPage struct {
	roundView
	Form       songForm
	SongPanel  string // what the viewer sees of their song: signin, form, saved or missed
	SubmitOpen bool   // the submitting phase is still within its deadline
	Status     *statusView
	BallotView *ballotView
	FinalView  *finalView
	Guesses    url.Values
}

func (s *Server) handleRound(w http.ResponseWriter, r *http.Request, round domain.Round) {
	if round.Phase == domain.PhaseClosed {
		http.Redirect(w, r, clubPath(r.Context(), "/rounds/"+round.Month+"/results"), http.StatusSeeOther)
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
	if err := s.fillRound(ctx, &view, round, playerFrom(ctx), form); err != nil {
		s.serverError(w, r, err)
		return
	}
	s.render(w, r, status, "round", page{Title: round.Month, Error: msg, Data: view})
}

// fillRound loads what the round page shows for the round's stage.
func (s *Server) fillRound(ctx context.Context, view *roundPage, round domain.Round, player *domain.Player, form *songForm) (err error) {
	switch view.Stage {
	case stageSubmit:
		view.SubmitOpen = round.SubmissionsDueAt != nil && time.Now().Before(*round.SubmissionsDueAt)
		err = s.fillSong(ctx, view, round, player, form)
	case stageFinal:
		view.FinalView, err = s.finalView(ctx, round, player)
	case stageVote:
		view.BallotView, err = s.ballotView(ctx, round, player)
	}
	if err != nil {
		return err
	}
	switch view.Stage {
	case stageSubmit, stageVote, stageFinal:
		view.Status, err = s.statusFor(ctx, round)
	}
	return err
}

// fillSong works out the viewer's song and which of the submission panels to show.
func (s *Server) fillSong(ctx context.Context, view *roundPage, round domain.Round, player *domain.Player, form *songForm) error {
	if player == nil {
		view.SongPanel = "signin"
		return nil
	}
	saved, err := s.submissions.ByPlayer(ctx, round.ClubID, round.ID, player.ID)
	switch {
	case err == nil:
		view.Form = songForm{Artist: saved.Artist, Title: saved.Title, URL: saved.URL, Note: saved.Note, Saved: true}
	case !errors.Is(err, store.ErrNotFound):
		return err
	}
	if form != nil {
		form.Saved = view.Form.Saved
		view.Form = *form
	}
	switch {
	case view.SubmitOpen && !view.Form.Saved:
		view.SongPanel = "form"
	case view.Form.Saved:
		view.SongPanel = "saved"
	default:
		view.SongPanel = "missed"
	}
	return nil
}

// ballotView builds the voting stage's data for the viewer.
func (s *Server) ballotView(ctx context.Context, round domain.Round, player *domain.Player) (*ballotView, error) {
	bv := &ballotView{VotingOpen: round.VotingDueAt != nil && time.Now().Before(*round.VotingDueAt)}
	if round.VotingDueAt != nil {
		bv.VotingDue = round.VotingDueAt.In(s.loc).Format(deadlineLayout)
	}
	var err error
	if bv.Submissions, err = s.submissions.List(ctx, round.ClubID, round.ID); err != nil {
		return nil, err
	}
	players, err := s.players.List(ctx, round.ClubID)
	if err != nil {
		return nil, err
	}
	done, err := s.submissions.Submitters(ctx, round.ClubID, round.ID)
	if err != nil {
		return nil, err
	}
	for _, p := range players {
		if done[p.ID] {
			bv.Players = append(bv.Players, p)
		}
	}
	if player == nil {
		bv.Panel = "signin"
		return bv, nil
	}
	b, err := s.ballots.ByVoter(ctx, round.ClubID, round.ID, player.ID)
	switch {
	case err == nil:
		bv.Ballot = &b
	case !errors.Is(err, store.ErrNotFound):
		return nil, err
	}
	switch {
	case len(bv.Submissions) == 0:
		bv.Panel = ""
	case bv.Ballot != nil:
		bv.Panel = "cast"
	case bv.VotingOpen:
		bv.Panel = "form"
	default:
		bv.Panel = "missed"
	}
	return bv, nil
}

// finalView builds the voting part of a final's page for the viewer.
func (s *Server) finalView(ctx context.Context, round domain.Round, player *domain.Player) (*finalView, error) {
	v := &finalView{
		VotingOpen: time.Now().Before(*round.VotingDueAt),
		VotingDue:  round.VotingDueAt.In(s.loc).Format(deadlineLayout),
	}
	var err error
	if v.Finalists, err = s.finals.List(ctx, round.ClubID, round.ID); err != nil {
		return nil, err
	}
	if player == nil {
		v.Panel = "signin"
		return v, nil
	}
	for _, f := range v.Finalists {
		v.CanVote = v.CanVote || f.PlayerID != player.ID
	}
	if v.Voted, err = s.finals.HasVoted(ctx, round.ClubID, round.ID, player.ID); err != nil {
		return nil, err
	}
	switch {
	case v.Voted:
		v.Panel = "cast"
	case v.VotingOpen && v.CanVote:
		v.Panel = "form"
	case v.VotingOpen && len(v.Finalists) > 0:
		v.Panel = "own"
	}
	return v, nil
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
	ctx := r.Context()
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

func (s *Server) handleSubmissionManualURL(w http.ResponseWriter, r *http.Request, round domain.Round) {
	data := struct {
		ClubSlug string
		Round    domain.Round
		Artist   string
		Title    string
		Note     string
	}{ClubSlug: clubFrom(r.Context()).Slug, Round: round, Artist: r.FormValue("artist"), Title: r.FormValue("title"), Note: r.FormValue("note")}

	s.renderFragment(w, r, http.StatusOK, "submission-manual-url", page{Data: data})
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

	_, err := s.roundSvc.SubmitSong(ctx, round.ClubID, round.ID, player.ID, song)
	if err == nil {
		http.Redirect(w, r, clubPath(ctx, "/rounds/"+round.Month), http.StatusSeeOther)
		return
	}
	if status, msg, ok := submitRefusals.match(err); ok {
		s.renderRound(w, r, status, round, msg)
		return
	}
	if status, msg, ok := songRefusals.match(err); ok {
		form := songForm{Artist: song.Artist, Title: song.Title, URL: song.URL, Note: song.Note}
		s.renderRoundForm(w, r, status, round, msg, &form)
		return
	}
	s.serverError(w, r, err)
}

// handleSetTheme lets the round's picker, or an admin on their behalf, set the
// theme, which opens submissions.
func (s *Server) handleSetTheme(w http.ResponseWriter, r *http.Request, round domain.Round) {
	ctx := r.Context()
	player, ok := s.requirePlayer(w, r)
	if !ok {
		return
	}

	err := s.roundSvc.SetTheme(ctx, round.ClubID, round.ID, player.ID, r.FormValue("theme"))
	if err == nil {
		http.Redirect(w, r, clubPath(ctx, "/rounds/"+round.Month), http.StatusSeeOther)
		return
	}
	if errors.Is(err, store.ErrNotPicker) {
		s.fail(w, r, http.StatusForbidden, err.Error())
		return
	}
	if status, msg, ok := themeRefusals.match(err); ok {
		s.renderRound(w, r, status, round, msg)
		return
	}
	s.serverError(w, r, err)
}

// handleBallot saves the voter's ballot and guesses, or their vote in a final.
func (s *Server) handleBallot(w http.ResponseWriter, r *http.Request, round domain.Round) {
	ctx := r.Context()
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
	err := submit(ctx, round.ClubID, round.ID, player.ID, r.Form)
	if err == nil {
		http.Redirect(w, r, clubPath(ctx, "/rounds/"+round.Month), http.StatusSeeOther)
		return
	}
	if status, msg, ok := ballotRefusals.match(err); ok {
		s.renderRound(w, r, status, round, msg)
		return
	}
	s.serverError(w, r, err)
}

// handleBallotGuesses returns the guesses fragment for HTMX.
func (s *Server) handleBallotGuesses(w http.ResponseWriter, r *http.Request, round domain.Round) {
	ctx := r.Context()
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
	s.renderFragment(w, r, http.StatusOK, "guesses_fragment", page{Title: round.Month, Data: view})
}
