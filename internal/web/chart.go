package web

import (
	"cmp"
	"fmt"
	"slices"
	"time"
	"unicode/utf8"

	"musiclub/internal/stats"
)

// raceChart is a line chart of players' running points, laid out for the "race"
// template to draw as SVG. Its size is in SVG units, which scale to fit the page.
type raceChart struct {
	W, H                     int
	TipW                     int
	Left, Right, Top, Bottom float64 // the plot's edges
	Ticks                    []chartTick
	Lines                    []chartLine
	Cols                     []chartCol
}

type chartTick struct {
	Y     float64
	Label int
}

type chartLine struct {
	Class  string // for its colour; there are only as many as can be told apart, then grey
	Name   string
	Total  int
	Points string // for <polyline>
	EndY   float64
	LabelY float64 // moved from EndY to make room for the others
}

// chartCol is one round: its place on the axis, and the readout for it.
type chartCol struct {
	X, HitX, HitW float64
	Label         string // on the axis; empty if there is no room
	Title         string
	Dots          []chartDot
	TipX, TipH    float64
}

type chartDot struct {
	Class string
	Name  string
	Total int
	Y     float64
	TextY float64 // its line in the readout
}

const (
	chartW     = 440
	chartRight = 96.0 // room for names
	lineHeight = 15.0 // between lines of text
	chartTipW  = 116
)

// newRace lays out the chart. It is nil if there are too few rounds to draw lines.
func newRace(h stats.History) *raceChart {
	if len(h.Rounds) < 2 || len(h.Players) == 0 {
		return nil
	}
	n := len(h.Players)
	height := max(280, int(lineHeight)*n+60)
	c := &raceChart{W: chartW, H: height, TipW: chartTipW, Left: 26, Right: chartW - chartRight, Top: 10, Bottom: float64(height - 26)}

	most := 1
	cols := make([]chartCol, len(h.Rounds))
	for _, p := range h.Players {
		most = max(most, p.Points)
	}
	step := tickStep(most)
	top := (most + step - 1) / step * step
	x := func(i int) float64 {
		return c.Left + 10 + float64(i)*(c.Right-c.Left-20)/float64(len(h.Rounds)-1)
	}
	y := func(points int) float64 { return c.Bottom - float64(points)*(c.Bottom-c.Top)/float64(top) }
	for v := 0; v <= top; v += step {
		c.Ticks = append(c.Ticks, chartTick{y(v), v})
	}

	// Colours go by who joined the club first, so that a player's doesn't follow their score.
	var ids []int64
	for _, p := range h.Players {
		ids = append(ids, p.PlayerID)
	}
	slices.Sort(ids)
	for _, p := range h.Players {
		class := fmt.Sprintf("s%d", slices.Index(ids, p.PlayerID)+1)
		l := chartLine{Class: class, Name: shorten(p.Name, 9), Total: p.Points, EndY: y(p.Points)}
		total := 0
		for i, r := range p.Rounds {
			total += r.Points
			l.Points += fmt.Sprintf("%.1f,%.1f ", x(i), y(total))
			cols[i].Dots = append(cols[i].Dots, chartDot{Class: class, Name: shorten(p.Name, 11), Total: total, Y: y(total)})
		}
		c.Lines = append(c.Lines, l)
	}
	// The players are in order of points, so their labels go down the page: push
	// each clear of the one above, then back up off the bottom.
	for i := range c.Lines {
		c.Lines[i].LabelY = c.Lines[i].EndY
		if i > 0 {
			c.Lines[i].LabelY = max(c.Lines[i].LabelY, c.Lines[i-1].LabelY+lineHeight)
		}
	}
	floor := c.Bottom
	for i := len(c.Lines) - 1; i >= 0; i-- {
		c.Lines[i].LabelY = min(c.Lines[i].LabelY, floor)
		floor = c.Lines[i].LabelY - lineHeight
	}

	gap := x(1) - x(0)
	every := (len(h.Rounds) + 9) / 10
	for i, r := range h.Rounds {
		col := &cols[i]
		col.X, col.HitX, col.HitW, col.TipH = x(i), x(i)-gap/2, gap, lineHeight*float64(n+1)+10
		if t, err := time.Parse("2006-01", r.Month); err == nil {
			col.Title = t.Format("January 2006")
			if i%every == 0 {
				col.Label = t.Format("Jan")
			}
		}
		if i == len(h.Rounds)-1 {
			col.HitW = c.Right - col.HitX // clear of the names
		}
		col.TipX = col.X + 10
		if col.X > (c.Left+c.Right)/2 {
			col.TipX = col.X - 10 - chartTipW
		}
		slices.SortStableFunc(col.Dots, func(a, b chartDot) int { return cmp.Compare(b.Total, a.Total) })
		for j := range col.Dots {
			col.Dots[j].TextY = c.Top + 1 + lineHeight*float64(j+1)
		}
	}
	c.Cols = cols
	return c
}

// tickStep is a round number that divides an axis up to most into at most five.
func tickStep(most int) int {
	for unit := 1; ; unit *= 10 {
		for _, m := range []int{1, 2, 5} {
			if most <= 5*m*unit {
				return m * unit
			}
		}
	}
}

func shorten(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// medal is the one for a place: none below third.
func medal(place int) string {
	if place < 1 || place > 3 {
		return ""
	}
	return []string{"🥇", "🥈", "🥉"}[place-1]
}

// monthName is a round's month, short enough for a table's heading.
func monthName(month string) string {
	t, err := time.Parse("2006-01", month)
	if err != nil {
		return month
	}
	return t.Format("Jan")
}
