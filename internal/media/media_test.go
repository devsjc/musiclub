package media

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"musiclub/internal/db"
	"musiclub/internal/store"
)

func TestFetchRetriesFailuresButNotAtOnce(t *testing.T) {
	ctx, now := context.Background(), time.Now()
	d, err := db.Open(":memory:")
	require.NoError(t, err)
	defer d.Close()
	club, err := store.NewClubs(d).Create(ctx, "c", "C")
	require.NoError(t, err)
	rounds := store.NewRounds(d)
	for _, name := range []string{"bad", "good"} {
		_, err := store.NewPlayers(d).Create(ctx, club.ID, name, false)
		require.NoError(t, err)
	}
	players, err := store.NewPlayers(d).List(ctx, club.ID)
	require.NoError(t, err)
	r, err := rounds.Create(ctx, club.ID, "2026-03", now, func(ids []int64) int64 { return ids[0] })
	require.NoError(t, err)
	require.NoError(t, rounds.SetTheme(ctx, club.ID, r.ID, r.PickerID, "Rain", "", now))
	for _, p := range players {
		_, err := store.NewSubmissions(d).Create(ctx, club.ID, r.ID, p.ID, store.Song{
			Title: "T", Artist: "A", URL: p.Name, URLService: "other", LinkSource: "manual", SongKey: p.Name,
		}, now)
		require.NoError(t, err)
	}

	audio := store.NewAudio(d)
	tried := map[store.WantedAudio]time.Time{}
	var calls []string
	down := true
	fetchAll := func() {
		require.NoError(t, fetch(ctx, audio, func(_ context.Context, url string) ([]byte, error) {
			calls = append(calls, url)
			if url == "bad" && down {
				return nil, errors.New("unavailable")
			}
			return []byte(url), nil
		}, tried))
	}

	fetchAll()
	require.ElementsMatch(t, []string{"bad", "good"}, calls, "one failure doesn't stop the rest")
	fetchAll()
	require.Len(t, calls, 2, "too soon to retry")
	down = false
	for w := range tried {
		tried[w] = now.Add(-retryAfter)
	}
	fetchAll()
	require.Equal(t, "bad", calls[2])
	wanted, err := audio.Wanted(ctx)
	require.NoError(t, err)
	require.Empty(t, wanted)
}

func TestYTDLP(t *testing.T) {
	stub := func(script string) Downloader {
		path := filepath.Join(t.TempDir(), "yt-dlp")
		require.NoError(t, os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0o700))
		download, err := YTDLP(path)
		require.NoError(t, err)
		return download
	}
	ctx := context.Background()

	data, err := stub(`for last; do :; done; printf %s "$last" > audio.m4a`)(ctx, "https://music.youtube.com/watch?list=L&v=abc")
	require.NoError(t, err)
	require.Equal(t, "https://music.youtube.com/watch?v=abc", string(data))

	_, err = stub(`echo "Unsupported URL"; exit 1`)(ctx, "https://example.com")
	require.ErrorContains(t, err, "Unsupported URL")
	_, err = stub(`exit 0`)(ctx, "https://example.com")
	require.ErrorContains(t, err, "downloaded nothing")

	_, err = YTDLP("no-such-program")
	require.ErrorContains(t, err, "YTDLP_PATH")
}
