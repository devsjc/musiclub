package web

import (
	"embed"
	"html/template"
	"log/slog"
	"net/http"
	"strings"
	"unicode/utf8"

	"musiclub/internal/domain"
)

//go:embed views/*.html
var viewsFS embed.FS

// page is the data every template receives. Club and Player are nil outside
// club routes or when nobody has picked an identity.
type page struct {
	Title  string
	Club   *domain.Club
	Player *domain.Player
	Error  string
	Data   any
}

var viewFuncs = template.FuncMap{
	// chars is the length of s as a title strip shows it (uppercased), which its
	// CSS turns into a font size that fits.
	"chars": func(s string) int { return utf8.RuneCountInString(strings.ToUpper(s)) },
	"medal": medal,
	"month": monthName,
}

// parseViews builds one template set per page (layout + page), so each page can
// define its own "content" block.
func parseViews() map[string]*template.Template {
	names := []string{"home", "whoami", "admin", "round", "error", "review", "results", "final_results", "stats", "player_stats"}
	out := make(map[string]*template.Template, len(names))
	for _, n := range names {
		// Include all fragment files
		out[n] = template.Must(template.New(n).Funcs(viewFuncs).ParseFS(viewsFS, "views/layout.html", "views/"+n+".html", "views/*_fragment.html"))
	}
	return out
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, status int, name string, p page) {
	if c, ok := r.Context().Value(clubKey).(domain.Club); ok { // absent outside club routes
		p.Club = &c
	}
	p.Player = playerFrom(r.Context())

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := s.views[name].ExecuteTemplate(w, "layout", p); err != nil {
		slog.Error("render", "view", name, "err", err)
	}
}

func (s *Server) renderFragment(w http.ResponseWriter, r *http.Request, status int, templateName string, p page) {
	if c, ok := r.Context().Value(clubKey).(domain.Club); ok {
		p.Club = &c
	}
	p.Player = playerFrom(r.Context())

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := s.views["round"].ExecuteTemplate(w, templateName, p); err != nil {
		slog.Error("render fragment", "template", templateName, "err", err)
	}
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, status int, msg string) {
	s.render(w, r, status, "error", page{Title: http.StatusText(status), Error: msg})
}
