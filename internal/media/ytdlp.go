package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
)

const (
	downloadTimeout = 3 * time.Minute
	maxBytes        = 50 << 20 // largest audio file we keep
	maxDurationSecs = 15 * 60  // longest track we download
	outputTail      = 2048     // bytes of yt-dlp output kept for error messages
	exitFiltered    = 101      // yt-dlp: --break-match-filters rejected the video
	audioFile       = "audio.m4a"
)

// PermanentError marks a failure that retrying cannot fix: the track is too
// long or too big, is a live stream, or yt-dlp finished without producing audio.
type PermanentError struct{ Msg string }

func (e *PermanentError) Error() string { return e.Msg }

// IsPermanent reports whether err is, or wraps, a PermanentError.
func IsPermanent(err error) bool {
	var p *PermanentError
	return errors.As(err, &p)
}

// YTDLP runs yt-dlp to fetch one track's audio as m4a. It never uses a shell.
type YTDLP struct {
	Path    string        // absolute path of yt-dlp
	FFmpeg  string        // absolute path of ffmpeg
	Timeout time.Duration // per download; downloadTimeout when zero
}

// NewYTDLP resolves the two binaries to absolute paths. yt-dlp ignores an
// ffmpeg location it cannot find, and then fails every conversion, so a bare
// name like "ffmpeg" is never passed through.
func NewYTDLP(ytdlp, ffmpeg string) (*YTDLP, error) {
	y, err := exec.LookPath(ytdlp)
	if err != nil {
		return nil, fmt.Errorf("yt-dlp: %w (set YTDLP_PATH)", err)
	}
	f, err := exec.LookPath(ffmpeg)
	if err != nil {
		return nil, fmt.Errorf("ffmpeg: %w (set FFMPEG_PATH)", err)
	}
	if y, err = filepath.Abs(y); err != nil {
		return nil, err
	}
	if f, err = filepath.Abs(f); err != nil {
		return nil, err
	}
	return &YTDLP{Path: y, FFmpeg: f}, nil
}

// Check runs yt-dlp --version, logs it, and warns about a missing JavaScript
// runtime, which yt-dlp recommends for YouTube.
func (y *YTDLP) Check(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, y.Path, "--version").Output()
	if err != nil {
		return fmt.Errorf("yt-dlp --version: %w", err)
	}
	slog.Info("downloads enabled", "yt-dlp", strings.TrimSpace(string(out)), "ffmpeg", y.FFmpeg)
	if _, err := exec.LookPath("deno"); err != nil {
		slog.Warn("no JavaScript runtime (deno) on PATH; yt-dlp may fail on some YouTube videos")
	}
	return nil
}

// args builds the yt-dlp command line. Everything is fixed except the URL,
// which goes last after "--" so it can never be read as an option.
func (y *YTDLP) args(canonicalURL string) []string {
	return []string{
		"--ignore-config",
		"--no-playlist",
		"--no-progress",
		"--socket-timeout", "15",
		"--retries", "2",
		"--max-filesize", fmt.Sprintf("%d", maxBytes),
		// Stops the run (exit 101) instead of skipping quietly; "<=?" lets a
		// track with no known duration through.
		"--break-match-filters", fmt.Sprintf("!is_live & duration <=? %d", maxDurationSecs),
		// Only these extractors; yt-dlp's generic one would fetch any page.
		"--use-extractors", "youtube,soundcloud,bandcamp",
		"--ffmpeg-location", y.FFmpeg,
		"-f", "bestaudio[ext=m4a]/bestaudio/best",
		"-x", "--audio-format", "m4a",
		"-o", "audio.%(ext)s", // relative to the working directory
		"--", canonicalURL,
	}
}

// Run downloads the track into dir (an empty directory the caller owns) and
// returns the path of the audio file. It stops when ctx is done or after
// y.Timeout, killing yt-dlp and any ffmpeg it started.
func (y *YTDLP) Run(ctx context.Context, canonicalURL, dir string) (string, error) {
	timeout := y.Timeout
	if timeout == 0 {
		timeout = downloadTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var tail tailWriter
	cmd := exec.CommandContext(runCtx, y.Path, y.args(canonicalURL)...)
	cmd.Dir = dir
	cmd.Env = childEnv(dir)
	cmd.Stdout, cmd.Stderr = &tail, &tail // rejections are printed on stdout
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		// A negative pid signals the whole process group, ffmpeg included.
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.WaitDelay = 5 * time.Second

	err := cmd.Run()
	switch {
	case ctx.Err() != nil:
		return "", ctx.Err()
	case errors.Is(runCtx.Err(), context.DeadlineExceeded):
		return "", fmt.Errorf("timed out after %s: %s", timeout, tail.String())
	case err != nil:
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == exitFiltered {
			return "", &PermanentError{Msg: "rejected (too long, or a live stream): " + tail.String()}
		}
		return "", fmt.Errorf("yt-dlp: %w: %s", err, tail.String())
	}

	// Exit 0 does not guarantee a file: a size limit just skips the download.
	path := filepath.Join(dir, audioFile)
	info, statErr := os.Stat(path)
	if statErr != nil || info.Size() == 0 || info.Size() > maxBytes {
		return "", &PermanentError{Msg: "yt-dlp produced no usable audio (rejected or too large): " + tail.String()}
	}
	return path, nil
}

// childEnv is all yt-dlp gets: no app secrets, a private HOME and TMPDIR so
// caches and temp files land in the job's directory, and what it needs to
// reach the network.
func childEnv(dir string) []string {
	env := []string{"HOME=" + dir, "TMPDIR=" + dir}
	for _, k := range []string{
		"PATH", "LANG", "SSL_CERT_FILE", "SSL_CERT_DIR",
		"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy",
	} {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

// tailWriter keeps the last outputTail bytes written to it.
type tailWriter struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tailWriter) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > outputTail {
		t.buf = append([]byte(nil), t.buf[len(t.buf)-outputTail:]...)
	}
	return len(p), nil
}

// String returns the tail as one line of printable text.
func (t *tailWriter) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := strings.ToValidUTF8(string(bytes.TrimSpace(t.buf)), "")
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}
