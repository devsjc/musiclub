-- The admin's own words on the results page, one per section. Written during
-- review, alongside the featured quotes.
CREATE TABLE round_notes (
    round_id  INTEGER NOT NULL REFERENCES rounds(id) ON DELETE CASCADE,
    section   TEXT    NOT NULL CHECK (section IN ('intro','winners','songs','points','guesses')),
    body      TEXT    NOT NULL CHECK (length(body) BETWEEN 1 AND 2000),
    PRIMARY KEY (round_id, section)
);

CREATE TRIGGER round_notes_insert BEFORE INSERT ON round_notes
BEGIN
    SELECT RAISE(ABORT, 'wrong_phase') FROM rounds WHERE id = NEW.round_id AND phase <> 'review';
END;

CREATE TRIGGER round_notes_update BEFORE UPDATE ON round_notes
BEGIN
    SELECT RAISE(ABORT, 'wrong_phase') FROM rounds WHERE id = OLD.round_id AND phase <> 'review';
END;

CREATE TRIGGER round_notes_delete BEFORE DELETE ON round_notes
BEGIN
    SELECT RAISE(ABORT, 'wrong_phase') FROM rounds WHERE id = OLD.round_id AND phase <> 'review';
END;

-- So the admin can preview a round during review, the scoring views gain all_
-- versions covering every phase. The closed-only views keep their names and are
-- what players and season stats read. Like votes and winners, the all_ views
-- must not reach players before a round closes.
DROP VIEW player_rounds;
DROP VIEW guess_results;
DROP VIEW score_events;

-- THE SCORING RULES. One row per thing that earned player_id points.
CREATE VIEW all_score_events AS
    SELECT e.*, r.phase
      FROM (
        -- Each vote for your song.
        SELECT v.round_id, s.player_id, v.category || '_vote' AS kind
          FROM votes v JOIN submissions s ON s.id = v.submission_id
        UNION ALL
        -- Trendsetter: the first to submit a song gets a point per other player who did.
        SELECT round_id, first_player_id, 'trendsetter'
          FROM (SELECT round_id, player_id,
                       FIRST_VALUE(player_id) OVER (PARTITION BY round_id, song_key ORDER BY submitted_at, id) AS first_player_id
                  FROM submissions)
         WHERE player_id <> first_player_id
      ) e
      JOIN rounds r ON r.id = e.round_id;

CREATE VIEW score_events AS
    SELECT round_id, player_id, kind FROM all_score_events WHERE phase = 'closed';

-- Every guess and whether it was right.
CREATE VIEW all_guess_results AS
    SELECT r.club_id, r.season_id, r.id AS round_id, g.submission_id, b.voter_id AS guesser_id,
           g.guessed_player_id, s.player_id AS submitter_id, g.guessed_player_id = s.player_id AS correct, r.phase
      FROM guesses g
      JOIN ballots b     ON b.id = g.ballot_id
      JOIN submissions s ON s.id = g.submission_id
      JOIN rounds r      ON r.id = g.round_id;

CREATE VIEW guess_results AS
    SELECT club_id, season_id, round_id, submission_id, guesser_id, guessed_player_id, submitter_id, correct
      FROM all_guess_results WHERE phase = 'closed';

-- How every player in the club did in each round, whether or not they took part.
-- All statistics about players are sums of this. A win is an honour only.
CREATE VIEW all_player_rounds AS
    WITH scores AS (
        SELECT round_id, player_id, COUNT(*) AS points,
               COUNT(*) FILTER (WHERE kind = 'favorite_vote') AS favorite_votes,
               COUNT(*) FILTER (WHERE kind = 'best_fit_vote') AS best_fit_votes,
               COUNT(*) FILTER (WHERE kind = 'trendsetter')   AS trendsetter
          FROM all_score_events GROUP BY round_id, player_id
    ), wins AS (
        SELECT w.round_id, s.player_id,
               COUNT(*) FILTER (WHERE w.category = 'favorite') AS favorite_wins,
               COUNT(*) FILTER (WHERE w.category = 'best_fit') AS best_fit_wins,
               COUNT(*) FILTER (WHERE w.category = 'season')   AS season_wins
          FROM winners w JOIN submissions s ON s.id = w.submission_id GROUP BY w.round_id, s.player_id
    ), made AS (
        SELECT round_id, guesser_id AS player_id, COUNT(*) AS guesses, SUM(correct) AS correct
          FROM all_guess_results GROUP BY round_id, guesser_id
    ), about AS (
        SELECT round_id, submitter_id AS player_id, COUNT(*) AS guessed_by, SUM(correct) AS found_by
          FROM all_guess_results GROUP BY round_id, submitter_id
    )
    SELECT r.club_id, r.season_id, r.id AS round_id, r.month, r.is_final, r.phase, p.id AS player_id, p.name,
           EXISTS (SELECT 1 FROM submissions s WHERE s.round_id = r.id AND s.player_id = p.id) AS played,
           COALESCE(points, 0)         AS points,
           COALESCE(favorite_votes, 0) AS favorite_votes,
           COALESCE(best_fit_votes, 0) AS best_fit_votes,
           COALESCE(trendsetter, 0)    AS trendsetter,
           COALESCE(favorite_wins, 0)  AS favorite_wins,
           COALESCE(best_fit_wins, 0)  AS best_fit_wins,
           COALESCE(season_wins, 0)    AS season_wins,
           COALESCE(guesses, 0)        AS guesses,        -- made by the player
           COALESCE(correct, 0)        AS correct,
           COALESCE(guessed_by, 0)     AS guessed_by,     -- made about their songs
           COALESCE(found_by, 0)       AS found_by
      FROM rounds r
      JOIN players p     ON p.club_id = r.club_id
      LEFT JOIN scores x ON x.round_id = r.id AND x.player_id = p.id
      LEFT JOIN wins w   ON w.round_id = r.id AND w.player_id = p.id
      LEFT JOIN made m   ON m.round_id = r.id AND m.player_id = p.id
      LEFT JOIN about a  ON a.round_id = r.id AND a.player_id = p.id;

CREATE VIEW player_rounds AS
    SELECT * FROM all_player_rounds WHERE phase = 'closed';
