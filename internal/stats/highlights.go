package stats

import (
	"fmt"
	"slices"
	"strings"
)

// Highlight is one of a round's points of interest.
type Highlight struct{ Label, Who, Detail string }

// entry is a candidate for a highlight.
type entry struct {
	who    string
	value  float64
	detail string
}

// Highlights picks out what is notable about the round.
func (s RoundSummary) Highlights() (out []Highlight) {
	// add highlights whoever has the highest value times sign, unless too many tie.
	add := func(label string, sign float64, entries []entry) {
		var who, detail []string
		top := 0.0
		for i, e := range entries {
			v := sign * e.value
			if i == 0 || v > top {
				who, detail, top = nil, nil, v
			}
			if v == top {
				who, detail = append(who, e.who), append(detail, e.detail)
			}
		}
		if n := len(who); n > 0 && n <= 3 {
			out = append(out, Highlight{label, join(who), join(detail)})
		}
	}

	var guessers, improved, songs, bonuses []entry
	for _, p := range s.History.Players {
		last := p.Last().Guesses
		before := Guesses{p.Correct - last.Correct, p.Total - last.Total} // this season
		if last.Total > 0 {
			guessers = append(guessers, entry{p.Name, last.Pct(), fmt.Sprintf("%.0f%% right", last.Pct())})
		}
		if gain := last.Pct() - before.Pct(); last.Total > 0 && before.Total > 0 && gain > 0 {
			improved = append(improved, entry{p.Name, gain, fmt.Sprintf("%.0f%%, from %.0f%% before", last.Pct(), before.Pct())})
		}
	}
	for _, v := range s.Songs {
		if v.Total > 0 {
			songs = append(songs, entry{v.Submitter, v.Pct(), fmt.Sprintf("%.0f%% guessed %s", v.Pct(), v.Title)})
		}
		if v.IsBonus && v.Votes() > 0 {
			bonuses = append(bonuses, entry{v.Submitter, float64(v.Votes()), fmt.Sprintf("%s (+%d)", v.Title, v.Votes())})
		}
	}
	add("Top guesser", 1, guessers)
	add("Worst guesser", -1, guessers)
	add("Easiest to guess", 1, songs)
	add("Trickiest to guess", -1, songs)
	add("Most improved guesser", 1, improved)
	add("Best bonus track", 1, bonuses)
	return out
}

// join lists the names, without repeats.
func join(names []string) string {
	var out []string
	for _, n := range names {
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return strings.Join(out, " & ")
}
