package web

import (
	"embed"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"unicode/utf8"

	"musiclub/internal/domain"
)

//go:embed views/*.html views/jukebox/*.html
var viewsFS embed.FS

// Skins are alternative sets of templates over the same handlers and data.
// "simple" is the default; "jukebox" is the skeuomorphic one.
const (
	skinSimple  = "simple"
	skinJukebox = "jukebox"
)

// page is the data every template receives. Club and Player are nil outside
// club routes or when nobody has picked an identity.
type page struct {
	Title  string
	Club   *domain.Club
	Player *domain.Player
	Error  string
	Data   any
	Skin   string // which skin is rendering
	Here   string // where switching skin should return to
}

var pageNames = []string{"index", "home", "whoami", "admin", "round", "error", "review", "results", "stats", "player_stats"}

// parseViews builds one template set per skin and page (layout + page), so each
// page can define its own "content" block.
//
// The jukebox skin uses its own layout and fragments. A page may also have a
// views/jukebox version, parsed after the simple one: it defines "page" to
// replace the layout's default (the simple "content" on a paper sheet), and can
// still use or redefine the simple page's templates.
func parseViews() map[string]map[string]*template.Template {
	out := map[string]map[string]*template.Template{skinSimple: {}, skinJukebox: {}}
	for _, n := range pageNames {
		out[skinSimple][n] = parseSet("views/layout.html", "views/"+n+".html", "views/*_fragment.html")

		files := []string{"views/jukebox/layout.html", "views/" + n + ".html"}
		if _, err := fs.Stat(viewsFS, "views/jukebox/"+n+".html"); err == nil {
			files = append(files, "views/jukebox/"+n+".html")
		}
		files = append(files, "views/*_fragment.html", "views/jukebox/*_fragment.html")
		out[skinJukebox][n] = parseSet(files...)
	}
	return out
}

func parseSet(patterns ...string) *template.Template {
	return template.Must(template.New("views").Funcs(viewFuncs).ParseFS(viewsFS, patterns...))
}

// selectorLetters label the jukebox's selection lights; jukeboxes skip I and O.
const selectorLetters = "ABCDEFGHJKLMNPQRSTUVWXYZ"

// lamp is one of the jukebox's phase lamps.
type lamp struct {
	Label        string
	Lit, Current bool
}

var phaseOrder = []struct {
	Phase domain.Phase
	Label string
}{
	{domain.PhaseThemePending, "Theme"},
	{domain.PhaseSubmitting, "Submit"},
	{domain.PhaseVoting, "Vote"},
	{domain.PhaseReview, "Review"},
	{domain.PhaseClosed, "Results"},
}

var viewFuncs = template.FuncMap{
	// dict pairs up its arguments as keys and values, to pass several values to a template.
	"dict": func(kv ...any) (map[string]any, error) {
		if len(kv)%2 != 0 {
			return nil, fmt.Errorf("dict: odd number of arguments")
		}
		m := make(map[string]any, len(kv)/2)
		for i := 0; i < len(kv); i += 2 {
			k, ok := kv[i].(string)
			if !ok {
				return nil, fmt.Errorf("dict: key %v is not a string", kv[i])
			}
			m[k] = kv[i+1]
		}
		return m, nil
	},
	// chars is the length of s as the jukebox displays it (uppercased), which
	// its CSS turns into a font size that fits the text on a tab.
	"chars": func(s string) int { return utf8.RuneCountInString(strings.ToUpper(s)) },
	// blanks pads n tabs out to a full row of four.
	"blanks": func(n int) []struct{} { return make([]struct{}, (4-n%4)%4) },
	// selector is the i'th selection letter, e.g. A for the first tab.
	"selector": func(i int) string { return string(selectorLetters[i%len(selectorLetters)]) },
	// phaseLamps lights every phase up to and including the current one. It takes
	// a domain.Phase or a plain string, so pages without a round can pass "".
	"phaseLamps": func(current any) []lamp {
		at := -1
		for i, p := range phaseOrder {
			if string(p.Phase) == fmt.Sprint(current) {
				at = i
			}
		}
		out := make([]lamp, len(phaseOrder))
		for i, p := range phaseOrder {
			out[i] = lamp{Label: p.Label, Lit: i <= at, Current: i == at}
		}
		return out
	},
}

const skinCookie = "mc_view"

// skinFrom is the skin the visitor chose, defaulting to simple.
func skinFrom(r *http.Request) string {
	if c, err := r.Cookie(skinCookie); err == nil && c.Value == skinJukebox {
		return skinJukebox
	}
	return skinSimple
}

// handleSetSkin remembers the chosen skin on this device and goes back to where
// the visitor was.
func (s *Server) handleSetSkin(w http.ResponseWriter, r *http.Request) {
	skin := r.FormValue("view")
	if skin != skinJukebox {
		skin = skinSimple
	}
	http.SetCookie(w, &http.Cookie{
		Name:     skinCookie,
		Value:    skin,
		Path:     "/",
		MaxAge:   int(cookieMaxAge.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	next := r.FormValue("next")
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.HasPrefix(next, `/\`) {
		next = "/" // only ever redirect within this site
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

// fill sets the fields every page gets from the request.
func (s *Server) fill(r *http.Request, p *page) {
	if c, ok := r.Context().Value(clubKey).(domain.Club); ok { // absent outside club routes
		p.Club = &c
	}
	p.Player = playerFrom(r.Context())
	p.Skin = skinFrom(r)
	// After a POST, the URL may not be one you can GET, so go back to the club instead.
	switch {
	case r.Method == http.MethodGet:
		p.Here = r.URL.RequestURI()
	case p.Club != nil:
		p.Here = "/c/" + p.Club.Slug
	default:
		p.Here = "/"
	}
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, status int, name string, p page) {
	s.fill(r, &p)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := s.views[p.Skin][name].ExecuteTemplate(w, "layout", p); err != nil {
		slog.Error("render", "view", name, "skin", p.Skin, "err", err)
	}
}

func (s *Server) renderFragment(w http.ResponseWriter, r *http.Request, status int, templateName string, p page) {
	s.fill(r, &p)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := s.views[p.Skin]["round"].ExecuteTemplate(w, templateName, p); err != nil {
		slog.Error("render fragment", "template", templateName, "skin", p.Skin, "err", err)
	}
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, status int, msg string) {
	s.render(w, r, status, "error", page{Title: http.StatusText(status), Error: msg})
}
