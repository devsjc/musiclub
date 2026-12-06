-- Scores and statistics are derived, never stored.
--
-- votes and winners cover rounds in any phase (the review page needs them), so
-- they must not reach players before a round closes. score_events, guess_results
-- and player_totals only cover closed rounds.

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

-- THE SCORING RULES. One row per thing that earned player_id points.
CREATE VIEW score_events AS
    SELECT r.season_id, e.*
      FROM (
        -- Each vote for your song: +1.
        SELECT v.round_id, s.player_id, v.category || '_vote' AS kind, 1 AS points, s.id AS submission_id
          FROM votes v JOIN submissions s ON s.id = v.submission_id
        UNION ALL
        -- Winning a category: +1. Winning overall, or the season's final, is an honour only.
        SELECT w.round_id, s.player_id, w.category || '_winner', w.category IN ('favorite','best_fit'), s.id
          FROM winners w JOIN submissions s ON s.id = w.submission_id
        UNION ALL
        -- Trendsetter: the first to submit a song gets +1 per other player who did.
        SELECT round_id, first_player_id, 'trendsetter', 1, id
          FROM (SELECT round_id, id,
                       FIRST_VALUE(player_id) OVER same_song AS first_player_id,
                       ROW_NUMBER()           OVER same_song AS nth
                  FROM submissions
                WINDOW same_song AS (PARTITION BY round_id, song_key ORDER BY submitted_at, id))
         WHERE nth > 1
      ) e
      JOIN rounds r ON r.id = e.round_id AND r.phase = 'closed';

-- Every guess in a closed round and whether it was right.
CREATE VIEW guess_results AS
    SELECT r.club_id, r.season_id, r.id AS round_id, b.voter_id AS guesser_id, s.player_id AS submitter_id,
           g.guessed_player_id = s.player_id AS correct
      FROM guesses g
      JOIN ballots b     ON b.id = g.ballot_id
      JOIN submissions s ON s.id = g.submission_id
      JOIN rounds r      ON r.id = g.round_id AND r.phase = 'closed';

-- Each player's totals for each season, over closed rounds.
CREATE VIEW player_totals AS
    SELECT n.club_id, n.id AS season_id, p.id AS player_id, p.name,
           COALESCE(SUM(e.points), 0)                     AS total_points,
           (SELECT COUNT(*) FROM submissions s JOIN rounds r ON r.id = s.round_id
             WHERE s.player_id = p.id AND r.season_id = n.id AND r.phase = 'closed') AS rounds_played,
           COUNT(*) FILTER (WHERE e.kind = 'favorite_winner') AS favorite_wins,
           COUNT(*) FILTER (WHERE e.kind = 'best_fit_winner') AS best_fit_wins,
           COUNT(*) FILTER (WHERE e.kind = 'overall_winner')  AS overall_wins,
           COUNT(*) FILTER (WHERE e.kind = 'season_winner')   AS season_wins,
           COUNT(*) FILTER (WHERE e.kind = 'trendsetter')     AS trendsetter
      FROM seasons n
      JOIN players p ON p.club_id = n.club_id
      LEFT JOIN score_events e ON e.player_id = p.id AND e.season_id = n.id
     GROUP BY n.id, p.id;

-- Who has done what the round's current phase asks for: submitted or voted.
-- Retired players appear only if they did so before retiring. Nobody waits for
-- a player who can't vote in a final because every song in it is theirs.
CREATE VIEW checklist AS
    SELECT round_id, player_id, name, active, done
      FROM (SELECT r.id AS round_id, p.id AS player_id, p.name, p.active,
                   CASE
                     WHEN r.phase = 'submitting' THEN EXISTS (SELECT 1 FROM submissions WHERE round_id = r.id AND player_id = p.id)
                     WHEN r.is_final             THEN EXISTS (SELECT 1 FROM final_votes WHERE round_id = r.id AND voter_id  = p.id)
                     ELSE                             EXISTS (SELECT 1 FROM ballots     WHERE round_id = r.id AND voter_id  = p.id)
                   END AS done,
                   NOT r.is_final OR EXISTS (SELECT 1 FROM finalists f JOIN submissions s ON s.id = f.submission_id
                                              WHERE f.round_id = r.id AND s.player_id <> p.id) AS able
              FROM rounds r JOIN players p ON p.club_id = r.club_id
             WHERE r.phase IN ('submitting','voting'))
     WHERE done OR (active AND able);
