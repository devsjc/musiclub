// Package media downloads songs' audio so they can be played in the app.
package media

import (
	"context"
	"log/slog"
	"time"

	"musiclub/internal/store"
)

const (
	pollEvery  = 10 * time.Second
	retryAfter = time.Hour
)

// Downloader fetches the audio of the song at url.
type Downloader func(ctx context.Context, url string) ([]byte, error)

// Run downloads wanted songs, one at a time, until ctx is done.
func Run(ctx context.Context, audio *store.Audio, download Downloader) {
	tried := map[store.WantedAudio]time.Time{}
	for ctx.Err() == nil {
		if err := fetch(ctx, audio, download, tried); err != nil && ctx.Err() == nil {
			slog.Error("audio downloads", "error", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(pollEvery):
		}
	}
}

// fetch tries each wanted song that hasn't been tried recently.
func fetch(ctx context.Context, audio *store.Audio, download Downloader, tried map[store.WantedAudio]time.Time) error {
	wanted, err := audio.Wanted(ctx)
	if err != nil {
		return err
	}
	for _, w := range wanted {
		if time.Since(tried[w]) < retryAfter {
			continue
		}
		tried[w] = time.Now()
		data, err := download(ctx, w.URL)
		if err == nil {
			err = audio.Save(ctx, w, data)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			slog.Warn("audio download failed", "submission", w.SubmissionID, "error", err)
		}
	}
	return nil
}
