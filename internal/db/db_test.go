package db

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// A file database is needed here: in-memory databases can't use WAL.
func TestOpenFileUsesWAL(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "club.db"))
	require.NoError(t, err)
	defer d.Close()

	var mode string
	var timeout int
	require.NoError(t, d.QueryRow(`PRAGMA journal_mode`).Scan(&mode))
	require.Equal(t, "wal", mode)
	require.NoError(t, d.QueryRow(`PRAGMA busy_timeout`).Scan(&timeout))
	require.Equal(t, 5000, timeout)
}

func TestOpenAppliesMigrationsAndPragmas(t *testing.T) {
	d, err := Open(":memory:")
	require.NoError(t, err)
	defer d.Close()

	var fk int
	require.NoError(t, d.QueryRow(`PRAGMA foreign_keys`).Scan(&fk))
	require.Equal(t, 1, fk)

	var n int
	require.NoError(t, d.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name IN ('clubs','players','rounds','submissions','ballots','guesses','featured_quotes')`).Scan(&n))
	require.Equal(t, 7, n, "core tables")
}

func TestMigrateIsIdempotent(t *testing.T) {
	d, err := Open(":memory:")
	require.NoError(t, err)
	defer d.Close()

	require.NoError(t, Migrate(d), "second Migrate")
	var n int
	require.NoError(t, d.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&n))
	require.Equal(t, 4, n, "schema_migrations rows")
}

// Upgrading a database with games in it queues the audio that can still be
// wanted: songs in play, and the favourites of closed rounds.
func TestMediaMigrationQueuesExistingSongs(t *testing.T) {
	d, err := sql.Open("sqlite", "file::memory:?_pragma=foreign_keys(ON)")
	require.NoError(t, err)
	defer d.Close()
	d.SetMaxOpenConns(1)

	exec := func(q string) {
		t.Helper()
		_, err := d.Exec(q)
		require.NoError(t, err, q)
	}
	exec(`CREATE TABLE schema_migrations (name TEXT PRIMARY KEY, applied_at TEXT NOT NULL DEFAULT (datetime('now')))`)
	for _, name := range []string{"0001_tables.sql", "0002_views.sql", "0003_triggers.sql"} {
		body, err := migrationsFS.ReadFile("migrations/" + name)
		require.NoError(t, err)
		require.NoError(t, apply(d, name, string(body)))
	}

	exec(`INSERT INTO clubs (id, slug, name) VALUES (1, 'c', 'C')`)
	exec(`INSERT INTO players (id, club_id, name) VALUES (1, 1, 'a'), (2, 1, 'b'), (3, 1, 'c')`)
	song := `INSERT INTO submissions (id, club_id, round_id, player_id, title, artist, url, song_key) VALUES `

	// A closed round in which song 12 was the favourite.
	exec(`INSERT INTO rounds (id, club_id, month, season_id, picker_id) VALUES (1, 1, '2026-01', 1, 1)`)
	exec(`UPDATE rounds SET phase = 'submitting', theme = 't', submissions_due_at = '2099-01-01 00:00:00' WHERE id = 1`)
	exec(song + `(11, 1, 1, 1, 't', 'a', 'u', 'k1'), (12, 1, 1, 2, 't', 'a', 'u', 'k2'), (13, 1, 1, 3, 't', 'a', 'u', 'k3')`)
	exec(`UPDATE rounds SET phase = 'voting', voting_due_at = '2099-01-01 00:00:00' WHERE id = 1`)
	exec(`INSERT INTO ballots (club_id, round_id, voter_id, favorite_submission_id, best_fit_submission_id) VALUES (1, 1, 1, 12, 13)`)
	exec(`UPDATE rounds SET phase = 'review' WHERE id = 1`)
	exec(`UPDATE rounds SET phase = 'closed', closed_at = datetime('now') WHERE id = 1`)

	// A round still taking songs.
	exec(`INSERT INTO rounds (id, club_id, month, season_id, picker_id) VALUES (2, 1, '2026-02', 1, 2)`)
	exec(`UPDATE rounds SET phase = 'submitting', theme = 't', submissions_due_at = '2099-01-01 00:00:00' WHERE id = 2`)
	exec(song + `(21, 1, 2, 1, 't', 'a', 'u', 'k4')`)

	require.NoError(t, Migrate(d))

	var ids string
	require.NoError(t, d.QueryRow(`SELECT group_concat(submission_id ORDER BY submission_id) FROM submission_media`).Scan(&ids))
	require.Equal(t, "12,21", ids)
}
