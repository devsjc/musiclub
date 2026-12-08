package web

import (
	"testing"

	"github.com/stretchr/testify/require"

	"musiclub/internal/stats"
)

func TestRaceChart(t *testing.T) {
	player := func(id int64, points ...int) stats.PlayerHistory {
		p := stats.PlayerHistory{PlayerScore: stats.PlayerScore{PlayerID: id}}
		for _, n := range points {
			p.Points += n
			p.Rounds = append(p.Rounds, stats.Score{Points: n})
		}
		return p
	}
	h := stats.History{
		Rounds:  []stats.HistoryRound{{Month: "2026-01"}, {Month: "2026-02"}},
		Players: []stats.PlayerHistory{player(1, 2, 10), player(2, 3, 9), player(3, 0, 0), player(4, 0, 0)},
	}
	c := newRace(h)
	require.Len(t, c.Cols, 2)
	require.Equal(t, 15, c.Ticks[len(c.Ticks)-1].Label)
	for i, l := range c.Lines[1:] {
		require.GreaterOrEqual(t, l.LabelY-c.Lines[i].LabelY, lineHeight, "labels overlap")
		require.LessOrEqual(t, l.LabelY, c.Bottom)
	}
	require.Equal(t, 3, c.Cols[0].Dots[0].Total, "the readout is in order of points then")

	h.Rounds = h.Rounds[:1]
	require.Nil(t, newRace(h))
}
