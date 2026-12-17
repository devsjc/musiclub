-- Tables and their constraints. Composite foreign keys carry club_id and
-- round_id down the tree, so a row can only refer to others in its own club and
-- round. Rules that depend on a round's phase are in 0003_triggers.sql.

CREATE TABLE clubs (
    id               INTEGER PRIMARY KEY,
    slug             TEXT    NOT NULL UNIQUE           -- used in URLs: /c/{slug}/...
                     CHECK (slug <> '' AND slug NOT GLOB '*[^a-z0-9-]*' AND slug NOT GLOB '-*' AND slug NOT GLOB '*-' AND slug NOT GLOB '*--*'),
    name             TEXT    NOT NULL CHECK (length(name) BETWEEN 1 AND 50 AND name = lower(trim(name))),
    submission_days  INTEGER NOT NULL DEFAULT 14 CHECK (submission_days > 0),
    voting_days      INTEGER NOT NULL DEFAULT 14 CHECK (voting_days > 0),
    created_at       TEXT    NOT NULL DEFAULT (datetime('now'))
);

CREATE TABLE players (
    id          INTEGER PRIMARY KEY,
    club_id     INTEGER NOT NULL REFERENCES clubs(id) ON DELETE CASCADE,
    name        TEXT    NOT NULL CHECK (length(name) BETWEEN 1 AND 50 AND name = lower(trim(name))),
    active      INTEGER NOT NULL DEFAULT 1 CHECK (active IN (0, 1)),   -- 0 = retired from future rounds
    is_admin    INTEGER NOT NULL DEFAULT 0 CHECK (is_admin IN (0, 1)),
    created_at  TEXT    NOT NULL DEFAULT (datetime('now')),
    UNIQUE (club_id, name),
    UNIQUE (id, club_id)                              -- foreign key target
);

-- A season is one round per player, each picking a theme, then a final ("best of
-- the best") between the rounds' favourite songs. Triggers open and close
-- seasons, so every club always has exactly one open.
CREATE TABLE seasons (
    id         INTEGER PRIMARY KEY,
    club_id    INTEGER NOT NULL REFERENCES clubs(id) ON DELETE CASCADE,
    number     INTEGER NOT NULL DEFAULT 1 CHECK (number >= 1),
    closed_at  TEXT,
    UNIQUE (club_id, number),
    UNIQUE (id, club_id)                              -- foreign key target
);
CREATE UNIQUE INDEX one_open_season ON seasons(club_id) WHERE closed_at IS NULL;

CREATE TABLE rounds (
    id                    INTEGER PRIMARY KEY,
    club_id               INTEGER NOT NULL REFERENCES clubs(id) ON DELETE CASCADE,
    month                 TEXT    NOT NULL CHECK (month GLOB '[0-9][0-9][0-9][0-9]-[01][0-9]'),
    season_id             INTEGER NOT NULL,
    is_final              INTEGER NOT NULL DEFAULT 0 CHECK (is_final IN (0, 1)),
    picker_id             INTEGER,                    -- a final has none
    theme                 TEXT    CHECK (length(theme) BETWEEN 1 AND 100),
    phase                 TEXT    NOT NULL DEFAULT 'theme_pending'
                          CHECK (phase IN ('theme_pending','submitting','voting','review','closed')),
    submissions_due_at    TEXT,
    voting_due_at         TEXT,
    created_at            TEXT    NOT NULL DEFAULT (datetime('now')),
    closed_at             TEXT,
    UNIQUE (club_id, month),
    UNIQUE (season_id, picker_id),                    -- nobody picks twice in a season
    UNIQUE (id, club_id),                             -- foreign key targets
    UNIQUE (id, season_id),
    FOREIGN KEY (season_id, club_id) REFERENCES seasons(id, club_id),
    FOREIGN KEY (picker_id, club_id) REFERENCES players(id, club_id),
    CHECK ((picker_id IS NULL) = is_final),
    CHECK (NOT (is_final AND phase IN ('theme_pending','submitting'))),   -- a final starts at voting
    -- Each phase has exactly the data it needs.
    CHECK ((theme IS NULL)              = (phase = 'theme_pending')),
    CHECK ((submissions_due_at IS NULL) = (phase = 'theme_pending' OR is_final)),
    CHECK ((voting_due_at IS NULL)      = (phase IN ('theme_pending','submitting'))),
    CHECK ((closed_at IS NOT NULL)      = (phase = 'closed'))
);
CREATE UNIQUE INDEX one_open_round ON rounds(club_id) WHERE phase <> 'closed';
CREATE UNIQUE INDEX one_final ON rounds(season_id) WHERE is_final;

-- Each player plays one song per round, and one bonus track per season. A bonus
-- track says which season it is for; a main song doesn't.
CREATE TABLE submissions (
    id            INTEGER PRIMARY KEY,
    club_id       INTEGER NOT NULL,
    round_id      INTEGER NOT NULL,
    player_id     INTEGER NOT NULL,
    bonus_season_id INTEGER,
    is_bonus      INTEGER NOT NULL GENERATED ALWAYS AS (bonus_season_id IS NOT NULL),
    title         TEXT    NOT NULL CHECK (length(title) BETWEEN 1 AND 200),
    artist        TEXT    NOT NULL CHECK (length(artist) BETWEEN 1 AND 200),
    url           TEXT    NOT NULL CHECK (url <> ''), -- primary listening link (§5.5)
    url_service   TEXT    NOT NULL DEFAULT 'other'
                  CHECK (url_service IN ('youtube_music','spotify','qobuz','other')),
    link_source   TEXT    NOT NULL DEFAULT 'manual'
                  CHECK (link_source IN ('matched','manual')),   -- confirmed suggestion vs pasted URL
    external_id   TEXT,                               -- the service's track/video ID when matched
    note          TEXT    CHECK (length(note) <= 500),
    song_key      TEXT    NOT NULL CHECK (song_key <> ''),   -- normalised duplicate key (§5.3), admin-editable
    submitted_at  TEXT    NOT NULL DEFAULT (datetime('now')),
    position      INTEGER,                            -- shuffled display order, set when voting opens
    UNIQUE (bonus_season_id, player_id),
    UNIQUE (id, round_id),                            -- foreign key target
    FOREIGN KEY (round_id, bonus_season_id) REFERENCES rounds(id, season_id),
    FOREIGN KEY (round_id, club_id)  REFERENCES rounds(id, club_id) ON DELETE CASCADE,
    FOREIGN KEY (player_id, club_id) REFERENCES players(id, club_id)
);

CREATE UNIQUE INDEX one_main_song ON submissions(round_id, player_id) WHERE bonus_season_id IS NULL;   -- rule 1

-- One ballot per voter per round. No cascade from submissions: a song that has
-- been voted for or guessed at can't be deleted.
CREATE TABLE ballots (
    id                        INTEGER PRIMARY KEY,
    club_id                   INTEGER NOT NULL,
    round_id                  INTEGER NOT NULL,
    voter_id                  INTEGER NOT NULL,
    favorite_submission_id    INTEGER NOT NULL,
    favorite_comment          TEXT    CHECK (length(favorite_comment) <= 1000),
    best_fit_submission_id    INTEGER NOT NULL,
    best_fit_comment          TEXT    CHECK (length(best_fit_comment) <= 1000),
    submitted_at              TEXT    NOT NULL DEFAULT (datetime('now')),
    UNIQUE (round_id, voter_id),                      -- rule 3
    UNIQUE (id, round_id),                            -- foreign key target
    CONSTRAINT different_songs CHECK (favorite_submission_id <> best_fit_submission_id),   -- rule 4
    FOREIGN KEY (round_id, club_id) REFERENCES rounds(id, club_id) ON DELETE CASCADE,
    FOREIGN KEY (voter_id, club_id) REFERENCES players(id, club_id),
    FOREIGN KEY (favorite_submission_id, round_id) REFERENCES submissions(id, round_id),
    FOREIGN KEY (best_fit_submission_id, round_id) REFERENCES submissions(id, round_id)
);

-- Who the voter thinks submitted each song (rule 5). Triggers check who is guessed.
CREATE TABLE guesses (
    ballot_id           INTEGER NOT NULL,
    round_id            INTEGER NOT NULL,
    submission_id       INTEGER NOT NULL,
    guessed_player_id   INTEGER NOT NULL,
    PRIMARY KEY (ballot_id, submission_id),
    FOREIGN KEY (ballot_id, round_id)     REFERENCES ballots(id, round_id) ON DELETE CASCADE,
    FOREIGN KEY (submission_id, round_id) REFERENCES submissions(id, round_id)
);

-- One vote per player for the song of the season. Triggers limit it to finalists.
CREATE TABLE final_votes (
    id             INTEGER PRIMARY KEY,
    club_id        INTEGER NOT NULL,
    round_id       INTEGER NOT NULL,
    voter_id       INTEGER NOT NULL,
    submission_id  INTEGER NOT NULL REFERENCES submissions(id),
    submitted_at   TEXT    NOT NULL DEFAULT (datetime('now')),
    UNIQUE (round_id, voter_id),
    FOREIGN KEY (round_id, club_id) REFERENCES rounds(id, club_id) ON DELETE CASCADE,
    FOREIGN KEY (voter_id, club_id) REFERENCES players(id, club_id)
);

-- Admin-curated quotes shown on the results screen for the winning songs.
CREATE TABLE featured_quotes (
    id             INTEGER PRIMARY KEY,
    round_id       INTEGER NOT NULL REFERENCES rounds(id) ON DELETE CASCADE,
    category       TEXT    NOT NULL CHECK (category IN ('favorite','best_fit')),
    submission_id  INTEGER NOT NULL,
    ballot_id      INTEGER,                           -- where it came from, if a ballot
    quote          TEXT    NOT NULL CHECK (length(quote) BETWEEN 1 AND 1000),   -- snapshot; admin may trim it
    position       INTEGER NOT NULL DEFAULT 0,
    FOREIGN KEY (submission_id, round_id) REFERENCES submissions(id, round_id),
    FOREIGN KEY (ballot_id, round_id)     REFERENCES ballots(id, round_id)
);

-- Cache of provider search responses (saves quota and latency). Safe to delete at any time.
CREATE TABLE link_cache (
    provider    TEXT NOT NULL,
    query_key   TEXT NOT NULL,                  -- normalised "artist|title"
    response    TEXT NOT NULL,                  -- JSON array of matches
    fetched_at  TEXT NOT NULL DEFAULT (datetime('now')),
    PRIMARY KEY (provider, query_key)
);

CREATE INDEX idx_submissions_player ON submissions(player_id);
CREATE INDEX idx_ballots_favorite   ON ballots(favorite_submission_id);
CREATE INDEX idx_ballots_best_fit   ON ballots(best_fit_submission_id);
CREATE INDEX idx_quotes_round       ON featured_quotes(round_id);
