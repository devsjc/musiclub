-- Downloaded audio, so songs can be played in the app while voting.

CREATE TABLE audio (
    submission_id  INTEGER PRIMARY KEY REFERENCES submissions(id) ON DELETE CASCADE,
    data           BLOB    NOT NULL CHECK (length(data) > 0)
);

-- The songs whose audio is worth having: those in an open round, and the
-- favourites of the open season's closed rounds, which its final will play.
CREATE VIEW audio_wanted AS
    SELECT s.id AS submission_id, s.url
      FROM submissions s
      JOIN rounds r  ON r.id = s.round_id
      JOIN seasons n ON n.id = r.season_id
     WHERE n.closed_at IS NULL
       AND (r.phase <> 'closed'
            OR EXISTS (SELECT 1 FROM winners w
                        WHERE w.round_id = r.id AND w.submission_id = s.id AND w.category = 'favorite'));

-- Closing a round or a season deletes what is no longer wanted.
CREATE TRIGGER rounds_drop_audio AFTER UPDATE OF phase ON rounds
WHEN NEW.phase = 'closed'
BEGIN DELETE FROM audio WHERE submission_id NOT IN (SELECT submission_id FROM audio_wanted); END;

CREATE TRIGGER seasons_drop_audio AFTER UPDATE OF closed_at ON seasons
BEGIN DELETE FROM audio WHERE submission_id NOT IN (SELECT submission_id FROM audio_wanted); END;

-- What can be heard now: a voting round's songs, or a voting final's finalists.
CREATE VIEW playable AS
    SELECT s.round_id, s.submission_id, a.data
      FROM (SELECT round_id, id AS submission_id FROM submissions
            UNION ALL
            SELECT round_id, submission_id FROM finalists) s
      JOIN rounds r ON r.id = s.round_id AND r.phase = 'voting'
      JOIN audio a  ON a.submission_id = s.submission_id;
