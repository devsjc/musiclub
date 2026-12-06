package media

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const fakeYTDLP = "testdata/fake-yt-dlp.sh"

// jobDir makes <root>/.tmp/job, the layout the worker gives yt-dlp, and returns
// the job dir and the .tmp dir above it.
func jobDir(t *testing.T) (job, parent string) {
	t.Helper()
	parent = filepath.Join(t.TempDir(), tmpDirName)
	job = filepath.Join(parent, "job")
	require.NoError(t, os.MkdirAll(job, 0o700))
	return job, parent
}

func newFake(t *testing.T) *YTDLP {
	t.Helper()
	y, err := NewYTDLP(fakeYTDLP, "true")
	require.NoError(t, err)
	return y
}

func watch(id string) string { return "https://www.youtube.com/watch?v=" + id }

func TestNewYTDLPResolvesAbsolutePaths(t *testing.T) {
	y := newFake(t)
	require.True(t, filepath.IsAbs(y.Path), y.Path)
	require.True(t, filepath.IsAbs(y.FFmpeg), y.FFmpeg)

	_, err := NewYTDLP("no-such-yt-dlp-binary", "true")
	require.ErrorContains(t, err, "YTDLP_PATH")
	_, err = NewYTDLP(fakeYTDLP, "no-such-ffmpeg-binary")
	require.ErrorContains(t, err, "FFMPEG_PATH")
}

func TestCheck(t *testing.T) {
	require.NoError(t, newFake(t).Check(context.Background()))
}

func TestArgs(t *testing.T) {
	y := &YTDLP{Path: "/bin/yt-dlp", FFmpeg: "/usr/bin/ffmpeg"}
	args := y.args(watch("AAAAAAAAAAA"))

	require.Equal(t, []string{"--", watch("AAAAAAAAAAA")}, args[len(args)-2:], "the URL is last, after --")
	joined := " " + strings.Join(args, " ") + " "
	for _, want := range []string{
		" --ignore-config ", " --no-playlist ",
		" --ffmpeg-location /usr/bin/ffmpeg ",
		" -o audio.%(ext)s ", // relative to the working directory
		" --use-extractors youtube,soundcloud,bandcamp ",
		" --audio-format m4a ",
		" --break-match-filters !is_live & duration <=? 900 ",
	} {
		require.Contains(t, joined, want)
	}
}

func TestChildEnvHasNoAppSecrets(t *testing.T) {
	t.Setenv("COOKIE_SECRET", "s3cret")
	t.Setenv("YTMUSIC_HEADERS_JSON", `{"cookie":"x"}`)
	t.Setenv("HTTPS_PROXY", "http://proxy:3128")

	env := strings.Join(childEnv("/jobs/x"), "\n")
	require.NotContains(t, env, "s3cret")
	require.NotContains(t, env, "YTMUSIC")
	require.Contains(t, env, "HOME=/jobs/x")
	require.Contains(t, env, "TMPDIR=/jobs/x")
	require.Contains(t, env, "HTTPS_PROXY=http://proxy:3128")
	require.Contains(t, env, "PATH=")
}

func TestRunSuccess(t *testing.T) {
	job, _ := jobDir(t)
	path, err := newFake(t).Run(context.Background(), watch("AAAAAAAAAAA"), job)
	require.NoError(t, err)
	require.Equal(t, filepath.Join(job, "audio.m4a"), path)
}

func TestRunFailureKinds(t *testing.T) {
	cases := []struct {
		id        string
		permanent bool
		contains  string
	}{
		{"BBBBBBBBBBB", true, "break-match-filters"}, // exit 101; the reason is on stdout
		{"CCCCCCCCCCC", true, "max-filesize"},        // exit 0 but nothing downloaded
		{"DDDDDDDDDDD", false, "429"},                // any other failure may pass later
	}
	for _, c := range cases {
		t.Run(c.id, func(t *testing.T) {
			job, _ := jobDir(t)
			_, err := newFake(t).Run(context.Background(), watch(c.id), job)
			require.Error(t, err)
			require.Equal(t, c.permanent, IsPermanent(err), err.Error())
			require.Contains(t, err.Error(), c.contains)
		})
	}
}

func TestRunTimeoutKillsTheWholeProcessGroup(t *testing.T) {
	job, parent := jobDir(t)
	y := newFake(t)
	y.Timeout = 300 * time.Millisecond

	_, err := y.Run(context.Background(), watch("EEEEEEEEEEE"), job)
	require.ErrorContains(t, err, "timed out")
	require.False(t, IsPermanent(err))

	// The script's background child writes this file after a second unless it
	// was killed along with its parent.
	time.Sleep(1500 * time.Millisecond)
	require.NoFileExists(t, filepath.Join(parent, "grandchild-survived"))
}

func TestRunStopsWhenTheCallerCancels(t *testing.T) {
	job, _ := jobDir(t)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := newFake(t).Run(ctx, watch("EEEEEEEEEEE"), job)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Less(t, time.Since(start), 5*time.Second)
}

// Needs a real yt-dlp and ffmpeg and network access. Set MUSICLUB_YTDLP_IT_URL
// to a short, freely downloadable YouTube/SoundCloud/Bandcamp track URL.
func TestRealYTDLP(t *testing.T) {
	raw := os.Getenv("MUSICLUB_YTDLP_IT_URL")
	if raw == "" {
		t.Skip("set MUSICLUB_YTDLP_IT_URL to run against the real yt-dlp")
	}
	canonical, ok := Plan(raw)
	require.True(t, ok, "URL must pass Plan")
	y, err := NewYTDLP("yt-dlp", "ffmpeg")
	require.NoError(t, err)
	require.NoError(t, y.Check(context.Background()))

	job, _ := jobDir(t)
	path, err := y.Run(context.Background(), canonical, job)
	require.NoError(t, err)
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Positive(t, info.Size())
}
