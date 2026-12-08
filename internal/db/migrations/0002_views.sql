-- Scores and statistics are derived, never stored.
--
-- votes, tallies and winners cover rounds in any phase (the review page needs them), so
-- they must not reach players before a round closes. score_events, guess_results
-- and player_rounds only cover closed rounds.

-- Rounds as pages show them. due_at is the current phase's deadline, if it has one.
CREATE VIEW round_details AS
    SELECT r.id, r.club_id, r.month, n.number AS season, r.is_final, r.theme, r.phase,
           r.picker_id, p.name AS picker_name, r.closed_at,
           CASE r.phase WHEN 'submitting' THEN r.submissions_due_at
                        WHEN 'voting'     THEN r.voting_due_at END AS due_at
      FROM rounds r
      JOIN seasons n ON n.id = r.season_id
      LEFT JOIN players p ON p.id = r.picker_id;

-- Insert into this to cast a ballot: ballots plus their guesses, as a JSON object
-- of submission ID to guessed player ID. The cast_ballots_insert trigger does it.
CREATE VIEW cast_ballots AS
    SELECT b.*, (SELECT json_group_object(g.submission_id, g.guessed_player_id)
                   FROM guesses g WHERE g.ballot_id = b.id) AS guesses
      FROM ballots b;

-- One row per vote: each ballot casts one in each category.
CREATE VIEW votes AS
    SELECT round_id, id AS ballot_id, 'favorite' AS category,
           favorite_submission_id AS submission_id, favorite_comment AS comment
      FROM ballots
    UNION ALL
    SELECT round_id, id, 'best_fit', best_fit_submission_id, best_fit_comment
      FROM ballots;

-- The votes for each song.
CREATE VIEW tallies AS
    SELECT s.round_id, s.id AS submission_id,
           COUNT(*) FILTER (WHERE v.category = 'favorite') AS favorite,
           COUNT(*) FILTER (WHERE v.category = 'best_fit') AS best_fit,
           COUNT(v.category)                               AS votes
      FROM submissions s LEFT JOIN votes v ON v.submission_id = s.id
     GROUP BY s.id;

-- The most-voted song(s) per round and category. Ties all win; a category
-- without votes has no winner. 'overall' combines a round's two categories;
-- 'season' is the song of the season, in a final.
CREATE VIEW winners AS
    SELECT round_id, category, submission_id, votes
      FROM (SELECT round_id, category, submission_id, COUNT(*) AS votes,
                   RANK() OVER (PARTITION BY round_id, category ORDER BY COUNT(*) DESC) AS place
              FROM (SELECT round_id, category, submission_id FROM votes
                    UNION ALL
                    SELECT round_id, 'overall', submission_id FROM votes
                    UNION ALL
                    SELECT round_id, 'season', submission_id FROM final_votes)
             GROUP BY round_id, category, submission_id)
     WHERE place = 1;

-- The songs in each final: the favourites of every round in its season.
CREATE VIEW finalists AS
    SELECT f.id AS round_id, w.submission_id
      FROM rounds f
      JOIN rounds r  ON r.season_id = f.season_id AND NOT r.is_final AND r.phase = 'closed'
      JOIN winners w ON w.round_id = r.id AND w.category = 'favorite'
     WHERE f.is_final;

-- Active players yet to pick a theme in their club's open season.
CREATE VIEW still_to_pick AS
    SELECT s.club_id, s.id AS season_id, p.id AS player_id, p.name
      FROM seasons s JOIN players p ON p.club_id = s.club_id AND p.active
     WHERE s.closed_at IS NULL
       AND NOT EXISTS (SELECT 1 FROM rounds r WHERE r.season_id = s.id AND r.picker_id = p.id);

-- THE SCORING RULES. One row per point.
CREATE VIEW score_events AS
    SELECT e.*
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
      JOIN rounds r ON r.id = e.round_id AND r.phase = 'closed';

-- Every guess in a closed round and whether it was right.
CREATE VIEW guess_results AS
    SELECT r.club_id, r.season_id, r.id AS round_id, g.submission_id, b.voter_id AS guesser_id,
           g.guessed_player_id, s.player_id AS submitter_id, g.guessed_player_id = s.player_id AS correct
      FROM guesses g
      JOIN ballots b     ON b.id = g.ballot_id
      JOIN submissions s ON s.id = g.submission_id
      JOIN rounds r      ON r.id = g.round_id AND r.phase = 'closed';

-- How every player in the club did in each closed round, whether or not they took
-- part. All statistics about players are sums of this. A win is an honour only.
CREATE VIEW player_rounds AS
    WITH scores AS (
        SELECT round_id, player_id, COUNT(*) AS points,
               COUNT(*) FILTER (WHERE kind = 'favorite_vote') AS favorite_votes,
               COUNT(*) FILTER (WHERE kind = 'best_fit_vote') AS best_fit_votes,
               COUNT(*) FILTER (WHERE kind = 'trendsetter')   AS trendsetter
          FROM score_events GROUP BY round_id, player_id
    ), wins AS (
        SELECT w.round_id, s.player_id,
               COUNT(*) FILTER (WHERE w.category = 'favorite') AS favorite_wins,
               COUNT(*) FILTER (WHERE w.category = 'best_fit') AS best_fit_wins,
               COUNT(*) FILTER (WHERE w.category = 'season')   AS season_wins
          FROM winners w JOIN submissions s ON s.id = w.submission_id GROUP BY w.round_id, s.player_id
    ), made AS (
        SELECT round_id, guesser_id AS player_id, COUNT(*) AS guesses, SUM(correct) AS correct
          FROM guess_results GROUP BY round_id, guesser_id
    ), about AS (
        SELECT round_id, submitter_id AS player_id, COUNT(*) AS guessed_by, SUM(correct) AS found_by
          FROM guess_results GROUP BY round_id, submitter_id
    )
    SELECT r.club_id, r.season_id, r.id AS round_id, r.month, r.is_final, p.id AS player_id, p.name,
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
      LEFT JOIN about a  ON a.round_id = r.id AND a.player_id = p.id
     WHERE r.phase = 'closed';

-- Who has done what the round's current phase asks for: submitted or voted.
-- Retired players appear only if they did so before retiring. Nobody waits for
-- a player who can't vote in a final because every song in it is theirs.
CREATE VIEW checklist AS
    SELECT round_id, player_id, name, active, done
      FROM (SELECT r.id AS round_id, p.id AS player_id, p.name, p.active,
                   CASE
                     WHEN r.phase = 'submitting' THEN EXISTS (SELECT 1 FROM submissions WHERE round_id = r.id AND player_id = p.id AND NOT is_bonus)
                     WHEN r.is_final             THEN EXISTS (SELECT 1 FROM final_votes WHERE round_id = r.id AND voter_id  = p.id)
                     ELSE                             EXISTS (SELECT 1 FROM ballots     WHERE round_id = r.id AND voter_id  = p.id)
                   END AS done,
                   NOT r.is_final OR EXISTS (SELECT 1 FROM finalists f JOIN submissions s ON s.id = f.submission_id
                                              WHERE f.round_id = r.id AND s.player_id <> p.id) AS able
              FROM rounds r JOIN players p ON p.club_id = r.club_id
             WHERE r.phase IN ('submitting','voting'))
     WHERE done OR (active AND able);
