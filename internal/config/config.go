// Package config parses environment variables into a Config.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

type Config struct {
	Port               string
	DBPath             string
	CookieSecret       string
	Location           *time.Location // deadlines are interpreted in this zone
	YTMusicHeadersJSON string         // browser headers for the YouTube Music API; empty disables link matching
	LinkCacheTTL       time.Duration

	// Audio downloads (internal/media). Off unless DownloadsEnabled.
	DownloadsEnabled bool
	AudioDir         string // absolute
	YTDLPPath        string // yt-dlp binary, name or path
	FFmpegPath       string // ffmpeg binary, name or path
}

// Load reads configuration from the environment. It does not require
// COOKIE_SECRET, since one-off commands such as `club add` don't use it;
// call RequireSecret before starting the server.
func Load() (Config, error) {
	ttlStr := getenv("LINK_CACHE_TTL", "168h") // default 7 days
	ttl, err := time.ParseDuration(ttlStr)
	if err != nil {
		return Config{}, fmt.Errorf("LINK_CACHE_TTL %q: %w", ttlStr, err)
	}

	cfg := Config{
		Port:               getenv("PORT", "8080"),
		DBPath:             getenv("DB_PATH", "club.db"),
		CookieSecret:       os.Getenv("COOKIE_SECRET"),
		YTMusicHeadersJSON: os.Getenv("YTMUSIC_HEADERS_JSON"),
		LinkCacheTTL:       ttl,
	}

	if _, err := strconv.ParseUint(cfg.Port, 10, 16); err != nil {
		return Config{}, fmt.Errorf("PORT %q is not a valid port", cfg.Port)
	}

	tz := getenv("TIMEZONE", "Europe/London")
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return Config{}, fmt.Errorf("TIMEZONE %q: %w", tz, err)
	}
	cfg.Location = loc

	if err := cfg.loadDownloads(); err != nil {
		return Config{}, err
	}

	return cfg, nil
}

// RequireSecret reports an error if COOKIE_SECRET is unset.
func (c Config) RequireSecret() error {
	if c.CookieSecret == "" {
		return errors.New("COOKIE_SECRET is required")
	}
	return nil
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// loadDownloads reads the audio download settings. Paths are made absolute
// here because DB_PATH, which AUDIO_DIR defaults next to, is often relative and
// the downloader runs yt-dlp from other working directories.
func (c *Config) loadDownloads() error {
	enabled := getenv("DOWNLOADS_ENABLED", "false")
	on, err := strconv.ParseBool(enabled)
	if err != nil {
		return fmt.Errorf("DOWNLOADS_ENABLED %q is not a boolean", enabled)
	}
	c.DownloadsEnabled = on
	c.YTDLPPath = getenv("YTDLP_PATH", "yt-dlp")
	c.FFmpegPath = getenv("FFMPEG_PATH", "ffmpeg")

	dir := getenv("AUDIO_DIR", filepath.Join(filepath.Dir(c.DBPath), "audio"))
	if c.AudioDir, err = filepath.Abs(dir); err != nil {
		return fmt.Errorf("AUDIO_DIR %q: %w", dir, err)
	}
	return nil
}
