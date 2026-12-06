package config

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLoadDownloadsDefaultsToOffNextToTheDatabase(t *testing.T) {
	t.Setenv("DB_PATH", "/data/club.db")
	cfg, err := Load()
	require.NoError(t, err)
	require.False(t, cfg.DownloadsEnabled)
	require.Equal(t, "/data/audio", cfg.AudioDir)
	require.Equal(t, "yt-dlp", cfg.YTDLPPath)
	require.Equal(t, "ffmpeg", cfg.FFmpegPath)
}

func TestLoadAudioDirIsAlwaysAbsolute(t *testing.T) {
	// The default DB_PATH is relative, and so is the Makefile's.
	t.Setenv("DB_PATH", "")
	cfg, err := Load()
	require.NoError(t, err)
	require.True(t, filepath.IsAbs(cfg.AudioDir), cfg.AudioDir)
	require.Equal(t, "audio", filepath.Base(cfg.AudioDir))

	t.Setenv("AUDIO_DIR", "relative/songs")
	cfg, err = Load()
	require.NoError(t, err)
	require.True(t, filepath.IsAbs(cfg.AudioDir), cfg.AudioDir)
	require.Equal(t, "songs", filepath.Base(cfg.AudioDir))
}

func TestLoadDownloadsSettings(t *testing.T) {
	t.Setenv("DOWNLOADS_ENABLED", "true")
	t.Setenv("YTDLP_PATH", "/opt/yt-dlp")
	t.Setenv("FFMPEG_PATH", "/opt/ffmpeg")
	t.Setenv("AUDIO_DIR", "/srv/audio")
	cfg, err := Load()
	require.NoError(t, err)
	require.True(t, cfg.DownloadsEnabled)
	require.Equal(t, "/opt/yt-dlp", cfg.YTDLPPath)
	require.Equal(t, "/opt/ffmpeg", cfg.FFmpegPath)
	require.Equal(t, "/srv/audio", cfg.AudioDir)

	t.Setenv("DOWNLOADS_ENABLED", "yes please")
	_, err = Load()
	require.ErrorContains(t, err, "DOWNLOADS_ENABLED")
}
