// Package web holds the HTTP server: mux, middleware and handlers.
package web

import (
	"database/sql"
	"html/template"
	"net/http"
	"time"

	"musiclub/internal/linkresolver"
	"musiclub/internal/rounds"
	"musiclub/internal/stats"
	"musiclub/internal/store"
	"musiclub/static"
)

type Server struct {
	db          *sql.DB
	clubs       *store.Clubs
	players     *store.Players
	rounds      *store.Rounds
	submissions *store.Submissions
	quotes      *store.Quotes
	finals      *store.Finals
	media       *store.Media
	roundSvc    *rounds.Service
	stats       *stats.Store
	loc         *time.Location // zone for showing deadlines and choosing the default month
	audioDir    string         // where downloaded audio is; empty: no playback
	sessions    sessions
	views       map[string]*template.Template
	mux         *http.ServeMux
}

// Option configures optional parts of a Server.
type Option func(*Server)

// WithAudioDir turns on playback of downloaded audio (DESIGN.md §5.6): songs can
// be played from dir during voting, and admins get the download status and retry
// controls. Without it none of that is shown.
func WithAudioDir(dir string) Option { return func(s *Server) { s.audioDir = dir } }

func NewServer(db *sql.DB, cookieSecret string, loc *time.Location, resolver *linkresolver.Resolver, opts ...Option) *Server {
	s := &Server{
		db:          db,
		clubs:       store.NewClubs(db),
		players:     store.NewPlayers(db),
		rounds:      store.NewRounds(db),
		submissions: store.NewSubmissions(db),
		quotes:      store.NewQuotes(db),
		finals:      store.NewFinals(db),
		media:       store.NewMedia(db),
		roundSvc:    rounds.New(db, resolver),
		stats:       stats.NewStore(db),
		loc:         loc,
		sessions:    sessions{secret: []byte(cookieSecret)},
		views:       parseViews(),
		mux:         http.NewServeMux(),
	}

	s.mux.HandleFunc("GET /healthz", s.handleHealthz)
	s.mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static.FS)))

	// Nothing may list the clubs: knowing a club's slug is what lets you in.
	s.mux.Handle("GET /c/{club}", s.clubRoute(s.handleClubHome))
	s.mux.Handle("GET /c/{club}/whoami", s.clubRoute(s.handleWhoami))
	s.mux.Handle("POST /c/{club}/whoami", s.clubRoute(s.handleSetWhoami))

	s.mux.Handle("GET /c/{club}/rounds/{month}", s.clubRoute(s.inRound(s.handleRound)))
	s.mux.Handle("GET /c/{club}/rounds/{month}/results", s.clubRoute(s.handleRoundResults))
	s.mux.Handle("GET /c/{club}/rounds/{month}/status", s.clubRoute(s.inRound(s.handleRoundStatus)))
	s.mux.Handle("GET /c/{club}/stats", s.clubRoute(s.handleClubStats))
	s.mux.Handle("GET /c/{club}/stats/players/{id}", s.clubRoute(s.handlePlayerStats))
	s.mux.Handle("GET /c/{club}/rounds/{month}/ballot-guesses", s.clubRoute(s.inRound(s.handleBallotGuesses)))
	s.mux.Handle("POST /c/{club}/rounds/{month}/theme", s.clubRoute(s.inRound(s.handleSetTheme)))
	s.mux.Handle("POST /c/{club}/rounds/{month}/submission/search", s.clubRoute(s.inRound(s.handleSubmissionSearch)))
	s.mux.Handle("GET /c/{club}/rounds/{month}/submission/manual-url", s.clubRoute(s.inRound(s.handleSubmissionManualURL)))
	s.mux.Handle("POST /c/{club}/rounds/{month}/submission", s.clubRoute(s.inRound(s.handleSubmission)))
	s.mux.Handle("POST /c/{club}/rounds/{month}/ballot", s.clubRoute(s.inRound(s.handleBallot)))
	s.mux.Handle("GET /c/{club}/rounds/{month}/submissions/{id}/audio", s.clubRoute(s.inRound(s.handleSubmissionAudio)))

	s.mux.Handle("GET /c/{club}/admin", s.adminRoute(s.handleAdmin))
	s.mux.Handle("POST /c/{club}/admin/players", s.adminRoute(s.handleAdminPlayers))
	s.mux.Handle("POST /c/{club}/admin/rounds", s.adminRoute(s.handleAdminStartRound))
	s.mux.Handle("POST /c/{club}/admin/rounds/{month}/advance", s.adminRoute(s.inRound(s.handleAdminAdvanceRound)))
	s.mux.Handle("POST /c/{club}/admin/rounds/{month}/submissions/{id}/delete", s.adminRoute(s.inRound(s.handleAdminDeleteSubmission)))
	s.mux.Handle("GET /c/{club}/admin/rounds/{month}/review", s.adminRoute(s.inRound(s.handleAdminReview)))
	s.mux.Handle("POST /c/{club}/admin/rounds/{month}/song-keys", s.adminRoute(s.inRound(s.handleAdminSongKeys)))
	s.mux.Handle("POST /c/{club}/admin/rounds/{month}/quotes", s.adminRoute(s.inRound(s.handleAdminQuotes)))
	s.mux.Handle("POST /c/{club}/admin/rounds/{month}/publish", s.adminRoute(s.inRound(s.handleAdminPublish)))
	s.mux.Handle("POST /c/{club}/admin/rounds/{month}/audio/retry", s.adminRoute(s.inRound(s.handleAdminRetryAudio)))
	s.mux.Handle("POST /c/{club}/admin/rounds/{month}/submissions/{id}/audio/retry", s.adminRoute(s.inRound(s.handleAdminRetrySongAudio)))

	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Handler returns the server's root handler. State-changing requests from other
// origins are rejected (Sec-Fetch-Site / Origin check).
func (s *Server) Handler() http.Handler {
	return http.NewCrossOriginProtection().Handler(s.mux)
}

// handleHealthz reports liveness, including that the database answers.
func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	if err := s.db.PingContext(r.Context()); err != nil {
		http.Error(w, "db unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Write([]byte("ok\n"))
}
