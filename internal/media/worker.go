package media

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"musiclub/internal/store"
)

const (
	tmpDirName = ".tmp"
	pollEvery  = 10 * time.Second
	errorWait  = time.Minute // after a pass that could not record its outcome
	recordWait = 5 * time.Second
)

// Prepare creates the audio directory and clears leftovers of interrupted
// downloads. Call it once at startup, before Run, and treat an error as fatal.
func Prepare(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("audio dir: %w", err)
	}
	if err := os.RemoveAll(filepath.Join(dir, tmpDirName)); err != nil {
		return fmt.Errorf("audio dir: %w", err)
	}
	return nil
}

// Worker downloads what the database has queued and unlinks what it has listed
// for removal. It is a single loop on purpose: at about ten songs a month nothing
// needs to run in parallel, and one goroutine means a file is never unlinked while
// it is being written. It assumes it is the only worker for its database and
// directory.
type Worker struct {
	Media *store.Media
	YT    *YTDLP
	Dir   string // absolute; must exist (see Prepare)

	// Overridable for tests.
	Now       func() time.Time
	Poll      time.Duration
	ErrorWait time.Duration
}

func NewWorker(m *store.Media, yt *YTDLP, dir string) *Worker {
	return &Worker{Media: m, YT: yt, Dir: dir, Now: time.Now, Poll: pollEvery, ErrorWait: errorWait}
}

// Run works until ctx is done.
func (w *Worker) Run(ctx context.Context) {
	for ctx.Err() == nil {
		ran, err := w.pass(ctx)
		wait := w.Poll
		switch {
		case err != nil:
			// An outcome we could not record leaves the row due again, so never
			// retry straight away: that would hammer the remote site in a loop.
			if ctx.Err() == nil {
				slog.Error("audio worker", "error", err)
			}
			wait = w.ErrorWait
		case ran:
			continue
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
}

// pass unlinks what is due to go and does at most one download. It reports
// whether it downloaded (or gave up on) a song.
func (w *Worker) pass(ctx context.Context) (bool, error) {
	if err := w.Media.DrainTrash(ctx, w.unlink); err != nil {
		return false, err
	}
	job, ok, err := w.Media.Next(ctx, w.Now())
	if err != nil || !ok {
		return false, err
	}
	return true, w.process(ctx, job)
}

func (w *Worker) unlink(name string) error {
	err := os.Remove(filepath.Join(w.Dir, filepath.Base(name)))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// process downloads one song and records the outcome. A nil return means the
// outcome is recorded (or we are shutting down); an error means it could not be.
func (w *Worker) process(ctx context.Context, job store.MediaJob) error {
	canonical, ok := Plan(job.URL)
	if !ok {
		return w.record(func(c context.Context) error {
			return w.Media.Skip(c, job, "this link is not a single YouTube, SoundCloud or Bandcamp track", w.Now())
		})
	}

	tmp := filepath.Join(w.Dir, tmpDirName, randomName())
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return w.fail(job, fmt.Errorf("temp dir: %w", err))
	}
	defer os.RemoveAll(tmp)

	path, err := w.YT.Run(ctx, canonical, tmp)
	if ctx.Err() != nil {
		return nil // shutting down: leave the row pending for the next start
	}
	if err != nil {
		return w.fail(job, err)
	}
	// Same filesystem, so this is atomic. Overwriting is fine: after a crash the
	// same row downloads again under the same name.
	if err := os.Rename(path, filepath.Join(w.Dir, job.FileName)); err != nil {
		return w.fail(job, fmt.Errorf("store audio: %w", err))
	}
	return w.record(func(c context.Context) error { return w.Media.Complete(c, job, w.Now()) })
}

func (w *Worker) fail(job store.MediaJob, cause error) error {
	return w.record(func(c context.Context) error {
		return w.Media.Fail(c, job, cause.Error(), IsPermanent(cause), w.Now())
	})
}

// record writes an outcome even if ctx was cancelled meanwhile, so a shutdown
// does not lose a finished download.
func (w *Worker) record(write func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), recordWait)
	defer cancel()
	return write(ctx)
}

func randomName() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand does not fail on supported platforms
	}
	return hex.EncodeToString(b)
}
