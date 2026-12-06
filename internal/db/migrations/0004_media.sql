-- Downloaded audio, so songs can be played in the app. The database decides
-- everything about it: what gets queued, when a failure is retried, which songs
-- a round may play, what is kept and what is deleted. internal/media only runs
-- yt-dlp and unlinks files.

CREATE TABLE submission_media (
    submission_id   INTEGER PRIMARY KEY REFERENCES submissions(id) ON DELETE CASCADE,
    -- Random and fixed for the life of the row, so a download that finishes after
    -- its submission was deleted (and the id reused) can't complete the new row.
    file_name       TEXT    NOT NULL DEFAULT (lower(hex(randomblob(8))) || '.m4a')
                    CHECK (file_name <> '' AND instr(file_name, '/') = 0 AND instr(file_name, '\') = 0),
    status          TEXT    NOT NULL DEFAULT 'pending'
                    CHECK (status IN ('pending','ready','failed','skipped')),
    attempts        INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),   -- failures so far
    next_attempt_at TEXT,                                               -- set by media_backoff
    error           TEXT    CHECK (length(error) <= 1000),              -- last failure
    updated_at      TEXT    NOT NULL DEFAULT (datetime('now')),
    CHECK (status = 'pending' OR next_attempt_at IS NULL)               -- only pending rows wait
);
CREATE INDEX idx_media_status ON submission_media(status, next_attempt_at);

-- Names of files to unlink. Filled by trigger, so every way a row can disappear
-- is covered without application code remembering to do it.
CREATE TABLE media_trash (file_name TEXT PRIMARY KEY);

CREATE TRIGGER media_trashed AFTER DELETE ON submission_media
BEGIN INSERT OR IGNORE INTO media_trash (file_name) VALUES (OLD.file_name); END;

-- Every song is queued as it is submitted. With downloads turned off the rows
-- just wait, and are fetched if downloads are turned on while they still exist.
CREATE TRIGGER media_queue AFTER INSERT ON submissions
BEGIN INSERT INTO submission_media (submission_id) VALUES (NEW.id); END;

-- Songs from before this migration: those still in play, and the favourites of
-- closed rounds, which a final will want to play.
INSERT INTO submission_media (submission_id)
SELECT s.id FROM submissions s JOIN rounds r ON r.id = s.round_id
 WHERE r.phase <> 'closed'
    OR EXISTS (SELECT 1 FROM winners w
                WHERE w.round_id = r.id AND w.submission_id = s.id AND w.category = 'favorite');

CREATE TRIGGER media_fixed BEFORE UPDATE OF submission_id, file_name ON submission_media
BEGIN SELECT RAISE(ABORT, 'media_fixed'); END;

-- A download ends once. Only putting it back in the queue changes it after that.
CREATE TRIGGER media_transition BEFORE UPDATE OF status ON submission_media
WHEN OLD.status <> NEW.status AND OLD.status <> 'pending' AND NEW.status <> 'pending'
BEGIN SELECT RAISE(ABORT, 'media_state'); END;

-- THE RETRY SCHEDULE. Counting a failure on a pending row sets when it is next
-- tried: 2 minutes, 30 minutes, 6 hours, then daily for as long as the row lasts.
CREATE TRIGGER media_backoff AFTER UPDATE OF attempts ON submission_media
WHEN NEW.status = 'pending' AND NEW.attempts > OLD.attempts
BEGIN
    UPDATE submission_media
       SET next_attempt_at = datetime(NEW.updated_at,
               CASE NEW.attempts WHEN 1 THEN '+2 minutes'
                                 WHEN 2 THEN '+30 minutes'
                                 WHEN 3 THEN '+6 hours'
                                 ELSE        '+1 day' END)
     WHERE submission_id = NEW.submission_id;
END;

-- THE RETENTION RULE. Closing a round deletes its audio, except the favourite(s):
-- those are the finalists, to be played again in the season's final.
CREATE TRIGGER media_retention AFTER UPDATE OF phase ON rounds
WHEN OLD.phase <> 'closed' AND NEW.phase = 'closed'
BEGIN
    DELETE FROM submission_media
     WHERE submission_id IN (SELECT id FROM submissions WHERE round_id = NEW.id)
       AND submission_id NOT IN (SELECT submission_id FROM winners
                                  WHERE round_id = NEW.id AND category = 'favorite');
END;

-- The audio each round is about: its own songs, or a final's finalists.
CREATE VIEW round_media AS
    SELECT s.round_id, m.*
      FROM submissions s JOIN submission_media m ON m.submission_id = s.id
    UNION ALL
    SELECT f.round_id, m.*
      FROM finalists f JOIN submission_media m ON m.submission_id = f.submission_id;

-- THE PLAYBACK RULE. Audio can be heard only while the round is voting: not while
-- songs are still coming in, nor once voting is over.
CREATE VIEW playable AS
    SELECT r.club_id, m.round_id, m.submission_id, m.file_name
      FROM round_media m JOIN rounds r ON r.id = m.round_id
     WHERE r.phase = 'voting' AND m.status = 'ready';
