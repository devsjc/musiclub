package media

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

const downloadTimeout = 3 * time.Minute

// YTDLP returns a Downloader that runs the yt-dlp program at path.
func YTDLP(path string) (Downloader, error) {
	path, err := exec.LookPath(path)
	if err != nil {
		return nil, fmt.Errorf("YTDLP_PATH: %w", err)
	}
	if path, err = filepath.Abs(path); err != nil {
		return nil, err
	}
	return func(ctx context.Context, rawURL string) ([]byte, error) {
		ctx, cancel := context.WithTimeout(ctx, downloadTimeout)
		defer cancel()
		dir, err := os.MkdirTemp("", "musiclub-")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(dir)

		cmd := exec.CommandContext(ctx, path,
			// Single tracks from these sites only. Players can paste any link, and
			// without this yt-dlp would fetch it, even from the private network.
			"--use-extractors", "youtube,soundcloud,bandcamp",
			// Opus (YouTube) or mp3 (Bandcamp), which browsers play as they are. SoundCloud
			// has only m4a, which some may not without conversion.
			"--format", "bestaudio[ext=webm]/bestaudio[ext=mp3]/bestaudio[ext=m4a]",
			"--js-runtimes", "quickjs", // for YouTube
			"--max-filesize", "20M",
			"--output", "audio.%(ext)s",
			"--", withoutPlaylist(rawURL))
		cmd.Dir = dir
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir} // not the app's secrets
		// Interrupt rather than kill, so that yt-dlp can stop its own children.
		cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
		cmd.WaitDelay = 5 * time.Second
		if out, err := cmd.CombinedOutput(); err != nil {
			return nil, fmt.Errorf("yt-dlp: %w: %s", err, out)
		}
		files, _ := filepath.Glob(filepath.Join(dir, "audio.*"))
		if len(files) != 1 { // yt-dlp skips files that are too big without failing
			return nil, errors.New("yt-dlp downloaded nothing; the song may be too long")
		}
		return os.ReadFile(files[0])
	}, nil
}

// withoutPlaylist drops the playlist from a link to a song within one, which
// yt-dlp would otherwise treat as a link to the playlist.
func withoutPlaylist(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	q := u.Query()
	q.Del("list")
	u.RawQuery = q.Encode()
	return u.String()
}
